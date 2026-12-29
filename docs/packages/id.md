# id

Unique ids that sort by the time they were made: UUID version 7 (RFC 9562).

```go
import "github.com/AndreeJait/go-corekit/id"
```

## Example

```go
id.New()              // "019b6a3e-5c1f-7a52-9d0e-3f1c8a7b2e44"
id.Valid(s)           // refuse bad ids before asking the database
at, err := id.Time(s) // when it was made, to the millisecond
```

## Why not random ids

New rows go to the end of a primary key index instead of random places, and `ORDER BY id` is the order
of creation. The Postgres type `uuid` stores one in 16 bytes.

- In one process, ids always sort in the order they were made, also within a millisecond and if the
  clock goes back. Between processes they sort by their clocks.
- An id shows when it was made. Do not use one as a secret or a token.
