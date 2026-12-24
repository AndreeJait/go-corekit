# Changelog

## [0.2.0](https://github.com/AndreeJait/go-corekit/compare/otel/v0.1.0...otel/v0.2.0) (2026-12-24)


### Features

* **otel:** job, outbox and messaging metrics; ChildSpansOnly ([8455968](https://github.com/AndreeJait/go-corekit/commit/84559687dde5fb1d574a73fbfcbe78ddf77241f1))
* **otel:** name HTTP spans by route and keep http.route on metrics ([af48b17](https://github.com/AndreeJait/go-corekit/commit/af48b171918561eedd934d1c7153abf99a0df823))
* **otel:** Route keeps http.route through copying middleware ([2104d4d](https://github.com/AndreeJait/go-corekit/commit/2104d4dc2bba99f920f66aa35bec80de5e347fa9))
* **otel:** set service.instance.id per process ([0db04c2](https://github.com/AndreeJait/go-corekit/commit/0db04c2c1dde8bbcdc7e26b2c046043280a7013f))
* **otel:** store the trace id for error responses ([35ffd64](https://github.com/AndreeJait/go-corekit/commit/35ffd646292131f4be1efb6a58dd88bed47fd035))


### Bug Fixes

* **otel:** outbox pending gauge never queries at collection time ([8d14022](https://github.com/AndreeJait/go-corekit/commit/8d1402283d689e3b04e24078e06463019bff120d))

## 0.1.0 (2026-12-11)


### Features

* **otel:** OpenTelemetry setup, HTTP/pubsub tracing and log correlation ([#25](https://github.com/AndreeJait/go-corekit/issues/25)) ([afcf3e8](https://github.com/AndreeJait/go-corekit/commit/afcf3e8b440a60066f4d0281de11635de26718d5))
