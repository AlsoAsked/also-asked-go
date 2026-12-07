# AlsoAsked Go client

Package `github.com/AlsoAsked/also-asked-go`, import `github.com/AlsoAsked/also-asked-go`

Pre-release; names may change before 1.0.0. This is a signature-only stub: nothing is published, and every call
panics with "not implemented".

The Go client for the [AlsoAsked API](https://developers.alsoasked.com): perform searches, read the search history
and verify webhook events. It has no dependencies outside the standard library.

## Install

```sh
go get github.com/AlsoAsked/also-asked-go
```

Needs Go 1.26 or later. Import the package with the alias `alsoasked`.

## Quick start

Create a sandbox key at <https://alsoasked.com/developer/keys> (any plan) and set `ALSOASKED_API_KEY`.

<!-- snippet: quickstart -->
```go
package main

import (
	"context"
	"fmt"
	"log"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	search, err := client.PerformSearch(context.Background(), []string{"how to brew coffee"}, nil)
	if err != nil {
		log.Fatal(err)
	}
	for _, query := range search.Queries {
		if query.IsSuccess() {
			fmt.Println(query.Term)
			for result := range query.ResultsDepthFirst() {
				fmt.Println("  " + result.Question)
			}
		} else {
			fmt.Printf("%s: %s\n", query.Term, query.Status)
		}
	}
	if credits := search.Meta.Credits; credits != nil {
		fmt.Println("credits:", *credits)
	}
}
```

`PerformSearch` waits until the search is complete: typically 15 to 30 seconds, and up to 20 minutes. In a web
request, use `StartSearch` and a webhook instead.

## Configuration

- The key's prefix picks the API: `aa-live-` the live API, `aa-sandbox-` the sandbox. `NewClient(key, opts...)` takes
  the options `WithEnvironment` (an assertion, checked against the key), `WithBaseURL`, `WithRequestTimeout`,
  `WithMaxRetries`, `WithMaxRetryWait`, `WithHTTPClient` and `WithUserAgentSuffix`. Durations are `time.Duration`.
- `NewClientFromEnv()` also reads `ALSOASKED_BASE_URL` when it is set, for example to reach a mock server.
- A `Client` is immutable and safe for concurrent use; create one and share it.
- Search inputs are the fields of `*alsoasked.SearchOptions` (`nil` for none): `Language`, `Region`, `Depth`,
  `Fresh`, `NotifyWebhooks`, `Coordinates` and `IdempotencyKey`. A zero field leaves the input out, so the server's
  default applies. `NotifyWebhooks` is a `*bool`: write `NotifyWebhooks: new(false)`, which needs Go 1.26.
- Language and region codes are case-sensitive and are the API's codes (`alsoasked.LanguageIw`, not `he`, for
  Hebrew), so use the constants.
- Every method takes a `context.Context` first, and every method except `PerformSearch` and `WaitForSearch` takes
  trailing `...alsoasked.RequestOption` values (none exist yet). The two wait calls take `...alsoasked.WaitOption`,
  such as `alsoasked.WithWaitTimeout(d)`.

## Errors

Responses come back as `*alsoasked.APIError`; match its type with `errors.Is` and the `Err...` sentinels. Errors that
carry their own data are typed: match them with `errors.As`, or `errors.AsType` from Go 1.26. Check for
`*alsoasked.SearchOutcomeUnknownError` first, because it wraps the last response's error. Every switch needs a
default branch, because later releases can add error types.

