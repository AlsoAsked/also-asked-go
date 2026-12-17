# Examples

Every example is one complete program or handler with one snippet region, which the README and the docs copy. This
directory is a nested Go module (`go.mod`) that builds against the SDK in this repository through a `replace`
directive, so framework dependencies (chi, gin) stay out of the SDK's `go.mod` and out of its module zip.

To check them all from the repo root, run `mise run examples` (formats, vets and builds the module),
`mise run examples:test` (the handler tests, driven by signed sample deliveries) and `mise run examples:run`. That
starts the conformance mock server, opens an example session for each program, runs it with `ALSOASKED_BASE_URL` set to
the session and compares its output with [expected/](expected/), then runs each webhook handler on a loopback port and
has the mock server deliver a valid, a tampered, a stale, an empty, an other-environment and a large event to it. Only
the `net/http` handler of the README gates: the chi and gin handlers are advisory, so `mise run examples:run` reports
their build and run failures without failing, and CI runs `mise run examples:advisory` and
`mise run examples:test:advisory` with `continue-on-error`.
`mise run examples:run -- -write` records the output as the expected files. `mise run snippets` copies each region
into the README.

To run one by hand, set the environment variables its row names (usually `ALSOASKED_API_KEY` to a sandbox key;
`verify_webhook` also needs `ALSOASKED_WEBHOOK_SIGNING_KEY`; the signing and testing examples need no key) and run
`go run ./<group>/<name>` from this directory.

## Operations and helpers

| Example | Shows | Run |
|---|---|---|
| [core/quickstart](core/quickstart/main.go) | The README quick start: `NewClientFromEnv`, `PerformSearch`, each query's questions or status, and the credits left | `go run ./core/quickstart` |
| [core/get_account](core/get_account/main.go) | `Credits`, `PlanCredits`, `PayAsYouGoCredits` and `Meta.RateLimit` | `go run ./core/get_account` |
| [core/perform_search](core/perform_search/main.go) | One term, with every search input set | `go run ./core/perform_search` |
| [core/search_options](core/search_options/main.go) | A search with a language, a region and a depth | `go run ./core/search_options` |
| [core/start_and_wait](core/start_and_wait/main.go) | `StartSearch`, then `WaitForSearch` with `WithWaitTimeout` | `go run ./core/start_and_wait` |
| [core/get_search](core/get_search/main.go) | `GetSearch`, then `ResultsDepthFirst()` to print every question | `go run ./core/get_search` |
| [core/delete_search](core/delete_search/main.go) | `DeleteSearch` | `go run ./core/delete_search` |
| [core/list_searches](core/list_searches/main.go) | One page of the search history, with the rate limit its response reports | `go run ./core/list_searches` |
| [core/iterate_searches](core/iterate_searches/main.go) | The whole search history, resuming from the error's `Page` after a rate limit | `go run ./core/iterate_searches` |
| [core/verify_webhook](core/verify_webhook/main.go) | Raw bytes and headers, no framework; the key from `ALSOASKED_WEBHOOK_SIGNING_KEY` | `go run ./core/verify_webhook` |
| [core/sign_webhook](core/sign_webhook/main.go) | Sign a sample webhook body for a test of your handler; needs no server | `go run ./core/sign_webhook` |
| [core/idempotency_key](core/idempotency_key/main.go) | Create the key before the call and keep it with the job | `go run ./core/idempotency_key` |
| [core/custom_http_client](core/custom_http_client/main.go) | An injected `http.RoundTripper` through `WithHTTPClient`, with redirects still off | `go run ./core/custom_http_client` |
| [core/configuration](core/configuration/main.go) | `NewClientFromEnv` with client options | `go run ./core/configuration` |

## Error handling

| Example | Shows | Run |
|---|---|---|
| [core/handle_errors](core/handle_errors/main.go) | One branch per error class, with `errors.As` and `errors.AsType`, printing the request ID, Ray ID and `Retryable` | `go run ./core/handle_errors` |
| [core/catch_errors](core/catch_errors/main.go) | The few error branches most code needs, ending with a default | `go run ./core/catch_errors` |
| [core/safe_resend](core/safe_resend/main.go) | `*SearchOutcomeUnknownError`, resent with `IdempotencyKey` before `RetryBefore` | `go run ./core/safe_resend` |
| [core/retry_loop](core/retry_loop/main.go) | Your own retry loop, with the key created outside it | `go run ./core/retry_loop` |
| [core/rate_limits](core/rate_limits/main.go) | `WithMaxRetryWait`, the error's `RetryAfter` and pacing from `Meta.RateLimit` | `go run ./core/rate_limits` |
| [core/timeouts_and_cancellation](core/timeouts_and_cancellation/main.go) | `WithRequestTimeout`, a context deadline, and the key still known after a timeout | `go run ./core/timeouts_and_cancellation` |
| [core/wait_timeout](core/wait_timeout/main.go) | `*SearchWaitTimeoutError`, then `WaitForSearch` with the error's `SearchID` | `go run ./core/wait_timeout` |

## Workloads

| Example | Shows | Run |
|---|---|---|
| [jobs/goroutines](jobs/goroutines/main.go) | A pool of goroutines reading jobs that carry their idempotency key: a buffered channel, `sync.WaitGroup.Go` and `signal.NotifyContext` | `go run ./jobs/goroutines` |
| [serverless/lambda](serverless/lambda/main.go) | A Lambda-style handler: `StartSearch` with a deadline and `WithMaxRetryWait(0)` | `go run ./serverless/lambda` |
| [core/bulk_search](core/bulk_search/main.go) | About 1,000 terms in batches, paced by `Meta.RateLimit`, with `NotifyWebhooks: new(false)` and `WaitForSearch` | `go run ./core/bulk_search` |
| [core/testing](core/testing/main.go) | Your own code tested with an injected `http.RoundTripper` and signed webhooks | `go run ./core/testing` |

## Webhook handlers

Each answers 401 to `*WebhookVerificationError`, a 2xx and a log line to `*WebhookMalformedBodyError` and 413 to
`*WebhookBodyTooLargeError`, ignores an event from the other environment, queues `event.Search.ID` and reads its key
from `ALSOASKED_WEBHOOK_SIGNING_KEY`. None of the three frameworks sets a default body limit, so the SDK's own applies:
each handler raises its 32 MiB default to 1 GiB with `WithMaxBodyBytes` to accept large searches. Each has a
`main_test.go` that delivers a valid, a tampered, a stale, an other-environment, an empty and a malformed event with
`alsoaskedtest`. Run a handler
with `ALSOASKED_API_KEY`, `ALSOASKED_WEBHOOK_SIGNING_KEY` and, to change the port 3000, `PORT` set.

| Example | Shows | Run |
|---|---|---|
| [webhooks/nethttp](webhooks/nethttp/main.go) | The README handler on `net/http` | `go run ./webhooks/nethttp` |
| [webhooks/chi](webhooks/chi/main.go) | The same on chi | `go run ./webhooks/chi` |
| [webhooks/gin](webhooks/gin/main.go) | The same on gin, verifying `c.Request` | `go run ./webhooks/gin` |
