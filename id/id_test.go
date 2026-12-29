package id_test

import (
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/id"
)

func TestFormatAndTime(t *testing.T) {
	before := time.Now().Truncate(time.Millisecond)
	s := id.New()
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(s) {
		t.Fatalf("%q is not a UUIDv7", s)
	}
	at, err := id.Time(s)
	if err != nil || at.Before(before) || at.After(time.Now().Add(time.Second)) {
		t.Fatalf("Time(%q) = %v, %v", s, at, err)
	}
}

// T11.8: 1M ids are unique and in the order they were made.
func TestMillionSortedAndUnique(t *testing.T) {
	prev := id.New()
	for i := range 1_000_000 {
		next := id.New()
		if next <= prev { // strictly greater also means unique
			t.Fatalf("id %d: %s after %s", i, next, prev)
		}
		prev = next
	}
}

func TestConcurrentUnique(t *testing.T) {
	const workers, each = 8, 20_000
	lists := make([][]string, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for range each {
				lists[w] = append(lists[w], id.New())
			}
		})
	}
	wg.Wait()
	all := make([]string, 0, workers*each)
	for _, l := range lists {
		if !slices.IsSorted(l) {
			t.Fatal("ids of one goroutine are not in order")
		}
		all = append(all, l...)
	}
	slices.Sort(all)
	if n := len(slices.Compact(all)); n != workers*each {
		t.Fatalf("%d unique of %d", n, workers*each)
	}
}

func TestInvalid(t *testing.T) {
	good := "017f22e2-79b0-7cc3-98c4-dc0c0c07398f" // RFC 9562, A.6
	if at, err := id.Time(good); err != nil || at.UnixMilli() != 0x017F22E279B0 {
		t.Fatalf("%v %v", at, err)
	}
	for _, s := range []string{
		"", "x", good + "0", "017F22E2-79B0-7CC3-98C4-DC0C0C07398F",
		"017f22e2-79b0-4cc3-98c4-dc0c0c07398f", // version 4
		"017f22e2-79b0-7cc3-18c4-dc0c0c07398f", // variant
		"017f22e2x79b0-7cc3-98c4-dc0c0c07398f", "017f22e2-79b0-7cc3-98c4-dc0c0c07398g",
	} {
		if id.Valid(s) {
			t.Errorf("Valid(%q)", s)
		}
	}
}

func BenchmarkNew(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		id.New()
	}
}
