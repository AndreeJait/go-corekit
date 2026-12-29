# featureflag

Turn parts of a service on and off without a new build. `Flags` is the port; environment variables
are the implementation.

```go
import "github.com/AndreeJait/go-corekit/featureflag"
```

## Example

```go
flags := featureflag.FromEnv("FEATURE_")

if flags.Bool(ctx, "new-checkout", false) { // FEATURE_NEW_CHECKOUT=true
    ...
}
banner := flags.String(ctx, "banner", "none") // FEATURE_BANNER=sale
```

In tests: `featureflag.Map{"new-checkout": "true"}`.

## Behaviour

- Reading a flag never fails: a flag that is not set has the default you pass.
- A value that is not a boolean counts as not set and is logged once, at warn level.
- Environment variables change with a deploy. For flags that change at run time or per user, implement
  `Flags` with your flag service; the calls already take a context.
