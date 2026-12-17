# Changelog

All notable changes to this project that its users need to know about are documented in this file. The format is based
on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Initial release.
- `WithLogger` client option for human-readable request diagnostics.
- Per-call `WithCallRequestTimeout`, `WithCallMaxRetries` and `WithCallMaxRetryWait` overrides.

### Changed

- Webhook verification checks the headers and timestamp tolerance before reading the request body.
- Responses use the standard JSON and timestamp parsers, and the HTTP stack handles compression.
- Request attempts use the HTTP stack's native timeout, and HTTP dates and base URLs use the standard parsers.
- Webhook bodies created through API v1 are refused as malformed.
- A retried DELETE that sees a typed not_found after an earlier lost or failed attempt succeeds without a confirming GET; a deadline that ends a rate-limit sleep is a timeout error.
- Server-supplied response text and headers return as received and aren't redacted; API and webhook keys still never appear in SDK-generated messages, logs, string and debug forms, or transport causes.

### Removed

- `Client.Close`; the Go client owns no connection.
- `Search.IsDeleted` and `SearchSummary.IsDeleted`; read the `Deleted` field instead.
