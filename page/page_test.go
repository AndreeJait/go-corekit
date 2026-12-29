package page_test

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/page"
)

var secret = []byte("0123456789abcdef")

type row struct{ Score, ID int }

type cursor struct {
	Score int `json:"s"`
	ID    int `json:"i"`
}

func key(r row) cursor { return cursor(r) }

func compare(a, b row) int { return cmp.Or(cmp.Compare(a.Score, b.Score), cmp.Compare(a.ID, b.ID)) }

// list is the keyset query: ORDER BY score, id, rows after the cursor.
func list(table []row, after cursor, limit int) []row {
	sorted := slices.SortedFunc(slices.Values(table), compare)
	i, found := slices.BinarySearchFunc(sorted, row(after), compare)
	if found {
		i++
	}
	return sorted[i:min(len(sorted), i+limit)]
}

// T11.4: 1,000 rows come out in pages with no gap and no repeat while other
// rows are inserted before, at and after the cursor. Many rows share a
// score, so the id decides the order.
func TestNoGapsWhileInserting(t *testing.T) {
	c := page.NewCodec("rows", secret)
	var table []row
	for i := 1; i <= 1000; i++ {
		table = append(table, row{Score: i % 7, ID: i})
	}
	seen, next, pages := map[int]int{}, "", 0
	newID := 1000
	for {
		var after cursor
		if err := c.Decode(next, &after); err != nil {
			t.Fatal(err)
		}
		p, err := page.New(c, list(table, after, 33+1), 33, key)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Items) > 33 {
			t.Fatalf("page of %d", len(p.Items))
		}
		for _, r := range p.Items {
			seen[r.ID]++
		}
		pages++
		if next = p.NextCursor; next == "" {
			break
		}
		if pages <= 40 {
			for s := range 7 {
				newID++
				table = append(table, row{Score: s, ID: newID})
			}
		}
	}
	for i := 1; i <= 1000; i++ {
		if seen[i] != 1 {
			t.Errorf("row %d seen %d times", i, seen[i])
		}
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("row %d seen %d times", id, n)
		}
	}
	if pages < 31 {
		t.Fatalf("%d pages", pages)
	}
}

func TestLastPageHasNoCursor(t *testing.T) {
	c := page.NewCodec("rows", secret)
	for n, wantCursor := range map[int]bool{0: false, 1: false, 2: false, 3: true} {
		p, err := page.New(c, make([]row, n), 2, key)
		if err != nil || (p.NextCursor != "") != wantCursor || len(p.Items) != min(n, 2) {
			t.Errorf("%d rows: %+v, %v", n, p, err)
		}
	}
	p, _ := page.New(c, []row(nil), 2, key)
	if b, _ := json.Marshal(page.Map(p, func(r row) int { return r.ID })); string(b) != `{"items":[]}` {
		t.Errorf("empty page = %s", b)
	}
}

func TestCodec(t *testing.T) {
	oldSecret := []byte("fedcba9876543210")
	c := page.NewCodec("rows", secret)
	good, _ := c.Encode(cursor{1, 2})
	old, _ := page.NewCodec("rows", oldSecret).Encode(cursor{3, 4})
	otherList, _ := page.NewCodec("users", secret).Encode(cursor{1, 2})
	otherType, _ := c.Encode("text")

	var got cursor
	if err := c.Decode(good, &got); err != nil || got != (cursor{1, 2}) {
		t.Fatalf("%v %v", got, err)
	}
	if err := page.NewCodec("rows", secret, oldSecret).Decode(old, &got); err != nil || got != (cursor{3, 4}) {
		t.Fatalf("old secret: %v %v", got, err)
	}
	for name, s := range map[string]string{
		"old secret": old, "other list": otherList, "other type": otherType,
		"garbage": "%%%", "short": "AAAA", "padding": good + "=",
	} {
		err := c.Decode(s, &got)
		if !errors.Is(err, errs.Invalid) || len(errs.Fields(err)) != 1 || errs.Fields(err)[0].Name != "cursor" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// T11.4: no changed cursor is accepted. The fuzzer changes the text; only
// the exact cursor may decode.
func FuzzTamperedCursor(f *testing.F) {
	c := page.NewCodec("rows", secret)
	good, err := c.Encode(cursor{5, 42})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(good)
	for i := range len(good) { // every single-character change
		for _, ch := range []byte("A9_") {
			b := []byte(good)
			b[i] = ch
			f.Add(string(b))
		}
	}
	f.Add(good + "A")
	f.Add(good + "\n")
	f.Add("\r" + good)
	f.Fuzz(func(t *testing.T, s string) {
		var got cursor
		if err := c.Decode(s, &got); err == nil && s != "" && s != good {
			t.Fatalf("accepted %q", s)
		}
	})
}

func TestSize(t *testing.T) {
	for raw, want := range map[string]int{"": 20, "5": 5, "1000": 100, "0": -1, "-1": -1, "x": -1} {
		n, err := page.Size(raw, 20, 100)
		if want < 0 && !errors.Is(err, errs.Invalid) || want >= 0 && (n != want || err != nil) {
			t.Errorf("Size(%q) = %d, %v", raw, n, err)
		}
	}
}

func Example() {
	cursors := page.NewCodec("numbers", secret)
	table := []int{1, 2, 3, 4, 5}
	query := func(after, limit int) []int { return table[after:min(after+limit, len(table))] }

	for next := ""; ; {
		var after int
		if err := cursors.Decode(next, &after); err != nil {
			panic(err)
		}
		p, err := page.New(cursors, query(after, 2+1), 2, func(n int) int { return n })
		if err != nil {
			panic(err)
		}
		fmt.Println(p.Items)
		if next = p.NextCursor; next == "" {
			break
		}
	}
	// Output:
	// [1 2]
	// [3 4]
	// [5]
}
