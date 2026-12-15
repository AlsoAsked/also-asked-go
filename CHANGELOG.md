# Changelog

All notable changes to this project that its users need to know about are documented in this file. The format is based
on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Initial release.

### Fixed

- An error now records a Cloudflare JSON error body's `ray_id` as a Ray ID when no usable `CF-Ray` header is sent,
  including redirects and every attempt of a retried request. `RayIDs` lists every Ray ID seen, in order; `RayID` and
  the message use the last, and `ResponseMeta.RayID` reports the body ID on an error response (for example a
  confirmed delete's 404). A 2xx body's `ray_id` is ignored, and an empty, comma-joined or non-string `ray_id` counts
  as absent.
- A 429 sleep ended by the caller's context deadline still matches `ErrRateLimit`, and `*APIError.Unwrap` returns
  `context.DeadlineExceeded`; a typed-409 conflict sleep that returns late past its budget now stops before another
  POST and keeps the 409 message.
- `ResponseMeta.Replayed` comes only from the `POST /search` response's `Idempotent-Replayed` header: polls carry the
  POST's value and other calls always report false.
- A last response's `Retry-After` is kept on `SearchDeletedError` and poll-gap `SearchWaitTimeoutError`, and a
  date-form `Retry-After` without a usable `Date` header is measured from the response's arrival time.
- A body that returns zero bytes without an error no longer resets the body-inactivity timer forever, and data that
  arrives with EOF after the limit or cancellation is a timeout, not a complete response.
- A status of 600 or more is not a retryable 5xx; a base URL with whitespace before its one trailing slash is
  refused; a body with both a string `message` and a numeric `status` uses the string message; and a duplicated
  `Allow`, `Location` or `Content-Type` header counts as absent.
- A timestamp whose offset conversion falls outside years 0001 through 9999 decodes as missing, a leading UTF-8 BOM
  stays in `bodyExcerpt`, and a `WaitForSearch` whose deadline has already passed sends nothing and ends its
  `SearchWaitTimeoutError` message with the `No request was sent, GET /search/{id}.` sentence.
- `NewClientFromEnv` applies each `ClientOption` once, and a request that can't be built locally is not counted as
  an attempt and keeps an earlier ambiguous POST's outcome-unknown error. The `handle_errors` example gives the right
  advice for a poll's typed `not_found` and for a failed poll's `UnexpectedResponseError`.
