// Package validate checks request values and reports every wrong field at
// once, by the name the client knows.
//
//	func (r CreateOrder) Validate() error {
//		var v validate.Validator
//		v.Check("customer_id", validate.Required(r.CustomerID), validate.MaxLen(r.CustomerID, 64))
//		v.Check("amount_cents", validate.Min(r.AmountCents, 1))
//		v.Check("currency", validate.OneOf(r.Currency, "EUR", "USD"))
//		validate.Each(&v, "items", r.Items, func(v *validate.Validator, it Item) {
//			v.Check("sku", validate.Required(it.SKU))
//		})
//		return v.Err()
//	}
//
// Err returns an [errs.Invalid] error whose fields ([errs.Fields]) are sent
// to the client by httpx.WriteError and by the rpc/connect module.
//
// A rule is a plain function that returns the problem, or "" if the value
// is fine. Write your own the same way:
//
//	func evenNumber(n int) string {
//		if n%2 != 0 {
//			return "must be even"
//		}
//		return ""
//	}
//
// Use it for the shape of a request. Business rules stay in the domain.
package validate

import (
	"cmp"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AndreeJait/go-corekit/errs"
)

// MaxFields is the most fields one error lists, so a huge bad request does
// not get a huge answer.
const MaxFields = 50

// Validator collects the wrong fields. The zero value is ready to use. It
// is not safe for concurrent use.
type Validator struct {
	prefix string
	root   *Validator // where fields are collected; nil means this one
	fields []errs.Field
}

// Check records the first problem that is not empty, for the field name.
// Pass the rules in the order they should be reported.
func (v *Validator) Check(name string, problems ...string) {
	for _, p := range problems {
		if p != "" {
			v.Add(name, p)
			return
		}
	}
}

// Add records a problem with the field name, for example one found by
// comparing two fields.
func (v *Validator) Add(name, problem string) {
	top := v.top()
	if len(top.fields) < MaxFields {
		top.fields = append(top.fields, errs.Field{Name: join(v.prefix, name), Message: problem})
	}
}

// Group checks a nested object: names checked in fn are prefixed with
// "name.".
func (v *Validator) Group(name string, fn func(v *Validator)) {
	fn(&Validator{prefix: join(v.prefix, name), root: v.top()})
}

// Each checks every element of a list: names checked in fn are prefixed
// with "name[i].". Check the name "" to report the element itself. It stops
// once [MaxFields] problems are found.
func Each[T any](v *Validator, name string, list []T, fn func(v *Validator, item T)) {
	top := v.top()
	for i, item := range list {
		if len(top.fields) >= MaxFields {
			return
		}
		fn(&Validator{prefix: join(v.prefix, name) + "[" + strconv.Itoa(i) + "]", root: top}, item)
	}
}

// Err returns nil if nothing is wrong, or an [errs.Invalid] error with all
// wrong fields. Its message names the first ones, for logs and for clients
// that show only the message.
func (v *Validator) Err() error {
	fields := v.top().fields
	if len(fields) == 0 {
		return nil
	}
	const inMessage = 3
	parts := make([]string, 0, inMessage)
	for _, f := range fields[:min(len(fields), inMessage)] {
		parts = append(parts, strings.TrimSpace(f.Name+" "+f.Message))
	}
	msg := strings.Join(parts, ", ")
	if more := len(fields) - inMessage; more > 0 {
		msg += fmt.Sprintf(" and %d more", more)
	}
	return &errs.Error{Kind: errs.Invalid, Msg: msg, Fields: fields}
}

func (v *Validator) top() *Validator {
	if v.root != nil {
		return v.root
	}
	return v
}

func join(prefix, name string) string {
	switch {
	case prefix == "":
		return name
	case name == "":
		return prefix
	}
	return prefix + "." + name
}

// When returns the first problem if cond is true. Use it for optional
// fields: validate.When(r.Email != "", validate.Email(r.Email)).
func When(cond bool, problems ...string) string {
	if cond {
		return cmp.Or(problems...)
	}
	return ""
}

// Required fails on the zero value. For strings, spaces alone also fail.
// Use [MinItems] for lists.
func Required[T comparable](v T) string {
	var zero T
	if s, ok := any(v).(string); v == zero || ok && strings.TrimSpace(s) == "" {
		return "is required"
	}
	return ""
}

// MinLen fails if s has fewer than n characters.
func MinLen[S ~string](s S, n int) string {
	if utf8.RuneCountInString(string(s)) < n {
		return "must be at least " + plural(n, "character")
	}
	return ""
}

// MaxLen fails if s has more than n characters.
func MaxLen[S ~string](s S, n int) string {
	if utf8.RuneCountInString(string(s)) > n {
		return "must be at most " + plural(n, "character")
	}
	return ""
}

// Len fails if s does not have exactly n characters.
func Len[S ~string](s S, n int) string {
	if utf8.RuneCountInString(string(s)) != n {
		return "must be exactly " + plural(n, "character")
	}
	return ""
}

// MinItems fails if list has fewer than n elements.
func MinItems[T any](list []T, n int) string {
	if len(list) < n {
		return "must have at least " + plural(n, "item")
	}
	return ""
}

// MaxItems fails if list has more than n elements.
func MaxItems[T any](list []T, n int) string {
	if len(list) > n {
		return "must have at most " + plural(n, "item")
	}
	return ""
}

// Min fails if v is less than lo, or NaN.
func Min[T cmp.Ordered](v, lo T) string {
	if v >= lo {
		return ""
	}
	return fmt.Sprintf("must be at least %v", lo)
}

// Max fails if v is greater than hi, or NaN.
func Max[T cmp.Ordered](v, hi T) string {
	if v <= hi {
		return ""
	}
	return fmt.Sprintf("must be at most %v", hi)
}

// OneOf fails if v is not one of allowed.
func OneOf[T comparable](v T, allowed ...T) string {
	names := make([]string, 0, len(allowed))
	for _, a := range allowed {
		if v == a {
			return ""
		}
		names = append(names, fmt.Sprint(a))
	}
	return "must be one of " + strings.Join(names, ", ")
}

// Match fails with the message problem if s does not match re. Anchor the
// expression (^...$) to match the whole value.
func Match[S ~string](s S, re *regexp.Regexp, problem string) string {
	if !re.MatchString(string(s)) {
		return problem
	}
	return ""
}

// Email fails if s is not a plain address like "ann@example.com". It checks
// the form only; send a message to know that the address exists.
func Email[S ~string](s S) string {
	a, err := mail.ParseAddress(string(s))
	if err != nil || a.Address != string(s) || !strings.Contains(domainOf(a.Address), ".") {
		return "must be an email address"
	}
	return ""
}

func domainOf(addr string) string { return addr[strings.LastIndexByte(addr, '@')+1:] }

// URL fails if s is not an absolute http or https URL with a host.
func URL[S ~string](s S) string {
	u, err := url.Parse(string(s))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return "must be an http or https URL"
	}
	return ""
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return strconv.Itoa(n) + " " + unit + "s"
}
