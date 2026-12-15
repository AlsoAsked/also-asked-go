# AlsoAsked Go SDK

The official Go client for the [AlsoAsked API](https://developers.alsoasked.com). Give it a list of terms and get back
the People Also Ask questions for each one, as a tree of typed structs.

> This is a pre-release; names may change before 1.0.0. Nothing is published yet.

## Install

```sh
go get github.com/AlsoAsked/also-asked-go
```

Requires Go 1.26 or later. The SDK has no dependencies outside the standard library. Import it with the alias
`alsoasked`, as every example here does. Go 1.26 is also what lets the examples write `new(3)` or `new(false)` to set
an optional field, and `errors.AsType` to match an error.

## Quick start

Create an API key at <https://alsoasked.com/developer/keys> and set it as `ALSOASKED_API_KEY`. Start with a sandbox
key (`aa-sandbox-...`): any account can create one, and the sandbox API returns test results and uses separate sandbox
credits. A live key (`aa-live-...`) calls the live API, which needs a Pro plan.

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
	search, err := client.PerformSearch(
		context.Background(),
		[]string{"how to brew coffee"},
		&alsoasked.SearchOptions{Language: alsoasked.LanguageEn, Region: alsoasked.RegionGB},
	)
	if err != nil {
		log.Fatal(err)
	}
	for _, query := range search.Queries {
		fmt.Println(query.Term)
		if !query.IsSuccess() {
			fmt.Println("  status:", query.Status)
		}
		for result := range query.ResultsDepthFirst() {
			fmt.Println("  " + result.Question)
		}
	}
	if credits := search.Meta.Credits; credits != nil {
		fmt.Println("Credits left:", *credits)
	}
}
```

Three things to know before you build on this:

- **`PerformSearch` waits for the results**, typically 15 to 30 seconds. In a web request, use `StartSearch` and a
  [webhook](#webhooks) instead.
- **Every term has its own status.** A search with the status `success` can still hold a term with `no_results` or
  `error`, so check `query.IsSuccess()`.
- **Results are a tree.** Each question has the questions that appeared under it:

```text
Search          ID, Status, Depth, Language, Region, CreatedAt
├─ Meta         RequestID, Credits, RateLimit
└─ Queries[]    one Query per term: Term, Status
   └─ Results[]     Result: Question, AnswerExcerpt, AnswerHref, AnswerPageTitle, AiOverview,
                    AiOverviewHrefs, AiOverviewPageTitles, Position
      └─ Results[]  the child questions, down to the search's depth