<!-- snippet: handle_errors -->
```go
package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err == nil {
		var account *alsoasked.Account
		if account, err = client.GetAccount(context.Background()); err == nil {
			fmt.Println(account.Credits, "credits")
			return
		}
	}
	advice, requestID, rayID, retryable := describe(err)
	fmt.Printf("%v: %s\nrequest ID %q, Ray ID %q, retryable %t\n", err, advice, requestID, rayID, retryable)
}

// describe says what to do about err, with the IDs to give support and whether sending the same call again is
// safe. Every error class has a branch, and the last return is the default for errors a later version adds.
func describe(err error) (advice, requestID, rayID string, retryable bool) {
	// Check SearchOutcomeUnknownError first: it wraps the last response's error, which can match a sentinel
	// such as ErrServer although the search may have been created and charged.
	if e, ok := errors.AsType[*alsoasked.SearchOutcomeUnknownError](err); ok {
		advice = "resend with the same terms in the same order and IdempotencyKey " + e.IdempotencyKey +
			" before " + e.RetryBefore.Format(time.RFC3339)
		return advice, e.RequestID, e.RayID, e.Retryable
	}
	// The classic errors.As; errors.AsType (Go 1.26) does the same with no variable.
	var apiErr *alsoasked.APIError
	if errors.As(err, &apiErr) {
		return responseAdvice(err), apiErr.RequestID, apiErr.RayID, apiErr.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.SearchWaitTimeoutError](err); ok {
		return "call WaitForSearch with " + e.SearchID + "; don't perform the search again", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.SearchDeletedError](err); ok {
		return "the search was deleted", e.RequestID, e.RayID, e.Retryable
	}
	// Check the timeout before the connection error: an *APITimeoutError matches both.
	if e, ok := errors.AsType[*alsoasked.APITimeoutError](err); ok {
		return "try again, or raise WithRequestTimeout", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.APIConnectionError](err); ok {
		return "check the network, then try again", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.UnexpectedResponseError](err); ok {
		return "give support the request ID", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.ConfigurationError](err); ok {
		return "fix the API key or the client options", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.InvalidArgumentError](err); ok {
		return "fix " + e.Argument + "; nothing was sent", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.WebhookVerificationError](err); ok {
		return "answer 401 (" + string(e.Reason) + ")", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.WebhookMalformedBodyError](err); ok {
		return "answer 2xx and log the event", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.WebhookBodyTooLargeError](err); ok {
		return "answer 413 and log the event", e.RequestID, e.RayID, e.Retryable
	}
	return "an error this version of the example doesn't know", "", "", false
}

// responseAdvice branches on the error type of an *APIError with errors.Is, with a default for types a later
// server adds.
func responseAdvice(err error) string {
	switch {
	case errors.Is(err, alsoasked.ErrAuthentication):
		return "check the API key, and that API access is on for the account"
	case errors.Is(err, alsoasked.ErrInsufficientPlan):
		return "the plan has no API access"
	case errors.Is(err, alsoasked.ErrInsufficientCredits):
		return "buy credits, or wait for the plan's credits to reset"
	case errors.Is(err, alsoasked.ErrBadRequest):
		return "the request body wasn't valid JSON"
	case errors.Is(err, alsoasked.ErrValidation):
		return "fix the inputs the field errors name"
	case errors.Is(err, alsoasked.ErrNotFound):
		return "the search isn't in the search history"
	case errors.Is(err, alsoasked.ErrUnknownEndpoint):
		return "check that the base URL ends with /v1.1"
	case errors.Is(err, alsoasked.ErrMethodNotAllowed):
		return "check the base URL; the method isn't allowed there"
	case errors.Is(err, alsoasked.ErrIdempotencyKeyMismatch):
		return "use a new idempotency key for a different search"
	case errors.Is(err, alsoasked.ErrRateLimit):
		return "wait for RetryAfter, then try again"
	case errors.Is(err, alsoasked.ErrServer):
		return "try again; no search was charged"
	default:
		return "try again later, and give support the request ID"
	}
}
```

`Retryable` says whether sending the exact call again is safe. It is false on `SearchOutcomeUnknownError`: the search
may have been created and charged, so resend with the same terms in the same order, the same options and
`SearchOptions.IdempotencyKey` set to the error's `IdempotencyKey`, before its `RetryBefore`.

## Retrying yourself

Create the idempotency key outside your retry loop with `client.NewIdempotencyKey()`, and pass it in
`SearchOptions.IdempotencyKey` on every attempt, with the same terms in the same order. A resend within 24 hours
returns the search the key created without charging again.

## Queue jobs

Store the idempotency key with the job when you enqueue it, and pass it on every run, so a redelivery or a cron
re-run gets the same search back.

## Webhooks

Verify each delivery inside the request handler, then queue the event's `Search.ID`. This `net/http` handler answers
401 to a request that fails verification, 2xx to an authentic body it can't use, 413 to a body over the limit, and 2xx
to an event from the other environment, which it ignores.

