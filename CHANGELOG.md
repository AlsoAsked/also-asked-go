# Changelog

All notable changes to this project that its users need to know about are documented in this file. The format is based
on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Initial release.

### Changed

- An error that `PerformSearch` returns after the search was created (a poll failed, so the error has a `SearchID`)
  is never retryable, whatever its type: `Retryable` is false, and the message says to call `WaitForSearch` with the
  search ID and not to perform the search again. It still matches `ErrServer` or `ErrRateLimit`.
- `*SearchWaitTimeoutError` has an `Unwrap` method: `errors.Is(err, context.DeadlineExceeded)` is true when the
  context's deadline ended the wait of `PerformSearch` or `WaitForSearch`, and false when `WithWaitTimeout` did.
- A call whose context deadline had already passed before its first attempt sends nothing and returns an
  `*APITimeoutError` with `Attempts` 0, whose message says no request was sent.
