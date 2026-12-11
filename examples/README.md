# Examples

A nested Go module (`examples/go.mod`) that builds against the SDK in this repository through a `replace`
directive, so framework dependencies never enter the SDK's `go.mod`. Each directory is one program with one snippet
region; the README copies every region except `handle_errors`.

| Example | Shows | Run |
|---|---|---|
| [core/quickstart](core/quickstart/main.go) | The README quick start: `NewClientFromEnv`, `PerformSearch`, each query's questions or status, and the credits left | `go run ./core/quickstart` |
| [core/search_options](core/search_options/main.go) | A search with a language, a region and a depth | `go run ./core/search_options` |
| [core/start_and_wait](core/start_and_wait/main.go) | `StartSearch`, then `WaitForSearch` with `WithWaitTimeout` | `go run ./core/start_and_wait` |
| [core/idempotency_key](core/idempotency_key/main.go) | Create the key before the call and keep it with the job | `go run ./core/idempotency_key` |
| [core/configuration](core/configuration/main.go) | `NewClientFromEnv` with client options | `go run ./core/configuration` |
| [core/catch_errors](core/catch_errors/main.go) | The few error branches most code needs, ending with a default | `go run ./core/catch_errors` |
| [core/handle_errors](core/handle_errors/main.go) | One branch per error class, with `errors.As` and `errors.AsType`, printing the request ID, Ray ID and `Retryable` | `go run ./core/handle_errors` |
| [core/sign_webhook](core/sign_webhook/main.go) | Sign a sample webhook body for a test of your handler; needs no server | `go run ./core/sign_webhook` |
| [webhooks/nethttp](webhooks/nethttp/main.go) | The README webhook handler on `net/http` with `VerifyWebhookRequest` | `go run ./webhooks/nethttp` |

Run them from this directory with `ALSOASKED_API_KEY` set to a sandbox key, or with `ALSOASKED_BASE_URL` pointing at
the conformance mock server. The SDK is a signature-only stub for now, so every example panics with "not
implemented".