<!-- snippet: webhooks_nethttp -->
```go
package main

import (
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	signingKey := os.Getenv("ALSOASKED_WEBHOOK_SIGNING_KEY")
	jobs := make(chan string, 1000)
	go func() {
		for searchID := range jobs {
			log.Printf("search %s changed", searchID)
		}
	}()
	http.HandleFunc("POST /webhooks/alsoasked", func(w http.ResponseWriter, r *http.Request) {
		// net/http sets no body limit; VerifyWebhookRequest reads at most 1 GiB (WithMaxBodyBytes changes it).
		event, err := alsoasked.VerifyWebhookRequest(r, signingKey)
		if err != nil {
			w.WriteHeader(webhookErrorStatus(err))
			return
		}
		// One signing key signs live and sandbox: ignore the other environment's events. A v1 body has no
		// environment; accept it only for a search ID this app made.
		if event.Environment != nil && *event.Environment != client.Environment() {
			w.WriteHeader(http.StatusOK)
			return
		}
		// Queue the search ID and answer at once; the job deduplicates on event.EventID.
		select {
		case jobs <- event.Search.ID:
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	server := &http.Server{Addr: "127.0.0.1:3000", ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(server.ListenAndServe())
}

// webhookErrorStatus answers a delivery VerifyWebhookRequest refused.
func webhookErrorStatus(err error) int {
	if _, ok := errors.AsType[*alsoasked.WebhookVerificationError](err); ok {
		return http.StatusUnauthorized
	}
	if _, ok := errors.AsType[*alsoasked.WebhookMalformedBodyError](err); ok {
		log.Printf("ignoring a malformed webhook body: %v", err)
		return http.StatusOK
	}
	if _, ok := errors.AsType[*alsoasked.WebhookBodyTooLargeError](err); ok {
		log.Printf("webhook body too large: %v", err)
		return http.StatusRequestEntityTooLarge
	}
	log.Printf("webhook error: %v", err)
	return http.StatusInternalServerError
}
```

| Framework | Handler | Body limit |
|---|---|---|
| `net/http` | [examples/webhooks/nethttp](examples/webhooks/nethttp/main.go) | None; the SDK's 1 GiB cap applies (`WithMaxBodyBytes`) |
| chi | not written yet | None, unless you add `middleware.RequestSize`; the SDK's cap applies |
| gin | not written yet | None for `c.Request.Body`; the SDK's cap applies |

- AlsoAsked waits 30 seconds for the whole delivery, so receive, verify and answer within that time. A handler that
  answers later may still have received the event, and it is sent again with the same `event_id`.
- Answer with an empty or tiny body; a response body over 1 MiB fails the attempt.
- HTTPS endpoints need a valid certificate from a public CA, with its full chain.
- Redirects aren't followed. There are up to 10 attempts over about 45 minutes. Every retry has a new timestamp and
  signature, the same `event_id`, and a body rebuilt from the current search. Deduplicate on `event.EventID` and
  branch on `event.Search.Status`.
- Test your handler with `alsoaskedtest.SignWebhookForTesting`.

## Rate limits

The API allows 200 requests per rolling 5 minutes, per API key and per IP. The SDK sleeps out a 429's `Retry-After`
up to `WithMaxRetryWait` (60 seconds by default), then returns an `*alsoasked.APIError` that matches
`alsoasked.ErrRateLimit`, with `RetryAfter`. Pace a long walk of the search history with `ListSearches` and its
`Meta.RateLimit`.

## Large bodies

A 1,000-term search is about 67 MB at depth 2 and about 250 MB at depth 3. The client reads each response and
webhook body into memory. For searches that large, set `NotifyWebhooks: new(false)` and poll.

## Blocking times

Worst case to the last response headers, under the defaults:

| Call | Worst case |
|---|---|
| `GetAccount`, `ListSearches`, `GetSearch`, `DeleteSearch` | about 2.5 minutes |
| `StartSearch` | about 2.8 minutes |
| `PerformSearch`, one term (the `POST`) | about 4.2 minutes |
| `PerformSearch` and `WaitForSearch`, whole call | 20 minutes (`WithWaitTimeout`) |

Reading a large body adds time that only the body inactivity limit bounds. A deadline on the `context.Context` is
the only total bound; serverless handlers should set one and `WithMaxRetryWait(0)`.

## Network

The SDK's own HTTP client uses a copy of `http.DefaultTransport`, so it takes the proxy from `HTTPS_PROXY` and
`NO_PROXY`, and never proxies a loopback host. TLS trusts the system's CA certificates, so `FROM scratch` and other
minimal images need the `ca-certificates` package. For anything else, pass your own `*http.Client` with
`WithHTTPClient`; the SDK never follows its redirects and sets the time limits itself.

## Verifying a release

Nothing is released yet. A release is its Git tag, and the Go checksum database records each version's hash.
`gh release verify vX.Y.Z -R AlsoAsked/also-asked-go` will check GitHub's immutable-release attestation of the tag
and commit.

## Support policy

This SDK targets the AlsoAsked API v1.1. It supports the two newest Go releases; the `go` line in `go.mod` moves
only in a minor release, once the older Go is end of life. Only the latest major version gets fixes. Report security
problems as [SECURITY.md](SECURITY.md) says.

## Links

- [API reference](https://developers.alsoasked.com) and its [llms.txt](https://developers.alsoasked.com/llms.txt)
- [Examples](examples/)
- [Changelog](CHANGELOG.md)