```

`ResultsDepthFirst()` on a search or query walks the whole tree in one loop; on a result it walks its descendants,
starting with its children.

Each shorter example below is the marked snippet region of a complete program in
[`examples/`](https://github.com/AlsoAsked/also-asked-go/tree/main/examples); some need extra imports or helper
functions shown in the linked program.

## What the client does

| Call | What it does |
|---|---|
| `PerformSearch(ctx, terms, options)` | Perform a search and wait until it is complete. Costs credits. |
| `StartSearch(ctx, terms, options)` | Start a search and return at once. Costs credits. |
| `WaitForSearch(ctx, searchID)` | Wait for a search you started, polling until it is complete. |
| `GetSearch(ctx, searchID)` | Get a search and its results, in whatever state it is. |
| `ListSearches(ctx, page, count)` | Get one page of the search history, newest first. |
| `IterateSearches(ctx, page, count)` | Loop over the whole search history. |
| `DeleteSearch(ctx, searchID)` | Delete a search from the search history. |
| `GetAccount(ctx)` | Get the account, its plan and the credits left. |
| `alsoasked.VerifyWebhookRequest(r, signingKey)` | Check a webhook request is from AlsoAsked and read its event. |
| `alsoasked.VerifyWebhook(rawBody, headers, signingKey)` | The same check, when you already hold the body and the headers. |

Every method and every field has a doc comment, so your editor (or your coding assistant) shows the details where you
need them.

## Search options

<!-- snippet: search_options -->
```go
search, err := client.PerformSearch(
	context.Background(),
	[]string{"When to plant out broad beans?", "How to grow broad beans?"},
	&alsoasked.SearchOptions{Language: alsoasked.LanguageEn, Region: alsoasked.RegionGB, Depth: new(3)},
)
if err != nil {
	log.Fatal(err)
}
status := "unknown"
if search.Status != nil {
	status = string(*search.Status)
}
fmt.Printf("Search %s: %s\n", search.ID, status)
```

The options are the fields of `alsoasked.SearchOptions`. A field left at its zero value (`nil` for the pointers), or
`nil` in place of the struct, leaves that input out, so the API's default applies.

| Field | API default | What it does |
|---|---|---|
| `Language`, `Region` | `en`, `us` | Use the constants, such as `alsoasked.LanguageEn` and `alsoasked.RegionGB`: the codes are the API's own and case-sensitive. |
| `Depth` | 2 | Levels of child questions, 1 to 3. It is an `*int`: `new(3)` sends 3. |
| `Fresh` | `false` | Fetch new results even when the API has stored results for a term. It is a `*bool`: `new(true)` turns it on. |
| `Coordinates` | none | An `&alsoasked.Coordinates{Latitude: ..., Longitude: ...}` to search from. |
| `NotifyWebhooks` | `true` | Send webhook events for this search. It is a `*bool`: `new(false)` turns them off. |
| `IdempotencyKey` | generated | See [Retrying without paying twice](#retrying-without-paying-twice). |

A term costs one credit at depth 1 or 2 and four at depth 3. Terms the API already has stored results for are free,
unless you set `Fresh: new(true)`.

## Start now, collect later

`StartSearch` returns as soon as the search exists. Collect the results from a webhook, or wait for them yourself:

<!-- snippet: start_and_wait -->
```go
ctx := context.Background()
pending, err := client.StartSearch(ctx, []string{"When to plant out broad beans?"}, nil)
if err != nil {
	log.Fatal(err)
}
fmt.Printf("Started %s, complete: %t\n", pending.ID, pending.IsComplete())

