# Changelog

All notable changes to this project that its users need to know about are documented in this file. The format is based
on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- The Go SDK: typed searches, search history, accounts, webhook verification and typed errors.
- Per-call `WithCallRequestTimeout`, `WithCallMaxRetries` and `WithCallMaxRetryWait` overrides.

### Changed

- **Breaking:** `WithLogger` takes a `*slog.Logger` and logs at debug level.
- **Breaking:** `WaitOption` is distinct from `RequestOption`, so `WithWaitTimeout` only compiles on the wait calls.
- **Breaking:** `WithRequestTimeout` bounds each whole attempt, body included, and defaults to 130 seconds for every operation.
- **Breaking:** `VerifyWebhookRequest` caps the body at 32 MiB by default.
- **Breaking:** A `Retry-After` seconds value that overflows the integer type is unparsable.
- Default clients share one `http.DefaultTransport`.
- Webhook timestamp messages and enum docs say the timestamp is outside the allowed window.
- Webhook verification checks headers and timestamp tolerance before reading the body.
- Large response bodies decode faster and use less memory.
- Responses use the standard JSON and timestamp parsers, and the HTTP stack handles compression.
- Server-supplied response text and headers return as received; API and webhook keys never appear in SDK-generated messages or logs.

### Removed

- **Breaking:** `Client.Close`; the Go client owns no connection.
- **Breaking:** `Search.IsDeleted` and `SearchSummary.IsDeleted`; read the `Deleted` field instead.
