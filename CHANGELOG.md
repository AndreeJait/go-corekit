# Changelog

## [0.6.0](https://github.com/AndreeJait/go-corekit/compare/v0.5.0...v0.6.0) (2026-12-29)


### Features

* **auth:** token verifier port, claims in the context and httpx.Authenticate ([d46bc94](https://github.com/AndreeJait/go-corekit/commit/d46bc94bf20621696c57b97baeaec1dd41c902c0))
* **clock:** real and fake time, used by retry ([97773c6](https://github.com/AndreeJait/go-corekit/commit/97773c6e3f635a03c8353273f6a39b12c1926cb7))
* **featureflag:** feature flags from environment variables ([02787d6](https://github.com/AndreeJait/go-corekit/commit/02787d640f9dfcc78ef0792eefea3c5484790cac))
* **httpx:** CORS and SecureHeaders ([4d72a78](https://github.com/AndreeJait/go-corekit/commit/4d72a787b2d23c049d68c44d57257af23ce6731e))
* **id:** ids that sort by time (UUIDv7) ([f1c9041](https://github.com/AndreeJait/go-corekit/commit/f1c9041630f06e89dc17d6bcc1109e1ae671de24))
* **lock:** lock port with an in-memory lock and a shared suite ([fa8f1f9](https://github.com/AndreeJait/go-corekit/commit/fa8f1f97232e62534f9f8c907b254c52b7951e84))
* **page:** pages with signed cursors ([77528e2](https://github.com/AndreeJait/go-corekit/commit/77528e2ff543c9e1d6a38cec5e4cb9c07aec0f5a))
* **ratelimit:** rate limit port, in-memory limiter and httpx.RateLimit ([67d9efb](https://github.com/AndreeJait/go-corekit/commit/67d9efb5e81bd53cd8161cd8c6947e8ee4ad9045))
* **resilience:** Bulkhead limits calls at the same time ([03fc262](https://github.com/AndreeJait/go-corekit/commit/03fc26288ae584e1a49131b7bb1eeeea6716288c))
* **validate:** request validation that reports every wrong field ([57e3a72](https://github.com/AndreeJait/go-corekit/commit/57e3a72ec2706499bc3515447efb3246fa811de2))

## [0.5.0](https://github.com/AndreeJait/go-corekit/compare/v0.4.0...v0.5.0) (2026-12-28)


### Features

* **debug:** debug server with pprof, runtime stats, build info and live log level ([#36](https://github.com/AndreeJait/go-corekit/issues/36)) ([255ced6](https://github.com/AndreeJait/go-corekit/commit/255ced6ff8848544417377192ea033fcffde8ecd))

## [0.4.0](https://github.com/AndreeJait/go-corekit/compare/v0.3.0...v0.4.0) (2026-12-24)


### Features

* **httpx:** trace id in error responses ([#32](https://github.com/AndreeJait/go-corekit/issues/32)) ([3c52fa7](https://github.com/AndreeJait/go-corekit/commit/3c52fa79fcd321165efe939385e3f69138bfdcaf))

## [0.3.0](https://github.com/AndreeJait/go-corekit/compare/v0.2.0...v0.3.0) (2026-12-10)


### Features

* httpclient package, httpxtest suite and request id helpers ([#12](https://github.com/AndreeJait/go-corekit/issues/12)) ([aeb023e](https://github.com/AndreeJait/go-corekit/commit/aeb023e4f49228b5896a37d381e81def08c7df5d))

## [0.2.0](https://github.com/AndreeJait/go-corekit/compare/v0.1.0...v0.2.0) (2026-12-10)


### Features

* pubsub middleware, outbox and new suite cases ([#6](https://github.com/AndreeJait/go-corekit/issues/6)) ([ad51756](https://github.com/AndreeJait/go-corekit/commit/ad5175659033fbd774bd8160ef48e5eaab36e5d7))

## 0.1.0 (2026-12-10)


### Features

* root module foundations ([#1](https://github.com/AndreeJait/go-corekit/issues/1)) ([28b4686](https://github.com/AndreeJait/go-corekit/commit/28b4686f60b183eefbdadd431ff594842f7dc83c))