search, err := client.WaitForSearch(ctx, pending.ID, alsoasked.WithWaitTimeout(2*time.Minute))
if err != nil {
	log.Fatal(err)
}
status := "unknown"
if search.Status != nil {
	status = string(*search.Status)
}
fmt.Printf("%s: %s\n", search.ID, status)
```

## Webhooks

`alsoasked.VerifyWebhookRequest` reads the request's body, verifies the signature and the timestamp, then returns the
event with its search. With `net/http`, where `jobs` is the queue your worker reads and `startedHere` says whether
this app started a search:

<!-- snippet: webhooks_nethttp -->
```go
// webhookHandler verifies a delivery and queues its search ID on jobs. startedHere reports whether this app started
// a search.
func webhookHandler(
	client *alsoasked.Client, signingKey string, startedHere func(searchID string) bool, jobs chan<- string,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// net/http sets no body limit; VerifyWebhookRequest reads at most 1 GiB (WithMaxBodyBytes changes it).
		event, err := alsoasked.VerifyWebhookRequest(r, signingKey)
		if err != nil {
			w.WriteHeader(webhookErrorStatus(err))
			return
		}
		// One signing key signs live and sandbox: ignore the other environment's events. A version 1 body has no
		// environment, so accept it only for a search this app started.
		var ours bool
		if event.Environment == nil {
			ours = startedHere(event.Search.ID)
		} else {
			ours = *event.Environment == client.Environment()
		}
		if !ours {
			w.WriteHeader(http.StatusOK)
			return
		}
		// Queue the search ID, never the request, and answer at once. The job fetches the search and checks IsComplete.
		select {
		case jobs <- event.Search.ID:
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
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
	// Anything else is the body's read error, such as a client that hung up: answer 500, and the delivery is retried.
	log.Printf("webhook error: %v", err)
	return http.StatusInternalServerError
}
```

- The signing key is `ALSOASKED_WEBHOOK_SIGNING_KEY`, read with `os.Getenv`.
- Let `VerifyWebhookRequest` read the body: no middleware may read or decode it first. Verify inside the request
  handler, answer with a 2xx within 30 seconds, and do the work in a queued job. Queue the search ID, never the
  request.
- Answer a `*alsoasked.WebhookVerificationError` with 401, a `*alsoasked.WebhookMalformedBodyError` with a 2xx and a
  log line, and a `*alsoasked.WebhookBodyTooLargeError` with 413, as the handler does.
- Events can arrive when a search is created, when it starts and when it finishes, and one can be delivered more than
  once. Make the job safe to repeat: fetch the search with `GetSearch` and check `IsComplete()`.
- One signing key signs live and sandbox events, so the handler ignores the events of the other environment. A
  version 1 body has no environment: the handler accepts it only for a search this app started.
- An event carries the whole search, so a large search is a large request: about 250 MB for 1,000 terms at depth 3.
  `net/http` sets no body limit, so the SDK's own applies: `VerifyWebhookRequest` buffers the whole body before it
  verifies the signature, reads at most 1 GiB, and past that returns a `*alsoasked.WebhookBodyTooLargeError`, which the
  handler answers with a 413. Change the limit with `alsoasked.WithMaxBodyBytes`, or set `NotifyWebhooks: new(false)`
  for large searches and collect them with `GetSearch`.

The same handler on [chi](examples/webhooks/chi/main.go) and [gin](examples/webhooks/gin/main.go) sets no body limit
either. If you have already read the body, `alsoasked.VerifyWebhook(rawBody, headers, signingKey)` does the same
checks.

## Errors

An error response from the API is an `*alsoasked.APIError`: match its type with `errors.Is` and an `Err...` sentinel.
Every other error has a type of its own: match it with `errors.AsType`, or with the classic `errors.As`. There is no
base error type, so handle the cases you treat differently, then everything else:

<!-- snippet: catch_errors -->
```go
search, err := client.PerformSearch(context.Background(), []string{"how to make cold brew"}, nil)
if err == nil {
	fmt.Printf("Search %s is complete\n", search.ID)
	return
}
// The search may have been created and charged: resend it with this key, never a new one.
if unknown, ok := errors.AsType[*alsoasked.SearchOutcomeUnknownError](err); ok {
	fmt.Println("The search may exist; send it again with the idempotency key", unknown.IdempotencyKey)
	return
}
// The classic errors.As; errors.AsType (Go 1.26) does the same without the variable.
var apiErr *alsoasked.APIError
switch {
case !errors.As(err, &apiErr):
	fmt.Println(err) // The API sent no error response: a connection failure, a timeout, a bad argument.
case errors.Is(err, alsoasked.ErrInsufficientCredits):
	fmt.Println("Out of credits")
case errors.Is(err, alsoasked.ErrRateLimit) && apiErr.RetryAfter != nil:
	fmt.Println("Rate limited; retry after", *apiErr.RetryAfter)
case errors.Is(err, alsoasked.ErrValidation):
	for _, fieldError := range apiErr.FieldErrors {
		if fieldError.Field != nil {
			fmt.Print(*fieldError.Field, ": ")
		}
		fmt.Println(fieldError.Message)
	}
default:
	fmt.Printf("%v (request ID %q)\n", err, apiErr.RequestID)
}
```

A `*alsoasked.SearchOutcomeUnknownError` matches no sentinel and isn't an `*APIError`: the last response's error is
its `Cause` field, so a retry loop built on the sentinels never resends the search without its key.

An error from `PerformSearch` that has a `SearchID` is the failed poll's own error, so a typed 500 still matches
`ErrServer`, but the search was created and charged: its `Retryable` is false and its message says to call
`WaitForSearch` with that `SearchID`. A retry loop must check `Retryable` or `SearchID`, never only
`errors.Is(err, alsoasked.ErrServer)`. A typed `not_found` is the exception: the search is gone from the search
history, so its message has no such advice and the search must be performed again with a new idempotency key.

| Error | When |
|---|---|
| `*APIError` | The API answered with an error; `StatusCode` has the HTTP status. Its sentinels include `ErrAuthentication`, `ErrInsufficientPlan`, `ErrInsufficientCredits`, `ErrValidation`, `ErrNotFound`, `ErrRateLimit` and `ErrServer`. |
| `*APIConnectionError`, `*APITimeoutError` | No response arrived, or a 2xx body was cut off or failed to decompress mid-transfer. |
| `*SearchOutcomeUnknownError` | A search was sent but no answer came back, so it may exist. See the next section. |
| `*SearchWaitTimeoutError` | The search is still running. Carry on with `WaitForSearch` and the error's `SearchID`. |
| `*SearchDeletedError` | The wait saw the search deleted. Perform a new search with a new key. |
| `*UnexpectedResponseError` | The API redirected, or a 2xx body didn't decode. |
| `*ConfigurationError`, `*InvalidArgumentError` | The key, an option or an argument is wrong; nothing was sent. |

The SDK already retries connection failures, 5xx responses other than 525 and 526, a 2xx body cut off mid-transfer,
and short rate-limit waits, twice by default. A 409 `idempotency_key_in_progress` retry and a poll's 429 retry have
their own rules and don't count against `WithMaxRetries`. The rate limit is 200 requests per rolling 5 minutes, per
API key and per IP address. Every error type has `Retryable` and, for support, `RequestID`.

## Retrying without paying twice

A search costs credits, so never send one twice by accident. Create an idempotency key, keep it with the work (the
queue job, the database row), and pass it every time that work runs:

<!-- snippet: idempotency_key -->
```go
terms := []string{"When to plant out broad beans?"}

// Once, when you create the job. Store it with the job.
key := client.NewIdempotencyKey()

// Each time the job runs. A repeat returns the search the key created and doesn't charge again.
search, err := client.PerformSearch(context.Background(), terms, &alsoasked.SearchOptions{IdempotencyKey: key})
if err != nil {
	log.Fatal(err)
}
status := "unknown"
if search.Status != nil {
	status = string(*search.Status)
}
fmt.Printf("Search %s: %s\n", search.ID, status)
```

A key works for 24 hours, and the terms (in the same order) and the options must be the same each time. If you didn't
pass a key and get a `*alsoasked.SearchOutcomeUnknownError`, the search may exist and be charged. The error has the key
the SDK generated, the inputs it sent and a time, `RetryBefore`, until which the key still works: send the same search
again with its `IdempotencyKey` rather than starting a new one. This example builds its own client with
`WithMaxRetries(0)` to reach that branch at once; leave retries at their default in production.

<!-- snippet: safe_resend -->
```go
// Production: leave WithMaxRetries at its default of 2; 0 shows the unknown outcome at once.
client, err := alsoasked.NewClientFromEnv(alsoasked.WithMaxRetries(0))
if err != nil {
	log.Fatal(err)
}
ctx := context.Background()

search, err := client.PerformSearch(ctx, []string{"When to plant out broad beans?"}, nil)
if unknown, ok := errors.AsType[*alsoasked.SearchOutcomeUnknownError](err); ok {
	fmt.Println("Outcome unknown; resending with the same key")
	// The same terms in the same order, the same options and the key, before unknown.RetryBefore.
	options := unknown.SearchInputs.Options
	options.IdempotencyKey = unknown.IdempotencyKey
	search, err = client.PerformSearch(ctx, unknown.SearchInputs.Terms, &options)
}
if err != nil {
	log.Fatal(err)
}
status := "unknown"
if search.Status != nil {
	status = string(*search.Status)
}
fmt.Printf("Search %s: %s\n", search.ID, status)
```

[retry_loop](examples/core/retry_loop/main.go) does the same in your own retry loop, and
[queue_job](examples/jobs/goroutines/main.go) keeps the key with a queued job.

## Configuration

`NewClientFromEnv` takes these options, and so does `alsoasked.NewClient(apiKey, ...)`. Durations are `time.Duration`
values.

<!-- snippet: configuration -->
```go
client, err := alsoasked.NewClientFromEnv(
	alsoasked.WithEnvironment(alsoasked.EnvironmentSandbox),
	// Production: leave WithMaxRetries at its default of 2; 0 turns the client's retries off, for example in a test.
	alsoasked.WithMaxRetries(0),
)
if err != nil {
	log.Fatal(err)
}
account, err := client.GetAccount(context.Background())
if err != nil {
	log.Fatal(err)
}
fmt.Println("Credits:", account.Credits)
```

| Option | Default | What it does |
|---|---|---|
| `WithEnvironment` | from the key | Insist on `alsoasked.EnvironmentSandbox` or `alsoasked.EnvironmentLive`; a key for the other one is a `*ConfigurationError`. Use it in tests. |
| `WithRequestTimeout` | 30 seconds, or 130 for a synchronous one-term `PerformSearch` | How long to wait for each response's headers; body reads have a separate 30-second inactivity limit. |
| `WithMaxRetries` | 2 | Automatic retries of no-response, 5xx (except 525 and 526) and non-poll 429 results; 0 turns those off, but 409 and poll-429 rules still apply. |
| `WithMaxRetryWait` | 60 seconds | The longest usable `Retry-After` the SDK sleeps through before it returns the rate-limit error instead; a 429 without a usable `Retry-After` still retries with backoff, and polls are bounded by the wait timeout instead. |
| `WithHTTPClient` | a client on a copy of `http.DefaultTransport` | Your own `*http.Client`, for its transport (TLS, proxy, connection pool). The SDK never follows a redirect, whatever the client's `CheckRedirect` says, and sets the time limits itself. |
| `WithBaseURL` | from the key | Another server, such as a mock. `NewClientFromEnv` also reads `ALSOASKED_BASE_URL`. |
| `WithUserAgentSuffix` | none | Text added to the `User-Agent` header. |

Every API call takes a `context.Context` first: its deadline, or cancelling it, bounds the whole call, retries included.
`PerformSearch` and `WaitForSearch` also take `alsoasked.WithWaitTimeout`, 20 minutes by default. A serverless handler
sets a deadline on each call; see [serverless](examples/serverless/lambda/main.go). With `WithHTTPClient`, the
transport is yours: see [custom_http_client](examples/core/custom_http_client/main.go).

By default the SDK uses `net/http`'s `http.DefaultTransport`: `ProxyFromEnvironment` reads `HTTP_PROXY`, `HTTPS_PROXY`
and `NO_PROXY` (loopback hosts are never proxied), and certificates come from the system certificate pool. The
conformance `wire/proxy-connect` case records that Go used `HTTPS_PROXY`; `WithHTTPClient` is how you change either.

## Testing

Use a sandbox key and `alsoasked.WithEnvironment(alsoasked.EnvironmentSandbox)`, so a test can never spend live
credits. To test without the network, pass an `*http.Client` with a mock `http.RoundTripper` to `WithHTTPClient`:
[testing](examples/core/testing/main.go) answers a call that way. To test your webhook handler,
`SignWebhookForTesting` in `github.com/AlsoAsked/also-asked-go/alsoaskedtest` signs a sample body the way AlsoAsked
does, and the handler tests in [examples/webhooks](examples/webhooks/nethttp/main_test.go) deliver a valid, a
tampered, a stale and an other-environment event with it:

<!-- snippet: sign_webhook -->
```go
body := alsoaskedtest.SampleWebhookBody()
headers := alsoaskedtest.SignWebhookForTesting(body, "a-test-signing-key", time.Now())

event, err := alsoasked.VerifyWebhook(body, headers, "a-test-signing-key")
if err != nil {
	log.Fatal(err)
}
fmt.Printf("Event %s for search %s\n", *event.EventID, event.Search.ID)
```

## More

- [API documentation](https://developers.alsoasked.com): the endpoints, webhooks, rate limits and credits in full
- [Examples](examples/README.md): each program above, the rest of the operations and helpers, and webhook handlers on
  `net/http`, chi and gin
- [CHANGELOG.md](CHANGELOG.md)
- Bugs and feature requests: [open an issue](https://github.com/AlsoAsked/also-asked-go/issues). Help with your
  account: [alsoasked.com/contact](https://alsoasked.com/contact)
- [SECURITY.md](SECURITY.md): reporting a security problem, the supported versions and verifying a release

This module follows semantic versioning and targets API v1.1. Only the latest major version gets fixes. The Go
versions it supports are in SECURITY.md. MIT licence.
