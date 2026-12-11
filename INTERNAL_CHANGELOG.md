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
- The README follows the new template of the conformance contract (v1.1.18): eleven short sections
  led by tasks. The network notes, the blocking times, the large-body figures, the webhook delivery facts and the
  retry and queue-job notes leave it for the SDK's docs page; the supported versions and the release verification move
  to SECURITY.md. The link to the API documentation's `llms.txt` is gone.
- Every runnable README block is still an example region. New in the nested `examples` module:
  `core/search_options`, `core/start_and_wait`, `core/catch_errors`, `core/idempotency_key`, `core/configuration` and
  `core/sign_webhook`. `core/quickstart` matches the TypeScript SDK's quick start: its term, language, region and printed lines. `core/handle_errors`
  stays as an example, but the README no longer copies it.
- The regions of the six short examples start inside `main`, so the README shows each example's body without the
  package clause, the imports and the client's construction, which the quick start shows once. The `net/http`
  example's handler is the function `webhookHandler`, and its region holds that function and `webhookErrorStatus`.
- The conformance submodule moves from contract-v1.1.15 to the contract-v1.1.18 tag, which holds this template, its
  README check and the mock sessions of the new examples.

### Fixed

- `SECURITY.md` writes the email address in angle brackets, as the Markdown lint asks.
