# page

Return long lists in pages, with a signed cursor that says where the next page starts.

```go
import "github.com/AndreeJait/go-corekit/page"
```

## Example

```go
type cursor struct { // the ORDER BY columns
    CreatedAt time.Time `json:"t"`
    ID        string    `json:"i"`
}

cursors := page.NewCodec("orders", []byte(cfg.CursorSecret)) // 16 bytes or more

func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
    size, err := page.Size(r.URL.Query().Get("page_size"), 20, 100) // default 20, at most 100
    if err != nil {
        return err // 400, field "page_size"
    }
    var after cursor // the zero value is the first page
    if err := h.cursors.Decode(r.URL.Query().Get("cursor"), &after); err != nil {
        return err // 400, field "cursor"
    }
    rows, err := h.orders.List(r.Context(), after.CreatedAt, after.ID, size+1) // one more
    if err != nil {
        return err
    }
    p, err := page.New(h.cursors, rows, size, func(o Order) cursor { return cursor{o.CreatedAt, o.ID} })
    if err != nil {
        return err
    }
    httpx.WriteJSON(w, http.StatusOK, p) // {"items":[...],"next_cursor":"..."}
    return nil
}
```

`next_cursor` is left out on the last page. `page.Map` changes the items, for example from a domain
type to its JSON form.

## The query

Ask for rows **after** the cursor, not for an offset. It stays fast on late pages, and rows added or
removed meanwhile cause no gaps or repeats. With sqlc and Postgres:

```sql
-- name: ListOrders :many
SELECT * FROM orders
WHERE (created_at, id) > (sqlc.arg(after_created_at)::timestamptz, sqlc.arg(after_id)::text)
ORDER BY created_at, id
LIMIT sqlc.arg(max_rows);
```

- The last ORDER BY column must be unique (the id), or rows with equal values can be skipped.
- Add an index on the same columns: `CREATE INDEX ON orders (created_at, id)`.
- Newest first: `<` and `ORDER BY created_at DESC, id DESC`. The first page then needs its own start
  value, such as a time in the future.
- The cursor must hold the columns exactly. Postgres keeps microseconds, so use the value read from the
  database, not one from `time.Now()`.

## Cursors

- Signed with HMAC-SHA256: a changed cursor, or one made for another list, is an `errs.Invalid` error.
- Not encrypted: do not put secrets in them.
- To change the secret, pass the new one first and the old one after it:
  `page.NewCodec("orders", next, old)`.
- If the list has filters, put them in the cursor or check them, so a client cannot continue a list
  with other filters.
