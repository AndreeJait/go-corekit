# validate

Check a request and report **every** wrong field at once, by the name the client knows. Standard
library only ([why](../adr/0004-own-validation-and-rate-limit.md)).

```go
import "github.com/AndreeJait/go-corekit/validate"
```

## Example

```go
func (r CreateOrderRequest) Validate() error {
    var v validate.Validator
    v.Check("customer_id", validate.Required(r.CustomerID), validate.MaxLen(r.CustomerID, 64))
    v.Check("email", validate.When(r.Email != "", validate.Email(r.Email))) // optional
    v.Check("amount_cents", validate.Min(r.AmountCents, 1))
    v.Check("items", validate.MinItems(r.Items, 1))
    validate.Each(&v, "items", r.Items, func(v *validate.Validator, it Item) {
        v.Check("sku", validate.Required(it.SKU))
    })
    return v.Err()
}
```

`Err` returns `nil` or an [`errs.Invalid`](errs.md) error. Return it from a handler, and the client
gets a 400 (Connect and gRPC: `invalid_argument` with a `google.rpc.BadRequest` detail):

```json
{"error":{"code":"invalid","message":"customer_id is required, items[1].sku is required",
 "fields":[{"field":"customer_id","message":"is required"},{"field":"items[1].sku","message":"is required"}]}}
```

## Rules

| Rule | For |
|---|---|
| `Required(v)` | not the zero value; strings not only spaces |
| `MinLen`, `MaxLen`, `Len` | strings, in characters (not bytes) |
| `MinItems`, `MaxItems` | lists |
| `Min(v, lo)`, `Max(v, hi)` | numbers |
| `OneOf(v, a, b, ...)` | a fixed set |
| `Email(s)`, `URL(s)` | the form only |
| `Match(s, re, problem)` | a regular expression with your message |
| `When(cond, rules...)` | rules that apply only sometimes |

A rule is a function that returns the problem, or `""`. Write your own the same way. `v.Add(name,
problem)` reports something found by hand, such as two fields that do not fit together.

## Behaviour

- `Check` reports the first problem of a field, so put `Required` first.
- `Group(name, fn)` is for nested objects (`address.city`), `Each` for lists (`items[1].sku`).
- One error lists at most 50 fields, so a huge bad request does not get a huge answer.
- Use it for the shape of a request. Business rules belong to the domain, which must hold them for
  every caller.
