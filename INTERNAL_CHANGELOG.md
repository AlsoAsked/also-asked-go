# Internal changelog

The development history of this SDK: refactors, tests, tooling, CI and the other changes its users don't see. It
is written by hand, in the same commit as the change, in the format of [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
Anything a user of the SDK needs to know about goes in [CHANGELOG.md](CHANGELOG.md) instead.

## [Unreleased]

### Added

- Tests for the settled cross-SDK rules: `NewIdempotencyKey` still works after `Close`; wrong-typed, fractional
  and out-of-range response scalars decode as missing, with integral JSON numbers (`52`, `52.0`, `1.1e2`) accepted
  in int32/int64 integer fields and finite numbers in coordinates; base-URL refusals for dot segments (written and
  percent-encoded), backslashes and control/whitespace characters; call-scoped close continuation for
  `WaitForSearch`, `PerformSearch` and the next `IterateSearches` page; `waitTimeout` cutting the final body read
  of `PerformSearch` and `WaitForSearch` (and the first `WaitForSearch` GET body not being cut); pre-expired
  deadlines and cancellations across every operation; delete confirmation after a 5xx and a 429 in either order;
  model-manifest tags and defaults for all 11 models; deterministic memory-report body checks; and unit tests for
  the `internal/cmd` tools (`checkresults`, `coverfloor`, `genlocales`, `surface`, `runexamples`, `smoke`).
- Unit tests for the conformance checks the checker vectors didn't reach: unknown outcome, error and meta
  expectation keys, `meta.replayed` as a presence/absence field, misspelled `stringFormsOmit` fields, malformed
  `elapsed`/`realTime` bounds, missing step expectations, malformed required-header shapes, trailing JSON tokens,
  per-attempt transport limits, key-seam overruns, case merges and result-merge ordering. The weaker duplicate
  `TestWebhookVectors` helper in `webhooks_test.go` is removed: the canonical conformance vector test now covers
  every vector and form, including empty `resultsDepthFirst` lists, reads, `secretsAbsent` and placeholders.
- Conformance test lint fixes: `errors.Is` comparisons, `errors.AsType`, a checked type assertion,
  and a documented `checkMeta` complexity suppression.
- The conformance submodule moves to `contract-v1.10.1`. The runner keeps the idempotency key in the
  `searchInputs` dump, serialises search inputs without truncation, shares checker-vector checks
  with the scenario runner, checks `distinctSteps`, checks the explicit `Cause` for outcome-unknown
  errors and distinguishes cancellation error classes; the README states the Go network defaults.
- Regression tests in `review_fixes_test.go` for the end-of-request error wrapping, late conflict sleeps, replay
  headers, last-response `Retry-After`, zero-progress/stalled bodies, status 600, base URL whitespace, untyped
  message precedence, repeated single-value headers, BOM excerpts, offset-overflow timestamps, expired
  `WaitForSearch` contexts, single option application, and a local build failure after an ambiguous POST;
  `coverage_test.go` asserts the error classes and
  `ctxEnd` cases, and `client_test.go`'s too-long key case now uses 256 `a` bytes.
- The examples module is linted by `golangci-lint run` in `mise run examples`, with exclusions for example-only
  command logging, long snippet comments and teaching branches; the webhook example tests now cover a v1 body with
  and without `startedHere`, a full queue's 503 and an over-cap body's 413.
- The conformance runner rejects empty/duplicate skips, asserts distinct-key exchange counts, checks reads on
  successful webhook vectors and rejects unknown vector expectation keys; the webhook vector unit test rejects
  unknown or unsupported forms.
- `model_manifest_test.go`: `TestPublicModelsMatchTheModelManifest` reflects every public model struct against
  `conformance/spec/models.json`, comparing exported fields (except `Meta`) and the six core models' JSON tags;
  `TestModelDecodersMatchManifestDefaults` checks the decoders' missing-field defaults, and
  `TestModelDecodersRejectMissingRequiredIDs` checks the required `id`; they skip when the conformance directory is
  absent, as `mise run nofixtures` requires.
- The `names` task writes the surface file to a temporary file outside the module, so that `gorelease`, which zips the
  module in the same `check` run, no longer reads `.names/surface.json` while it is being written.
- The packaging test, `mise run package` (`runexamples -package`): it builds the module zip from the tracked files of
  the root module, serves it from a file proxy to a clean consumer module that holds a copy of the quick start, and runs
  that against the mock server. The `package (Go 1.26)` CI job runs it on the floor.
- yamllint in `lint`, on the tracked YAML outside `.github/workflows` (plan section 4.1), installed with hashes into a
  throwaway venv under `.cache/`, as the TypeScript SDK does.
- Three fuzz targets in `fuzz_test.go`, `FuzzDecodeResponseBodies`, `FuzzDecodeWebhookBody` and `FuzzVerifyWebhook`
  (since split in `FuzzVerifyWebhookInputs` and `FuzzVerifyWebhookSigned`), which `go test` runs on their seed corpus
  (the agent that added them forgot their entry in 13d99ab).
- The release workflow runs the `gh` of `mise.lock` (the shared `install-gh` block) and the release notes carry the
  module's `h1:` hash (`GO_SUM`, set from `same_bytes.py go`), both from contract-v1.3.4. `conformance-skips.json` is
  empty now: the empty idempotency key moved to `requests/empty-idempotency-key`, which Go doesn't run.
- The `fuzz` mise task, which fuzzes each of the four targets for 30 seconds, and a step for it in the Go 1.27 cell of
  the `test` job. `FuzzVerifyWebhook` is split in two: `FuzzVerifyWebhookInputs` gives the verifier arbitrary headers,
  keys and bodies and expects an event or a typed error; `FuzzVerifyWebhookSigned` fixes a valid key and fuzzes the
  body and the timestamp offset, so a body signed within the tolerance is never refused and one outside it is
  refused for its time alone.
- `conformance_httptest_test.go`: `TestConformanceThroughAnHTTPTestServer`, an extra pass in every matrix cell with no
  Python: a Go `httptest.Server` whose handler is the in-process matcher serves the exchanges of each scenario that
  the socket pass runs (faults by hijacking and closing the connection, a manual clock for the seams), and the
  runner's usual checks read its verdict. It is not reported in the results file.
- `idempotency_key_test.go`: a table test of steps s1 to s8 of `requests/malformed-idempotency-key` at
  contract-v1.3.4 (256 characters, space, double quote, comma, backslash, trailing newline, tab, non-ASCII) on
  `PerformSearch` and `StartSearch`: each is an `*InvalidArgumentError` naming `IdempotencyKey` and sends no request;
  a second test records that the empty key, which is the scenario `requests/empty-idempotency-key` (`onlyFor` the
  other five SDKs, so Go doesn't run it), means "generate one" in Go.
- The typed decoders (`wire.go`): unexported wire structs for a search, a history page, the account and a v1.1
  webhook body, with lenient field types whose `UnmarshalJSON` never fails (`optText`, `optBool`, `optFloat`,
  `lenInt`, `lenTime`: `encoding/json` allocates a pointer before it finds a type mismatch and refuses `52.0`, so
  plain `*string` fields and `int64` fields would not match the contract) and a `queries` pointer that keeps "the
  API sent queries" for `IsComplete`. `readSearch`, `readPage`, `readAccount` and `readWebhook` decode with one
  `json.Unmarshal` and map once to the public models. Nothing calls them yet: `decode_differential_test.go`
  decodes 903 bodies (every reply body of the conformance scenarios, the webhook vectors and recorded bodies, the
  sample body and about 100 hand-written ones that give each field the wrong type) with the typed and the tree
  decoders and requires the same models or the same refusal.
- `memory_test.go`: `TestDecodeMemoryReport`, skipped unless `ALSOASKED_MEMORY_REPORT` is set, generates a depth-3
  search body at test time (`ALSOASKED_MEMORY_TERMS`, default 1,000, times `ALSOASKED_MEMORY_BRANCH`, default 8) and
  logs `GetSearch`'s peak heap above the baseline (`runtime/metrics`), the bytes allocated and the time. Before the
  typed decoder: a 68 MB body (230 terms) peaked at 555 MB (8.1×) and allocated 919 MB; a 300 MB body (1,000 terms,
  584,000 results) peaked at 2,380 MB and took 3.8 s.
- `memory_test.go`: `TestDecodeWebhookV1MemoryReport`, with the same settings, generates a v1 webhook body as the live
  API sends it (every descendant listed again at the top level, so about twice the size of the v1.1 body of the same
  terms) and logs `readWebhook`'s peak heap, bytes allocated and time. Before the typed v1 path: a 16 MB body (20
  terms) peaked at 91 MB (5.4×) and allocated 380 MB in 0.88 s; a 34 MB body (40 terms) peaked at 212 MB (6.2×) and
  allocated 760 MB in 1.3 s.
- The `conformance` and `coverage` mise tasks, now part of `check`, and the tools behind them:
  `internal/cmd/checkresults` compares `.cache/conformance-results.json` with the manifest through
  `conformance/tools/check_results.py`, taking the SDK version from `version.go` and the contract tag from the
  contract, and adding `--socket-pass` when `ALSOASKED_PASSES` lists `socket`; `internal/cmd/coverfloor` reads the
  coverage profile (merging the test binaries) and fails below 90 % overall or below 100 % in the webhook, retry and
  error files, locale constants excluded. The `test (Go 1.26)` and `test (Go 1.27)` jobs run the in-process pass, the
  wire cases and the results check, with Python 3.11 from `actions/setup-python`; the socket pass and the coverage
  floor run on Go 1.27 only. The workflow carries the template's `coverage-floor` block, and `.cache/` is ignored.
- `coverage_test.go`: tests of the webhook, retry and error branches that the scenarios and the earlier unit tests
  leave out (the body cap's use of a `Content-Length` header, a failing body read, the v1 normalisation's refusals,
  the retry loop's checks before a sleep, a failing sleep seam, a cancelled delete confirmation, a wait bound that
  passes between polls), so the webhook, retry and error files reach 100 % statement coverage.
- A loopback test of Go's keep-alive resend (`loopback_resend_test.go`, plan section 2.6): a raw TCP server keeps
  the first connection alive and kills it after reading a keyed POST, and the test checks that `net/http` resends
  that POST once, on a new connection, with the identical body and key, and that the SDK counts one attempt. The
  mock-server runs never see a resend, because the mock closes every connection.
- The conformance runner, in `conformance*_test.go` (package `alsoasked`, every top-level name prefixed `cf` so it
  never clashes with the library's own). `TestConformanceScenarios` plays every scenario and case of the pinned
  contract twice: in process, inside a `testing/synctest` bubble set to the scenario's start, against a scripted
  `http.RoundTripper` that checks the method, path, exact query, required, forbidden and once-only headers, the body
  with the request manifest's JSON types, the `Idempotency-Key` relations, the windows and the time-to-headers limit
  on the virtual clock and models resets, timeouts, truncated bodies and body gaps; and through the mock server on a
  manual virtual clock, with a child test process for the scenario that sets `HTTPS_PROXY`. A cancel step cancels the
  call's context at its virtual time, and a `deadline` argument is a context that reports a virtual `Deadline()`.
  `TestConformanceWebhookVectors` runs the vectors through the raw and request forms. The results file
  (`.cache/conformance-results.json`, or `ALSOASKED_RESULTS`) carries a trace for every in-process pass.
  `ALSOASKED_PASSES` (`in-process` by default, `socket`, `wire`) picks the passes. Tests of the runner itself cover
  the transport's checks and faults, the lanes, the manual clock, the matcher and the contract's checker vectors, and
  the missing-fixtures test fails in CI and skips elsewhere. Go meets every runtime condition of the manifest, so it
  claims none. `conformance-skips.json` holds one skip, `requests/malformed-idempotency-key`, whose empty key means
  "generate one" in Go.
- Unit tests for the untyped and Cloudflare error messages, the retryable flag of each typed error, the webhook
  error messages, a replayed POST's meta, a deleted replay and a poll's 429 sleep.
- `VerifyWebhook` and `VerifyWebhookRequest` with the fixed check order, the v1 body normalisation and the body cap,
  `alsoaskedtest.SignWebhookForTesting` and `SampleWebhookBody`. The sample body is a copy of the conformance
  suite's `full-success-depth-3-v1.1.json` in `alsoaskedtest/sample-webhook-body.body`, because a module zip holds
  no submodule files; a test compares the copy with the conformance file when the submodule is checked out. A test
  runs the conformance webhook vectors through both forms, and skips with a message when the submodule is empty.
- The client: configuration and its validation, the request loop over `net/http` with the retry policy (backoff,
  `Retry-After`, the 409 budget, ambiguous POST attempts resent with `async` and the same key), per-attempt
  time-to-headers and body-inactivity limits that never cut a body with a context deadline, `PerformSearch`,
  `StartSearch`, `WaitForSearch`, `IterateSearches`, `GetAccount`, `ListSearches`, `GetSearch`, `DeleteSearch`, the
  lenient decoders, the typed errors with their messages, and the internal seams (clock, sleep, randomness, keys) that
  tests replace through `withSeams`. The unit tests run on virtual time with `testing/synctest` over a fake HTTP
  stack, and against a loopback server.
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
- `version.go` with the unexported `const version` the release task reads (`0.0.0` until the first release), and
  the unexported `userAgent`, which builds `also-asked-go/<version> (go/<Go version>)` and a test of its form
  against the contract's User-Agent pattern.
- The sandbox smoke test, `internal/cmd/smoke`, with the `smoke` and `health:smoke` mise tasks and the `sandbox
  smoke` CI job that the release task requires on the commit it tags. It counts the requests of its injected client,
  skips with a `sandbox-smoke-skipped` annotation when credits or the rate limit are low, and fails under `-release`.
- The `release` mise task, the `health:audit` task for the weekly workflow, and `release.yml`, which on a pushed
  tag checks the version constant, the CI run on the commit and the module proxy's bytes, then publishes the release.
- `mise run examples:run`, which runs `internal/cmd/runexamples`: it builds the examples, starts the conformance mock
  server, opens an example session for each program, runs it with `ALSOASKED_BASE_URL` set to the session and compares
  its output with `examples/expected/<name>.txt` (`-- -write` records it), then runs each webhook handler on a loopback
  port and has the mock server deliver a valid, a tampered, a stale, an empty, an other-environment and a large event.
  `mise run examples:test` runs the handler tests, `mise run snippets` copies the example regions into the README, and
  the CI `examples` job runs the three, with Python 3.11 from `actions/setup-python` for the mock server.
- The full example set in the nested `examples` module: 25 programs under `core/`, `jobs/goroutines` and
  `serverless/lambda`, each with one snippet region and, where it runs against the mock server, its expected output in
  `examples/expected/`; the `net/http`, chi and gin webhook handlers, each with a test that delivers a valid, a
  tampered, a stale, an other-environment, an empty and a malformed event (`examples/internal/webhooktest`); and
  `examples/README.md`, the index. chi v5.5.0 and gin v1.12.0 are in `examples/go.mod` only.
- `Example*` functions for every operation and helper of the names table that has a doc-comment example, in
  `example_test.go` and `alsoaskedtest/example_test.go`. The ones that call the API read a local `httptest` server
  with fixed bodies, so they need no network and their `// Output:` comments are exact.
- The advisory `examples:vuln` mise task (govulncheck on the nested `examples/` module, which `vuln` doesn't scan) and
  a step for it in the CI `examples` job, with `continue-on-error`, so a finding is a report and not a gate (plan
  2.17). It reports GO-2026-7051 through `golang.org/x/net` v0.63.0, fixed in v0.64.0; `x/net` isn't bumped yet,
  because v0.64.0 is under the seven-day dependency cooldown until 2026-12-15 21:49 UTC.

### Changed

- The `handle_errors` example gives the advice "search X was created: call `WaitForSearch` with it, and don't perform
  the search again" to any error that carries a `SearchID`, before it branches on the type: a poll's typed 500 from
  `PerformSearch` still matches `ErrServer`, whose advice ("try again; no search was charged") was wrong for it.
- The conformance submodule moves from contract-v1.6.0 to the contract-v1.7.0 tag, three corrections: a typed
  `not_found` from `PerformSearch` gets no "was created" sentence, the no-request-sent sentence is shorter, and
  `SearchWaitTimeoutError.Unwrap` never returns `context.Canceled` (the fixes are the three commits before the pin).
- The `PerformSearch` doc's paragraph on errors that carry a `SearchID` is three short paragraphs, not one long
  sentence with nested parentheses.
- `CHANGELOG.md` lists only "Initial release" again: the earlier bullets for the contract-v1.6.0 corrections (a poll
  error of `PerformSearch` is not retryable, `SearchWaitTimeoutError.Unwrap`, the already-passed deadline) described
  changes to behaviour that was never released, so they don't belong in the notes of the first release.
- The conformance submodule moves from contract-v1.3.4 to the contract-v1.4.0 tag, which requires the pinned `gh`
  block in a tag-is-publish `release.yml` (this one has it) and corrects v1.3.4's class to a minor.
- The conformance submodule moves from contract-v1.4.0 to the contract-v1.5.0 tag, a correction (a minor) that adds
  `rate-limits/poll-429-backoff-grows` (501 results now). A poll's 429 without a usable `Retry-After` backs off by the
  429s that poll request has had in a row, this one included, where every one of them waited the first backoff
  (`backoff(1)`, 0.5 to 1 s) because a poll's 429 spends no `maxRetries` retry, so a poll that kept getting 429s was
  sent about once a second for the whole 20-minute wait. `exchange.record` counts the run (`rateLimitStreak`: it
  restarts at any other response), and `retryLoop.classify` hands it to the backoff for a poll's 429; a 429 with a
  usable `Retry-After` waits as before and still counts in the run, a poll's 429 still isn't a `maxRetries` retry, a
  5xx on the same poll is backed off by the retries it has spent, and the 429s of every other call are unchanged.
  `pollbackoff_test.go` checks the waits (0.5, 1 and 2 s with `maxRetries` 0), the `Retry-After` case, the 5xx after
  a run, the run starting again at the next poll, and a `GetAccount`'s 429s as before; the new scenario passes in the
  in-process, wire and socket passes.
- The conformance submodule moves from contract-v1.5.0 to the contract-v1.6.0 tag, a minor with four corrections from
  the review of this SDK: an error `PerformSearch` raises once the search ID is known is never retryable and says the
  search was created (`suffix.searchKnown`); `*SearchWaitTimeoutError` wraps the context error
  (`member.SearchWaitTimeoutError.unwrap`); a call that sent nothing ends with `suffix.notSent` (`attempts` 0); and
  a base URL with an empty port is refused. It adds `requests/base-url-refused#empty-port` and
  `#empty-port-http-loopback`, `lifecycle/deadline-passed-before-first-attempt` and
  `lifecycle/perform-search-poll-error-is-not-retryable`. The scenarios of the three corrections that aren't made
  yet fail from this pin until their commits follow.
- The `nofixtures` task requires `--- FAIL: TestConformanceFixturesArePresent` in the output of the `CI=true` run, so
  a copy that doesn't build, or a run that selects no test, no longer passes as the expected failure.
- `export_test.go` has one webhook-clock export, `WithWebhookNowForTesting(func() time.Time)`, which both
  `webhooks_test.go` and the conformance runner use (the runner had its own `WebhookNowOptions`); AGENTS.md lists
  every export of the file, and two doc comments in `conformance_httptest_test.go` that the rename had broken across
  lines are reflowed.
- The conformance submodule moves from contract-v1.3.2 to the contract-v1.3.4 tag (v1.3.3 added the scenario that
  `StartSearch` has no wait bound, and its pin had no entry; v1.3.4 splits the empty idempotency key out of
  `requests/malformed-idempotency-key`, so Go's skip is gone).
- The lint configuration no longer hides revive's `unused-parameter` and `unused-receiver` checks (the stub
  exclusion is gone); `unused-parameter` allows the reserved `opts` parameters, and the three unused receivers it
  found are unnamed or turned into functions.
- A plain `go test` without the conformance directory now passes and writes no results file: `TestMain` writes
  `.cache/conformance-results.json` only when a scenario result was recorded or `ALSOASKED_PASSES` or
  `ALSOASKED_RESULTS` is set, and skips the write when the contract is unreadable outside CI. The `nofixtures` mise
  task, run by the `test` jobs and by `check`, runs `go test` on a copy of the tracked files without `conformance/`
  and expects exit 0 and no `.cache`, and expects the missing-fixtures test to fail under `CI=true`.
- The conformance runner moves to the external test package `alsoasked_test` and drops its `cf` name prefix: it uses
  only exported names, and the test-only exports it needs (`SeamOptions`, `WebhookNowOptions`, `ClientBaseURL`,
  `ResolvedDefaults`, `SDKVersion`) live in `export_test.go`, which replaces `conformance_adapter_test.go`.
- Every model body (`GetAccount`, `ListSearches`, `GetSearch`, the polls, the POST's search and a webhook body) is
  read by the scanner of `wirescan.go` into the typed wire structs of `wire.go` and mapped once to the public
  models, where each body went through a generic `map[string]any` tree before. A tree costs about eight times the
  body: on a 68 MB depth-3 body (230 terms, 134,320 results) `GetSearch` peaked at 555 MB and allocated 919 MB;
  now 220 MB (3.2×) and 522 MB, in 0.5 s instead of 0.9 s. On a 300 MB body (1,000 terms, 584,000 results, the
  README's "about 250 MB" figure) it peaked at 2,380 MB in 3.8 s; now 998 MB (3.3×) in 2.5 s. What is left is the
  body, the wire tree and the models, all live at the end of the decoding; only a streaming decoder would go lower.
  The tree decoders moved to `decode_reference_test.go` as the oracle of the differential test and kept
  `parseJSON` for error bodies. `FuzzDecodeResponseBodies` and `FuzzDecodeWebhookBody` fuzz the typed decoders and
  compare their models with the tree decoders'.
- The v1 webhook body is no longer parsed into a generic tree, normalised, marshalled and decoded again: it is read
  once into the wire structs and normalised on them (`webhookv1.go`). The positions are rebuilt while mapping, a
  query's status comes from its kept results, and a copy of a child result at the top level is found by comparing
  the SHA-256 of each top-level result's canonical JSON (keys sorted, a repeated key keeping its last value, numbers
  by value, unknown fields counted) with those of the results below the kept roots, computed from the body's own
  bytes in one reused buffer, so no tree is built and the comparison is the one the tree gave. Peak heap above the
  baseline on a generated live v1 body, before and after: 16 MB (20 terms) 91 MB (5.4×), 380 MB allocated, 0.88 s;
  now 39 MB (2.4×), 49 MB, 0.15 s. 34 MB (40 terms) 212 MB (6.2×), 760 MB, 1.3 s; now 79 MB (2.3×), 98 MB, 0.27 s.
  A v1.1 body of 5 MB (the same 20 terms) is 3.1× to 3.2× either way. `coverfloor`'s list of files at 100 % names
  `webhookv1.go` where it named `webhookdecode.go`, which is gone.
- Doc comments: `PerformSearch`, `WithRequestTimeout` and `WithWaitTimeout` name every trigger of the async POST
  (a ctx deadline, a request timeout or a wait timeout below about 100 seconds) and what it costs a one-term
  search; `IterateSearches` gives its blocking time; `WithBaseURL` says the environment is still read from the key's
  prefix and checked against `WithEnvironment`; `WithMaxRetryWait` says "4.2 minutes".
- `VerifyWebhookRequest` wraps a body-read failure as `alsoasked: read the webhook body: …` (`errors.Is` and
  `errors.As` still reach the cause), and its doc comment says that any error that isn't a webhook error is that
  read error.
- `allDigits` is the one digit check (`onlyDigits` is gone), `wait` keeps one `firstGet` flag where `first` always
  matched it, and `VerifyWebhook` and `VerifyWebhookRequest` each check the signing key once, before `verifyBytes`.
- Every search path is built by one `searchPath`, which percent-encodes the ID, so `GetSearch`, `DeleteSearch`, the
  DELETE's confirming GET and the polls no longer build it four ways.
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
- The conformance submodule moves from contract-v1.1.18 to the contract-v1.3.2 tag. With it:
  - `SearchOptions.Depth` and `Fresh` are `*int` and `*bool`, like `NotifyWebhooks`, so a caller can send `depth: 0`
    and `fresh: false`; nil leaves the input out. The `search_options` example and the README use `new(3)` and
    `new(true)`. `ListSearches` and `IterateSearches` keep `page, count int`, where 0 leaves the input out.
  - `*SearchOutcomeUnknownError` has the exported `Cause`, the last attempt's error, and its `Unwrap` returns only
    `context.Canceled` or `context.DeadlineExceeded` when the call ended by its context, so `errors.Is(err,
    alsoasked.ErrServer)` and `errors.As` to `*APIError` no longer match it. The test that showed the old chain now
    shows the new one, and the `catch_errors` and `handle_errors` examples and the README no longer say it wraps the
    last response.
  - `APIError.Is` matches a 429 to `ErrRateLimit` only, whatever its type: every 429 is a rate-limit error.
  - The doc comments state the contract's new rules: the base URLs, option values and suffixes `NewClient` refuses,
    a closed client's `*ConfigurationError`, the `WithWaitTimeout` classes and its 0 and negative values, identical
    terms refused with a 422 (the `Queries`, `PerformSearch` and `StartSearch` comments said the server merges them),
    the timestamp, `Replayed` and repeated-header rules, the BOM and `id` cases of `*UnexpectedResponseError` and
    `*WebhookMalformedBodyError`, the webhook check order and signing-key rule, and `SearchInputs.Options`, which never
    holds the idempotency key. `SampleWebhookBody` is a live search, as the suite's sample body is, not a sandbox one.
  - The `configuration` example says why it turns retries off, as `snippets.py check` asks since contract v1.1.19.
- The examples module takes golang.org/x/net v0.63.0 and quic-go v0.59.1, the newest releases past the 7-day cooldown
  that fix the advisories gin v1.12.0's minimums carry, so govulncheck on it reports nothing it calls.
- The README is in its final form: the `safe_resend` region, the webhook rules (v1 bodies, the status for each webhook
  error, the whole-body buffering), the blocking times and network notes, and no mention of the stub. The `net/http`
  handler takes `startedHere`, so a version 1 body is queued only for a search this app started, and the handlers
  print `Queued search <id>` where the runner reads it. The `handle_errors`, `start_and_wait` and `configuration`
  examples changed to fit the mock sessions. `mise run lint` runs the snippet check with its concept coverage, no
  longer with `--no-coverage`.
- The chi and gin webhook handlers are advisory, as plan section 2.17 has it: `mise run examples:run` passes
  `-advisory chi,gin` to the runner, which reports their failures with a warning annotation and doesn't fail,
  `mise run examples:test` leaves them out, and the CI `examples` job runs them as `examples:test:advisory` with
  `continue-on-error`. The `net/http` handler of the README still gates.
- The chi and gin handlers are advisory in the build and the vet too: `mise run examples` formats, vets and builds only
  `core/`, `jobs/`, `serverless/` and `webhooks/nethttp` (and still runs the module-wide `go mod tidy -diff`), the new
  `mise run examples:advisory` does the same for chi and gin and runs in CI with `continue-on-error`, and
  `runexamples` builds each advisory handler on its own, so a build error of one prints `ADVISORY FAIL` and a warning
  annotation and the run goes on, while a build error of an example or of the `net/http` handler still fails it.
- The three webhook handlers say in a comment that any error other than the three webhook errors is the body's read
  error and answers 500, and the shared handler test has an unreadable body that checks it.
- The README's Configuration section no longer holds the blocking times or the proxy and certificate notes, which the
  contract keeps on the docs page, and says the 130-second request timeout is for a one-term `PerformSearch`. The quick
  start writes `alsoasked.LanguageEn` and `alsoasked.RegionGB`, as the options table asks; its output is unchanged.
- The docs of `ErrServer`, `APIError.Retryable`, `PerformSearch` and `WaitForSearch` say that an error from
  `PerformSearch` that carries a `SearchID` comes after the POST created and charged the search, even when
  `Retryable` is true or it matches `ErrServer` (a poll's 429 or typed 500, the contract's
  `lifecycle/poll-three-typed-500`): send nothing again and call `WaitForSearch` with that `SearchID`. The behaviour
  is unchanged: `Retryable` is still set from the response alone, as the scenario expects.
- `StartSearch`'s doc says the safe resend after a `SearchOutcomeUnknownError` works with `StartSearch` or
  `PerformSearch` (same terms, options and key), and that `PerformSearch` replays the search and waits for it, as the
  error's message advises; it said only `StartSearch`.
- The docs of the `terms` input of `PerformSearch` and `StartSearch` say the server trims each term, so send trimmed
  terms or trim before matching `Query.Term` to them (plan 2.3, R3-100), as `Query.Term`'s doc already did.
- The README, twelve examples and four `Example*` functions no longer dereference `search.Status` or `summary.Status`
  unguarded: `Status` is nil for a search the API sent without one (a non-deleted search whose queries are present
  still counts as complete, `decoding/missing-fields-search`), and `PerformSearch` returns such a search, so the
  print could panic. Each print sits behind `if search.Status != nil`, so the expected outputs of the examples are
  unchanged; the README snippets were refreshed with `mise run snippets`.
- Each `Example*` function that builds its client with the hidden `newExampleClient()` says in a comment that the
  client is built as in the README but pointed at a local test server, which godoc shows; they still run offline.
- `NewClient` refuses a base URL with an empty port (`https://example.com:/v1.1`, `http://127.0.0.1:/v1.1`,
  `http://[::1]:/v1.1`) with a `*ConfigurationError` ("The base URL port must be from 1 to 65535."), where the
  trailing colon was accepted and read as the default port; `WithBaseURL`'s doc lists it. The message never holds the
  userinfo or the key, as for the other base URL refusals.
- `AGENTS.md` says what `mise run check` covers (`lint`, `test`, `nofixtures`, `vuln`, `apidiff`, `names`, `examples`,
  `conformance` and `coverage`) and lists what CI also runs and `check` leaves out: `examples:test`, `examples:run`,
  `package`, `fuzz`, the socket-pass results check, the advisory examples tasks, the Go matrix and the smoke test; it
  said `check` runs what CI runs except the Go matrix.
- Every error `PerformSearch` raises once the search ID is known (a poll failed after the POST's 2xx, so `SearchID` is
  set) has `Retryable` false whatever its type (`*APIError`, `*APIConnectionError`, `*APITimeoutError`;
  `*UnexpectedResponseError` already was), and its message holds "Search {id} was created. To keep waiting for it,
  call WaitForSearch(ctx, "{id}"); don't perform it again." after the class's message and before the request-ID
  sentence (contract-v1.6.0, `lifecycle/perform-search-poll-error-is-not-retryable`). The type, `errors.Is` sentinel
  and `StatusCode` are unchanged, so a typed 500 still matches `ErrServer`. `searchState.performing` marks the state
  of `PerformSearch`; `exchange.searchKnown` and `knownSentence` apply the rule in `responseError`, `unexpected` and
  `connectionError`, so `WaitForSearch`, `StartSearch`'s POST and every other call are unchanged. The docs of
  `ErrServer`, `APIError.Retryable`, `APIConnectionError.Retryable` and `PerformSearch`, which said these errors are
  retryable and to check `SearchID`, say it now. `searchknown_test.go` covers typed 500s, untyped 502s, resets, a
  typed 404 and a 200 that isn't JSON, the same polls under `WaitForSearch`, and a failed POST.
- `*SearchWaitTimeoutError` has `Unwrap`, which returns `context.DeadlineExceeded` (or `context.Canceled`) when the
  caller's context ended the wait and nil when `WithWaitTimeout` did, so `errors.Is(err, context.DeadlineExceeded)`
  holds for a context deadline that ends a `PerformSearch` or `WaitForSearch` wait, as `call.deadline` says
  (contract-v1.6.0, the Go-only names row `member.SearchWaitTimeoutError.unwrap`; `mise run names` accepts it). The
  error keeps the context's error in an unexported `ctxErr`, given by `deadline` and by the poll gap
  (`waitTimedOut(…, byCtx)`); a cancel still returns the bare `ctx.Err()`. `waittimeout_test.go` covers a deadline in
  `WaitForSearch` and in `PerformSearch` and a wait timeout.
- A call whose context deadline had already passed before its first attempt sends nothing and returns an
  `*APITimeoutError` with `Attempts` 0, `Retryable` true and, instead of "No response; last attempt sent at …", the
  sentence "No request was sent: the call's time limit had passed, {method} {path}." (`suffix.notSent`,
  `lifecycle/deadline-passed-before-first-attempt`); `requestErrors.deadline` picks it when `attemptNumber` is 0. A
  context that was cancelled before the call still returns its own `context.Canceled`, with no request and no
  message to say an attempt was sent. `notsent_test.go` covers `GetAccount`, `PerformSearch` and `StartSearch` with an
  expired deadline and a cancelled context.
- `PerformSearch`'s doc no longer lists a poll's 429 among the errors that carry a `SearchID` and match
  `ErrRateLimit`: a poll's 429 is waited out, and a time limit that cuts the wait is a `*SearchWaitTimeoutError`. The
  other docs (`ErrRateLimit`, `APIError.Retryable`, `WithWaitTimeout`, the README) make no such claim.
- The docs of `SearchWaitTimeoutError` and its `Unwrap` say that `Unwrap` returns `context.DeadlineExceeded` when the
  caller's context deadline ended the wait and nil when `WithWaitTimeout` did, and that a cancel during a wait gives
  ctx's own `context.Canceled`, never this error. The code is unchanged: it still returns whatever context error it
  holds, which is only ever the deadline's, and `waittimeout_test.go` keeps checking it.
- The README, `PerformSearch` and `ErrServer` say that an error from `PerformSearch` with a `SearchID` still matches
  `ErrServer` or the other sentinels of the failed poll, so a retry loop must check `Retryable` (false there) or
  `SearchID`, never only `errors.Is(err, ErrServer)`.
- The README, twelve examples and four `Example*` functions print a nil `Status` as "unknown", one pattern
  everywhere (`status := "unknown"`, then the status when it is set, as `list_searches` did), where the
  `if search.Status != nil` guard printed nothing. The expected outputs are identical; the README snippets are
  refreshed with `mise run snippets`.
- A typed `not_found` `*APIError` (`ErrNotFound`) that `PerformSearch` raises after the search ID is known no longer
  gets the "Search {id} was created…" sentence, since the search is gone and waiting for it would 404 again
  (contract-v1.7.0, `lifecycle/poll-fails-after-retried-post#typed-404`); its `Retryable` stays false, and an untyped
  404 and every other class keep the sentence. `responseError` drops it for `typed.kind == "not_found"`;
  `searchknown_test.go` has a typed and an untyped 404 case, and `PerformSearch`'s doc says so.
- `suffix.notSent` reads "No request was sent, {method} {path}." and no longer repeats the time limit, which the
  class's own message ("The call's time limit passed before a response arrived.") already says (contract-v1.7.0,
  `lifecycle/deadline-passed-before-first-attempt`); `notsent_test.go` checks the whole sentence after the class's
  message.
- `SearchWaitTimeoutError.Unwrap` returns `context.DeadlineExceeded` when the caller's context deadline ended the wait
  and nil when `WithWaitTimeout` did, and its docs never offer `context.Canceled` for this type: a cancel during a
  wait returns the context's own error (contract-v1.7.0, which corrects the v1.6.0 row
  `member.SearchWaitTimeoutError.unwrap`). The code names the deadline explicitly instead of passing on whatever
  context error it holds; `waittimeout_test.go` keeps checking both cases and that `Canceled` never matches.

### Fixed

- Error construction redacts the API key from server-controlled error-facing text: API error type and message,
  validation field errors, `Allow`, `Location`, content types, body excerpts, error request/Ray IDs, causes and a
  wait error's last search. Response headers and bodies stay raw for decoding, retry timing and success metadata,
  so short keys such as `1` or `a` don't corrupt successful responses. `redact_test.go` covers each field, causes,
  error string/debug/JSON forms and short-key success bodies/metadata; `model_manifest_test.go` also checks that
  `Search`, `Account` and `SearchPage` JSON omit `meta` and its request ID.
- The transport asks for gzip with `Accept-Encoding: gzip` and decodes gzip bodies itself, using a reader that
  decodes concatenated members and ignores trailing bytes after a complete member that don't start another member
  (a lone `0x1f` included), while a following magic-prefixed member that is truncated/corrupt fails; net/http's
  automatic gzip reader rejected trailing bytes as a cut body, which made GETs retry. An empty body labelled gzip
  stays empty, so a 204 DELETE succeeds. Encodings it can't decode stay as sent so the existing
  `UnexpectedResponseError` path names them. `compression_test.go` covers the cases, including DELETE 204.
- `Client` tracks in-flight calls with an atomic counter. `Close` closes an owned HTTP client's idle connections
  immediately when idle, or when the last in-flight call ends if one was running; an injected client is never
  closed. `close_test.go` covers an owned busy client, an idle owned client and an injected client, and checks a
  call after Close reaches no transport.
- The conformance submodule moves to `contract-v1.11.0`; the Go suite runs the new decoding, lifecycle, base-URL,
  close and compressed-body scenarios with the in-process, wire and socket passes.
- The conformance runner now validates the real outcome, error and metadata expectation key sets, rejects
  malformed required-header expectations, requires EOF after a JSON value (including request bodies), reports a
  misspelled `stringFormsOmit` field, enforces `hasCause: false`, checks event-side `secretsAbsent` for webhook
  vectors, keeps a failure over a later skip in the results merge, runs non-local negative controls through the
  `httptest` pass, and self-tests the timeout fault with the SDK's own request timer. The in-process transport
  attaches each attempt's time-to-headers limit to its request, so concurrent attempts can't overwrite it; the
  `fuzz` task now runs `FuzzVerifyWebhookRequest` too.
- `reply.observedRayID()` is the one source for a response's Ray ID: the usable `CF-Ray` header, else for a response of
  300 or above a non-empty string body `ray_id` without a comma. `exchange.record()`, `metaOf()` and the Cloudflare
  message use it, so every attempt and redirect keeps its body Ray ID, a 2xx body's `ray_id` is ignored, and the old
  body fallback in `requestErrors.responseError()` is gone. `messages_test.go` covers per-attempt body IDs, mixed
  header/body order, redirects, invalid values (including numbers) and 2xx bodies.
- The typed decoders match JSON keys exactly. `encoding/json` also matches a key that differs only in case, so
  `{"ID":"a"}` decoded to a search, `{"Id":"acc"}` to an account, `"Status"`, `"QUERIES"` and `"Created_At"` were read
  as the real fields, a v1 body with `"Event_ID"` was taken for a v1.1 one and `"EVENT_ID":5` made a v1 body
  malformed; the contract ignores unknown fields at every level (`decoding/2xx-without-id`). `wirescan.go` reads the
  body in place instead of `json.Unmarshal`: `json.Valid` and the UTF-8 and BOM checks first, then a walk over the
  bytes that matches each key by its unescaped bytes and hands the value to its lenient type, so nothing is copied
  or buffered (`json.Decoder` would hold a copy of the body) and a repeated key keeps its last value. `GetSearch`
  on a 5 MB body peaks at 19 MB (3.2×) against 18 MB (3.1×) and runs in 41 ms against 46 ms. The differential test
  and both decoder fuzz targets (run for 150 s each) now cover keys in another case, escaped keys, repeated keys and
  v1 copies that differ only in number spelling, string escapes or unknown fields.
- An attempt that the context's deadline ends counts as timed out, as `transport.go`'s comment already said, so the
  `Cause` of a `SearchOutcomeUnknownError` after a deadline is an `*APITimeoutError` ("The request timed out.") that
  still matches `context.DeadlineExceeded`, as the contract's `ApiTimeoutError` row asks ("the deadline expired with
  no response"); a cancel stays an `*APIConnectionError`.
- A timestamp whose offset has more than 59 minutes (`+01:60`, `+01:99`) isn't RFC 3339 and decodes as missing,
  where it was read as a longer offset.
- `Account.Format` has a value receiver, so an `Account` value, a slice or struct holding one and `slog`'s text
  handler print without the Email and Name too, not only a `*Account`. `LogValue` would close the JSON handler's
  `json.Marshal` path as well, but the names check refuses an unlisted `Account.LogValue`, so it waits for a contract
  change.
- `SECURITY.md` writes the email address in angle brackets, as the Markdown lint asks.
