# Internal changelog

The development history of this SDK: refactors, tests, tooling, CI and the other changes its users don't see. It
is written by hand, in the same commit as the change, in the format of [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
Anything a user of the SDK needs to know about goes in [CHANGELOG.md](CHANGELOG.md) instead.

## [Unreleased]

### Added

- A signature-only stub of the v1 surface: `Client` with `NewClient` and `NewClientFromEnv`, the client, request,
  wait and webhook options, `SearchOptions`, the models, the `Err...` sentinels and typed errors, `VerifyWebhook`,
  `VerifyWebhookRequest` and the `alsoaskedtest` package. Every body panics with "not implemented", except
  `APIError.Is` and the `Unwrap` methods, so `errors.Is` and `errors.As` already work.
- `Language` and `Region` constants generated from the conformance repo's `locales.json` into `locales_gen.go`.
- The conformance repo as a submodule at `conformance/`, the names check against its names table, a test that
  every exported name and field has a doc comment, and golangci-lint, `go vet`, `go fix`, govulncheck and gorelease
  through mise.
- The README draft, with the quick start, error and `net/http` webhook examples it copies from the nested
  `examples` module.
- CI on push: lint, tests with the race detector on Go 1.26 and 1.27, govulncheck on both, the report-only
  gorelease run, the names check and the examples build.

### Changed

- The development history moved from `CHANGELOG.md` to this file. `CHANGELOG.md` now lists only the changes users of the SDK need to know about, starting with "Initial release".
- The conformance submodule moves to 234d219, the commit the contract-v1.0.0 tag will name.
- The conformance submodule moves to b29858b, whose names table lists the stub's names, so the names check reports
  no problems. `biome.json` is now in Biome's own multi-line format and Biome checks it again.
- The conformance submodule moves to fc35551, which records the owner's answers to the stub step's questions and
  makes `SearchInputs` a named type in every SDK.
- The models' JSON tags are the API's wire names where a field maps one to one (`Account.PlanCredits` is
  `web_credits`, `PayAsYouGoCredits` is `api_credits`, `WebhookEvent.Type` is `event_type`), `coordinates` for the
  merged latitude and longitude, and `-` on `Meta`; `WebhookEvent.Format`, which the SDK derives, keeps `format`.
- The locale generator says why `LanguageId` keeps `Id`: it is Indonesian's language code `id`, not an identifier.
- The `StartSearch` and `WithMaxRetries` doc comments say only a 409 with the `idempotency_key_in_progress` status is
  waited out, as contract v1.1.15 requires; any other 409 is never retried.
- The conformance submodule moves to the contract-v1.1.15 tag, and the shared files (`.gitattributes`, `.vale.ini`)
  are synced from it.

### Fixed

- `SECURITY.md` writes the email address in angle brackets, as the Markdown lint asks.
