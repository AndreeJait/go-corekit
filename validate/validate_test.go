package validate_test

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/validate"
)

type currency string

func TestRules(t *testing.T) {
	re := regexp.MustCompile(`^[a-z]+$`)
	cases := []struct {
		name string
		got  string
		want string // "" means valid
	}{
		{"required string", validate.Required("a"), ""},
		{"required empty", validate.Required(""), "is required"},
		{"required spaces", validate.Required(" \t"), "is required"},
		{"required zero int", validate.Required(0), "is required"},
		{"required pointer", validate.Required(new(int)), ""},
		{"min len counts characters", validate.MinLen("né", 3), "must be at least 3 characters"},
		{"max len counts characters", validate.MaxLen("日本語", 3), ""},
		{"max len 1", validate.MaxLen("ab", 1), "must be at most 1 character"},
		{"len named type", validate.Len(currency("USD"), 3), ""},
		{"len", validate.Len("US", 3), "must be exactly 3 characters"},
		{"min items", validate.MinItems([]int{}, 1), "must have at least 1 item"},
		{"max items", validate.MaxItems([]int{1, 2, 3}, 2), "must have at most 2 items"},
		{"min int64 with constant", validate.Min(int64(0), 1), "must be at least 1"},
		{"min equal", validate.Min(1, 1), ""},
		{"max", validate.Max(1.5, 1), "must be at most 1"},
		{"NaN fails min", validate.Min(math.NaN(), 0), "must be at least 0"},
		{"NaN fails max", validate.Max(math.NaN(), 0), "must be at most 0"},
		{"one of", validate.OneOf(currency("EUR"), "EUR", "USD"), ""},
		{"not one of", validate.OneOf("GBP", "EUR", "USD"), "must be one of EUR, USD"},
		{"match", validate.Match("ab", re, "must be lower case"), ""},
		{"no match", validate.Match("Ab", re, "must be lower case"), "must be lower case"},
		{"when false", validate.When(false, "x"), ""},
		{"when true", validate.When(true, "", "second"), "second"},
		{"email", validate.Email("ann.lee+x@mail.example.com"), ""},
		{"email with name", validate.Email("Ann <ann@example.com>"), "must be an email address"},
		{"email no domain", validate.Email("ann@localhost"), "must be an email address"},
		{"email two", validate.Email("a@b.co, c@d.co"), "must be an email address"},
		{"email empty", validate.Email(""), "must be an email address"},
		{"url", validate.URL("https://example.com/a?b=c"), ""},
		{"url scheme", validate.URL("javascript:alert(1)"), "must be an http or https URL"},
		{"url no host", validate.URL("http://:80/x"), "must be an http or https URL"},
		{"url relative", validate.URL("/x"), "must be an http or https URL"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestFieldsNested(t *testing.T) {
	var v validate.Validator
	v.Check("name", validate.Required(""), validate.MinLen("", 3)) // only the first problem
	v.Check("ok", "")
	v.Group("address", func(v *validate.Validator) {
		v.Check("city", validate.Required(""))
		validate.Each(v, "lines", []string{"a", ""}, func(v *validate.Validator, s string) {
			v.Check("", validate.Required(s))
		})
	})
	validate.Each(&v, "items", []int{1, 0}, func(v *validate.Validator, n int) {
		v.Check("quantity", validate.Min(n, 1))
	})
	err := v.Err()
	if !errors.Is(err, errs.Invalid) {
		t.Fatalf("kind = %v", errs.KindOf(err))
	}
	want := []errs.Field{
		{Name: "name", Message: "is required"},
		{Name: "address.city", Message: "is required"},
		{Name: "address.lines[1]", Message: "is required"},
		{Name: "items[1].quantity", Message: "must be at least 1"},
	}
	if got := errs.Fields(fmt.Errorf("wrapped: %w", err)); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("fields = %v\nwant     %v", got, want)
	}
	if msg := errs.Message(err); msg != "name is required, address.city is required, address.lines[1] is required and 1 more" {
		t.Fatalf("message = %q", msg)
	}
}

func TestNothingWrong(t *testing.T) {
	var v validate.Validator
	v.Check("a", validate.Required("x"))
	if err := v.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestFieldLimit(t *testing.T) {
	var v validate.Validator
	calls := 0
	validate.Each(&v, "items", make([]string, 100_000), func(v *validate.Validator, s string) {
		calls++
		v.Check("sku", validate.Required(s))
	})
	if n := len(errs.Fields(v.Err())); n != validate.MaxFields || calls != validate.MaxFields {
		t.Fatalf("%d fields after %d calls, want %d", n, calls, validate.MaxFields)
	}
	if len(v.Err().Error()) > 200 || !strings.HasSuffix(v.Err().Error(), "more") {
		t.Fatalf("message = %q", v.Err())
	}
}

func Example() {
	type item struct{ SKU string }
	req := struct {
		CustomerID string
		Amount     int64
		Items      []item
	}{Amount: 5, Items: []item{{SKU: "a"}, {}}}

	var v validate.Validator
	v.Check("customer_id", validate.Required(req.CustomerID), validate.MaxLen(req.CustomerID, 64))
	v.Check("amount", validate.Min(req.Amount, 1))
	validate.Each(&v, "items", req.Items, func(v *validate.Validator, it item) {
		v.Check("sku", validate.Required(it.SKU))
	})
	for _, f := range errs.Fields(v.Err()) {
		fmt.Println(f.Name, f.Message)
	}
	// Output:
	// customer_id is required
	// items[1].sku is required
}
