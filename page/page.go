// Package page returns long lists in pages, with an opaque cursor that says
// where the next page starts.
//
//	type cursor struct { // the ORDER BY columns of the query
//		CreatedAt time.Time `json:"t"`
//		ID        string    `json:"i"`
//	}
//	var cursors = page.NewCodec("orders", secret)
//
//	size, err := page.Size(q.Get("page_size"), 20, 100)
//	var after cursor // the zero value is the first page
//	err = cursors.Decode(q.Get("cursor"), &after)
//	rows, err := repo.List(ctx, after.CreatedAt, after.ID, size+1) // one more than needed
//	p, err := page.New(cursors, rows, size, func(o Order) cursor { return cursor{o.CreatedAt, o.ID} })
//
// The query asks for rows after the cursor (keyset pagination), not for an
// offset, so it stays fast on late pages, and rows added or removed
// meanwhile cause no gaps or repeats:
//
//	SELECT * FROM orders WHERE (created_at, id) > ($1, $2) ORDER BY created_at, id LIMIT $3
//
// Cursors are signed: clients cannot change one, or use the cursor of one
// list in another. They are not encrypted, so do not put secrets in them.
package page

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/AndreeJait/go-corekit/errs"
)

// Page is one page of a list, as JSON:
//
//	{"items":[...],"next_cursor":"..."}
type Page[T any] struct {
	Items []T `json:"items"`
	// NextCursor gets the next page. Empty on the last one.
	NextCursor string `json:"next_cursor,omitempty"`
}

// Codec makes and reads cursors. Create it with [NewCodec].
type Codec struct {
	name string
	keys [][]byte
}

// MinSecret is the shortest secret [NewCodec] accepts, in bytes.
const MinSecret = 16

const macSize = 16

// NewCodec returns a Codec for the list called name, for example "orders".
// Cursors of a list work only with the same name.
//
// All instances need the same secret. To change it, pass the new secret
// first and the old one after it for as long as clients may hold old
// cursors. NewCodec panics if there is no secret or one is shorter than
// [MinSecret].
func NewCodec(name string, secrets ...[]byte) *Codec {
	if len(secrets) == 0 {
		panic("page: NewCodec needs a secret")
	}
	c := &Codec{name: name}
	for _, s := range secrets {
		if len(s) < MinSecret {
			panic(fmt.Sprintf("page: secret must be at least %d bytes", MinSecret))
		}
		c.keys = append(c.keys, append([]byte(nil), s...))
	}
	return c
}

// Encode returns a cursor that holds v as JSON.
func (c *Codec) Encode(v any) (string, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("page: encode cursor: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(append(c.mac(c.keys[0], payload), payload...)), nil
}

// Decode reads a cursor made by [Codec.Encode] into v. An empty cursor
// leaves v as it is: the first page. A cursor that was changed, or made for
// another list or with an unknown secret, is an [errs.Invalid] error on the
// field "cursor".
func (c *Codec) Decode(cursor string, v any) error {
	if cursor == "" {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return invalid("cursor", "is not valid", err)
	}
	// One cursor has one spelling: the decoder skips line breaks and
	// ignores unused bits.
	if len(b) < macSize || base64.RawURLEncoding.EncodeToString(b) != cursor {
		return invalid("cursor", "is not valid", errors.New("page: malformed cursor"))
	}
	mac, payload := b[:macSize], b[macSize:]
	for _, k := range c.keys {
		if hmac.Equal(mac, c.mac(k, payload)) {
			if err := json.Unmarshal(payload, v); err != nil {
				return invalid("cursor", "is not valid", err) // from an older version of the service
			}
			return nil
		}
	}
	return invalid("cursor", "is not valid", errors.New("page: cursor signature does not match"))
}

func (c *Codec) mac(key, payload []byte) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(h, "%d:%s:", len(c.name), c.name)
	_, _ = h.Write(payload)
	return h.Sum(nil)[:macSize]
}

// New builds a page of at most size items from rows. Query size+1 rows: the
// extra one shows that there is a next page and is left out. key returns
// the cursor value (the ORDER BY columns) of an item.
func New[T, C any](c *Codec, rows []T, size int, key func(T) C) (Page[T], error) {
	if len(rows) <= size {
		if rows == nil {
			rows = []T{} // [] in JSON, not null
		}
		return Page[T]{Items: rows}, nil
	}
	next, err := c.Encode(key(rows[size-1]))
	if err != nil {
		return Page[T]{}, err
	}
	return Page[T]{Items: rows[:size:size], NextCursor: next}, nil
}

// Map returns p with every item changed by fn, for example from a domain
// type to its JSON form.
func Map[T, U any](p Page[T], fn func(T) U) Page[U] {
	items := make([]U, 0, len(p.Items))
	for _, it := range p.Items {
		items = append(items, fn(it))
	}
	return Page[U]{Items: items, NextCursor: p.NextCursor}
}

// Size reads a page size from a query parameter: def if raw is empty, and
// at most limit. Anything but a positive number is an [errs.Invalid] error on
// the field "page_size".
func Size(raw string, def, limit int) (int, error) {
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, invalid("page_size", "must be a positive number", err)
	}
	return min(n, limit), nil
}

func invalid(field, problem string, cause error) error {
	return &errs.Error{
		Kind:   errs.Invalid,
		Msg:    field + " " + problem,
		Err:    cause,
		Fields: []errs.Field{{Name: field, Message: problem}},
	}
}
