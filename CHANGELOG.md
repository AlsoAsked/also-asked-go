# Changelog

All notable changes to this project that its users need to know about are documented in this file. The format is based
on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.0.0] - 2026-12-17

The first release of the AlsoAsked Go client, version 1.0.0.

### Added

- The AlsoAsked API client: perform, start and wait for searches, read the search history, delete searches, read the
  account, and walk result trees with the typed models.
- Typed errors for API errors, connection failures, timeouts, unknown search outcomes, wait timeouts, deleted searches,
  unexpected responses, configuration and invalid arguments.
- Webhook verification with `VerifyWebhook` and `VerifyWebhookRequest`, checking the headers and timestamp before
  reading the request body; the request form caps the body at 32 MiB by default (`WithMaxBodyBytes` changes it).
- `SignWebhookForTesting` in the `alsoaskedtest` package.
- A 130-second default request timeout covering each whole attempt, including the body, plus a 30-second body
  inactivity limit after the headers.
- Per-call `WithCallRequestTimeout`, `WithCallMaxRetries` and `WithCallMaxRetryWait` overrides, and `WithWaitTimeout`
  on the wait calls.
- Automatic retries for no response, 5xx (except 525 and 526) and 429 responses, idempotency keys for search creation, and
  `SearchOutcomeUnknownError` carrying the inputs to resend safely.
- Default clients share `http.DefaultTransport`; `WithHTTPClient` accepts your own `*http.Client`.
- `WithLogger` takes a `*slog.Logger` and logs request diagnostics at debug level.
- Response decoding uses the standard JSON and timestamp parsers, and the HTTP stack handles compression.
- API and webhook signing keys never appear in SDK-generated messages or logs, and server-supplied response text and
  headers return as received.
