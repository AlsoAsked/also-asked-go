# Examples

A nested Go module (`examples/go.mod`) that builds against the SDK in this repository through a `replace`
directive, so framework dependencies never enter the SDK's `go.mod`. Each directory is one program with one snippet
region, which the README copies.

| Example | Shows | Run |
|---|---|---|
| [core/quickstart](core/quickstart/main.go) | The README quick start: `NewClientFromEnv`, `PerformSearch`, each query's questions or status, and the credits left | `go run ./core/quickstart` |
| [core/handle_errors](core/handle_errors/main.go) | One branch per error class, with `errors.As` and `errors.AsType`, printing the request ID, Ray ID and `Retryable` | `go run ./core/handle_errors` |
| [webhooks/nethttp](webhooks/nethttp/main.go) | The README webhook handler on `net/http` with `VerifyWebhookRequest` | `go run ./webhooks/nethttp` |

Run them from this directory with `ALSOASKED_API_KEY` set to a sandbox key, or with `ALSOASKED_BASE_URL` pointing at
the conformance mock server. The SDK is a signature-only stub for now, so every example panics with "not
implemented".
