# auth

Who is calling. The root package holds the **port** (`Verifier`) and the claims in the context; the
module `auth/jwt` checks JSON Web Tokens.

```sh
go get github.com/AndreeJait/go-corekit/auth/jwt
```

## Example

```go
verifier, err := jwt.New(jwt.Config{
    Issuer:   "https://id.example.com/",
    Audience: "orders-api",
    JWKSURL:  "https://id.example.com/.well-known/jwks.json",
})

h := httpx.Chain(api, httpx.Authenticate(verifier)) // 401 without a good token

// in a handler:
claims, _ := auth.FromContext(ctx)
if !claims.HasScope("orders:write") {
    return errs.New(errs.Forbidden, "needs the scope orders:write")
}
```

For RPC, use the interceptor of [rpc/connect](rpc-connect.md#rate-limits-and-tokens).

## What auth/jwt checks

- The signature, with the provider's public keys. RS, PS and ES 256 to 512 and EdDSA are accepted;
  `none` and HMAC never are. A key works only with its own kind of signature.
- `iss` equals `Issuer`, `aud` contains `Audience`, `exp` is there and not over, `nbf` has come. 30
  seconds of clock difference are allowed (`Leeway`).

A bad token is `errs.Unauthorized`. The client learns only whether it expired; the reason is in the
error chain, for logs.

## Keys

Keys are loaded at the first token and kept. They are loaded again when a token names an unknown key
(the provider changed its keys), at most once per `MinRefresh` (10 s), and after `MaxAge` (1 h). If the
provider is down, known keys stay in use. If there are none yet, the error is `errs.Unavailable`: the
token was not checked, so this is not a 401.

## Your own tokens

Implement `auth.Verifier` for API keys or sessions; the middleware works the same. In tests, put
claims in the context with `auth.WithClaims`.
