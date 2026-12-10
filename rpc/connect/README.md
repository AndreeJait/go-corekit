# rpc/connect

gRPC, gRPC-Web and Connect servers and clients with connect-go: h2c server, interceptors, errs ↔ codes, health and reflection.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/rpc/connect
```

- Guide: https://andreejait.github.io/go-corekit/packages/rpc-connect
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/rpc/connect

Tests run in-process (no Docker): they include the gRPC compatibility checks with grpc-go clients and
servers. Test protos are in `internal/testpb` (regenerate with `buf generate` there).
