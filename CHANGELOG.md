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

### Removed

- `Client.Close`; the Go client owns no connection.
