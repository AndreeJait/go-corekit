# httpclient

An `*http.Client` for calling other services: timeouts are always set, safe requests are retried
with backoff ([retry](retry.md)), and a circuit breaker per host ([resilience](resilience.md)) stops
calls to a host that keeps failing. Standard library only.

```go
import "github.com/AndreeJait/go-corekit/httpclient"
```

## Example

```go
client := httpclient.New(httpclient.Options{}) // defaults below

req, _ := http.NewRequestWithContext(ctx, http.MethodGet, paymentsURL+"/payments/"+id, nil)
resp, err := client.Do(req)
if err != nil {
    return err // breaker open → errs.Unavailable → 503 from httpx.WriteError
}
defer resp.Body.Close()
```

Create one client per dependency in `main.go` and pass it to the adapter that uses it.

## Defaults

| Option | Default |
|---|---|
| `Timeout` (whole call, retries included) | 30 s; it cannot be turned off |
| `DialTimeout` / `TLSHandshakeTimeout` | 5 s / 5 s |
| `ResponseHeaderTimeout` | 10 s |
| `IdleConnTimeout` | 90 s |
| `Retry` | 3 attempts, 100 ms then 200 ms (20% jitter), at most 2 s |
| `Breaker` | per host: open after 5 failures in a row, for 30 s |

`DisableRetry` and `DisableBreaker` turn those off. `Transport` replaces the base transport (the
transport timeouts are then yours to set). `NewTransport(opts)` gives the round tripper alone, for
clients you build yourself, such as a [Connect](rpc-connect.md) client.

## What is retried

A request is retried only when sending it twice is safe:

- its method is idempotent: `GET`, `HEAD`, `OPTIONS`, `TRACE`, `PUT`, `DELETE`, **or** it has an
  `Idempotency-Key` header (so a `POST` with a key is retried, a plain `POST` never is);
- its body can be sent again: no body, or `req.GetBody` is set (`http.NewRequest` sets it for
  `bytes.Reader`, `bytes.Buffer` and `strings.Reader`);
- it failed with a transport error, or got `429`, `502`, `503` or `504`. Other statuses, `500`
  included, are returned at once.

When the attempts run out you get the last response (for example the `503`), not an error. Bodies of
the responses that were retried are read and closed for you. `Retry-After` is not read.

## Circuit breaker

Each host (`req.URL.Host`) has its own breaker. Transport errors and `5xx` responses count as
failures; `4xx` responses and calls the caller canceled do not. When the breaker is open, `Do`
returns at once with an error that matches both `resilience.ErrOpen` and `errs.Unavailable`, and
retries stop.

## Request id

If the context has a request id ([`logger.WithRequestID`](logger.md), set by
[`httpx.RequestID`](httpx.md)) and the request has no `X-Request-ID` header, the client sends it, so
logs of both services share the id. The caller's request is never modified.
