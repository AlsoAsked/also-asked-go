// Command smoke is the sandbox smoke test: calls against the real sandbox with
// the key in ALSOASKED_API_KEY. It skips, with a sandbox-smoke-skipped
// annotation, when the account's credits or rate limit are low, and fails
// instead under -release. It prints no response bodies, refuses a key that
// isn't a sandbox key and deletes the searches it created. Run it from the
// module root.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

const (
	minCredits       = 40
	minRateRemaining = 40
	expectedAttempts = 3
	iteratorItems    = 5
	smokeTimeout     = 10 * time.Minute
	cleanupTimeout   = time.Minute
	freeTermCount    = 251
)

// failure is a failed assertion of the smoke test.
type failure struct{ message string }

// Error returns the failed assertion.
func (f *failure) Error() string { return "smoke assertion failed: " + f.message }

// check returns a failure with the formatted message when condition is false.
func check(condition bool, format string, args ...any) error {
	if condition {
		return nil
	}
	return &failure{message: fmt.Sprintf(format, args...)}
}

// traffic counts the requests of the injected clients, with the idempotency
// key of each and the HTTP versions seen.
type traffic struct {
	mu       sync.Mutex
	keys     []string
	versions map[string]bool
}

// reset forgets the requests counted so far.
func (t *traffic) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.keys = nil
}

// snapshot returns the idempotency key of each request since the last reset,
// empty for a request without one.
func (t *traffic) snapshot() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.keys)
}

// seenVersions returns the HTTP versions the responses came over, sorted.
func (t *traffic) seenVersions() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	versions := make([]string, 0, len(t.versions))
	for version := range t.versions {
		versions = append(versions, version)
	}
	slices.Sort(versions)
	return versions
}

// wrap returns a transport that records every request and response of next.
func (t *traffic) wrap(next http.RoundTripper) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.mu.Lock()
		t.keys = append(t.keys, r.Header.Get("Idempotency-Key"))
		t.mu.Unlock()
		response, err := next.RoundTrip(r)
		if err == nil {
			t.mu.Lock()
			t.versions[response.Proto] = true
			t.mu.Unlock()
		}
		return response, err
	})
}

// roundTripFunc adapts a function to [http.RoundTripper].
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip calls the function.
func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func main() {
	release := len(os.Args) > 1 && os.Args[1] == "-release"
	//nolint:forbidigo // The smoke test is a command: it reads the one key it is given.
	key := os.Getenv("ALSOASKED_API_KEY")
	if !strings.HasPrefix(key, "aa-sandbox-") {
		fmt.Fprintln(os.Stderr, "ALSOASKED_API_KEY must hold a sandbox key (aa-sandbox-...)")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), smokeTimeout)
	status := run(ctx, key, release)
	cancel()
	os.Exit(status)
}

// run executes the checks and returns the exit status.
func run(ctx context.Context, key string, release bool) int {
	client, err := alsoasked.NewClient(key, alsoasked.WithEnvironment(alsoasked.EnvironmentSandbox))
	if err != nil {
		fmt.Fprintln(os.Stderr, "smoke:", err)
		return 1
	}
	s := &smoke{key: key, client: client, traffic: &traffic{versions: map[string]bool{}}}
	status, err := s.execute(ctx, release)
	s.cleanup(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "smoke:", err)
		return 1
	}
	return status
}

// smoke holds the state of one run.
type smoke struct {
	key     string
	client  *alsoasked.Client
	traffic *traffic
	created []string
}

// cleanup deletes the searches the run created. The first failure is the one to
// report, so a failed delete is ignored.
func (s *smoke) cleanup(ctx context.Context) {
	// The run's own deadline may be what ended it; the deletes get a fresh one.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	for _, id := range s.created {
		_, _ = s.client.DeleteSearch(ctx, id)
	}
}

// start creates a search with StartSearch and remembers it for cleanup.
func (s *smoke) start(
	ctx context.Context, client *alsoasked.Client, terms []string, options *alsoasked.SearchOptions,
) (*alsoasked.Search, error) {
	search, err := client.StartSearch(ctx, terms, options)
	if err != nil {
		return nil, fmt.Errorf("start a search: %w", err)
	}
	s.created = append(s.created, search.ID)
	return search, nil
}

// countingClient returns a sandbox client whose requests are counted.
func (s *smoke) countingClient(opts ...alsoasked.ClientOption) (*alsoasked.Client, error) {
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true}
	all := []alsoasked.ClientOption{
		alsoasked.WithEnvironment(alsoasked.EnvironmentSandbox),
		alsoasked.WithHTTPClient(&http.Client{Transport: s.traffic.wrap(transport)}),
	}
	client, err := alsoasked.NewClient(s.key, append(all, opts...)...)
	if err != nil {
		return nil, fmt.Errorf("build a counting client: %w", err)
	}
	return client, nil
}

// lowBudget reports whether the account has too few credits or rate-limit
// requests for the run.
func lowBudget(account *alsoasked.Account) bool {
	if account.Credits < minCredits {
		return true
	}
	limit := account.Meta.RateLimit
	return limit != nil && limit.Remaining < minRateRemaining
}

// execute runs the checks. The returned status is 0 for a pass or a skip.
func (s *smoke) execute(ctx context.Context, release bool) (int, error) {
	account, err := s.client.GetAccount(ctx)
	if err != nil {
		return 1, fmt.Errorf("get the account: %w", err)
	}
	if lowBudget(account) {
		message := fmt.Sprintf("Too few credits (%d) or rate-limit requests left; ", account.Credits)
		if release {
			fmt.Fprintln(os.Stderr, message+"failing, because a release needs the smoke test")
			return 1, nil
		}
		// The annotation is how the release task tells a skipped smoke test from a passed one.
		fmt.Fprintf(os.Stdout, "::warning title=sandbox-smoke-skipped::%sskipping\n", message)
		return 0, nil
	}
	requestID := account.Meta.RequestID
	if requestID == "" {
		requestID = "none"
	}
	fmt.Fprintf(os.Stdout, "account ok: %d credits, request ID %s\n", account.Credits, requestID)

	// [timeout] finishes 120 s after its POST, past the server's 90 s window, so it starts first and is waited for
	// last, and the other checks run inside its 120 s.
	slow, err := s.start(ctx, s.client, []string{"[timeout]"}, nil)
	if err != nil {
		return 1, err
	}
	for _, step := range []func(context.Context) error{
		s.replay, s.serverError, s.unexpectedError, s.rateLimit, s.freeInsufficientCredits, s.terms, s.iterate,
	} {
		if stepErr := step(ctx); stepErr != nil {
			return 1, stepErr
		}
	}
	waited, err := s.client.WaitForSearch(ctx, slow.ID, alsoasked.WithWaitTimeout(150*time.Second))
	if err != nil {
		return 1, fmt.Errorf("wait for the [timeout] search: %w", err)
	}
	if err := check(waited.IsComplete(), "a [timeout] search completes through the wait helper"); err != nil {
		return 1, err
	}
	fmt.Fprintln(os.Stdout, "timeout ok")
	fmt.Fprintf(os.Stdout, "http version: %s\n", strings.Join(s.traffic.seenVersions(), ", "))
	fmt.Fprintln(os.Stdout, "smoke ok")
	return 0, nil
}

// replay checks a keyed start, the wait and the replays of the same key.
func (s *smoke) replay(ctx context.Context) error {
	key := s.client.NewIdempotencyKey()
	terms := []string{"when to plant broad beans"}
	options := &alsoasked.SearchOptions{IdempotencyKey: key}
	started, err := s.start(ctx, s.client, terms, options)
	if err != nil {
		return err
	}
	search, err := s.client.WaitForSearch(ctx, started.ID, alsoasked.WithWaitTimeout(120*time.Second))
	if err != nil {
		return fmt.Errorf("wait for the keyed search: %w", err)
	}
	if err := check(search.IsComplete(), "the waited search is complete"); err != nil {
		return err
	}
	if err := check(started.Meta.IdempotencyKey == key, "the key is in the meta"); err != nil {
		return err
	}
	replays := []struct {
		name string
		call func() (*alsoasked.Search, error)
	}{
		{"StartSearch", func() (*alsoasked.Search, error) { return s.client.StartSearch(ctx, terms, options) }},
		{"PerformSearch", func() (*alsoasked.Search, error) { return s.client.PerformSearch(ctx, terms, options) }},
	}
	for _, replay := range replays {
		replayed, err := replay.call()
		if err != nil {
			return fmt.Errorf("replay with %s: %w", replay.name, err)
		}
		if err := check(replayed.ID == started.ID, "%s with the same key returns the same search", replay.name); err != nil {
			return err
		}
		if err := check(replayed.Meta.Replayed, "the %s replay is flagged", replay.name); err != nil {
			return err
		}
	}
	fmt.Fprintln(os.Stdout, "replay ok")
	return nil
}

// sameKeys checks that a term took three requests with one key.
func (s *smoke) sameKeys(key, term string) error {
	keys := s.traffic.snapshot()
	if err := check(len(keys) == expectedAttempts, "a %s term takes three requests, took %d", term, len(keys)); err != nil {
		return err
	}
	return check(len(slices.Compact(keys)) == 1 && keys[0] == key, "the three %s requests carry one key", term)
}

// serverError checks the [server_error] term: three POSTs with the key, then a
// server error.
func (s *smoke) serverError(ctx context.Context) error {
	counting, err := s.countingClient()
	if err != nil {
		return err
	}
	s.traffic.reset()
	key := counting.NewIdempotencyKey()
	_, err = counting.StartSearch(ctx, []string{"[server_error]"}, &alsoasked.SearchOptions{IdempotencyKey: key})
	apiErr, ok := errors.AsType[*alsoasked.APIError](err)
	if !errors.Is(err, alsoasked.ErrServer) || !ok {
		return &failure{message: fmt.Sprintf("a [server_error] term must match ErrServer, got %v", err)}
	}
	if err := check(apiErr.Retryable, "a server error is retryable"); err != nil {
		return err
	}
	if err := s.sameKeys(key, "[server_error]"); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "server_error ok")
	return nil
}

// unexpectedError checks the [unexpected_error] term: three POSTs with the key,
// then an outcome-unknown error that carries it.
func (s *smoke) unexpectedError(ctx context.Context) error {
	counting, err := s.countingClient()
	if err != nil {
		return err
	}
	s.traffic.reset()
	key := counting.NewIdempotencyKey()
	_, err = counting.StartSearch(ctx, []string{"[unexpected_error]"}, &alsoasked.SearchOptions{IdempotencyKey: key})
	unknown, ok := errors.AsType[*alsoasked.SearchOutcomeUnknownError](err)
	if !ok {
		return &failure{message: fmt.Sprintf("an [unexpected_error] term must be a SearchOutcomeUnknownError, got %v", err)}
	}
	if err := check(unknown.IdempotencyKey == key, "the outcome-unknown error carries the key"); err != nil {
		return err
	}
	if err := s.sameKeys(key, "[unexpected_error]"); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "unexpected_error ok")
	return nil
}

// rateLimit checks the [rate_limit] term: three POSTs, and exactly one with
// retries or the 429 wait turned off.
func (s *smoke) rateLimit(ctx context.Context) error {
	counting, err := s.countingClient()
	if err != nil {
		return err
	}
	s.traffic.reset()
	if err := s.expectRateLimit(ctx, counting, expectedAttempts, "the defaults"); err != nil {
		return err
	}
	for _, off := range []struct {
		name   string
		option alsoasked.ClientOption
	}{
		{"MaxRetries 0", alsoasked.WithMaxRetries(0)},
		{"MaxRetryWait 0", alsoasked.WithMaxRetryWait(0)},
	} {
		once, err := s.countingClient(off.option)
		if err != nil {
			return err
		}
		s.traffic.reset()
		if err := s.expectRateLimit(ctx, once, 1, off.name); err != nil {
			return err
		}
	}
	fmt.Fprintln(os.Stdout, "rate_limit ok")
	return nil
}

// expectRateLimit starts a [rate_limit] search and checks that it ends in a
// rate-limit error after the given number of requests.
func (s *smoke) expectRateLimit(ctx context.Context, client *alsoasked.Client, requests int, setting string) error {
	_, err := client.StartSearch(ctx, []string{"[rate_limit]"}, nil)
	if !errors.Is(err, alsoasked.ErrRateLimit) {
		return &failure{message: fmt.Sprintf("a [rate_limit] term must match ErrRateLimit, got %v", err)}
	}
	count := len(s.traffic.snapshot())
	return check(count == requests, "a [rate_limit] term with %s takes %d requests, took %d", setting, requests, count)
}

// freeInsufficientCredits checks the free 402: 251 terms at depth 3 cost more
// than the sandbox account holds and are refused after one request.
func (s *smoke) freeInsufficientCredits(ctx context.Context) error {
	counting, err := s.countingClient()
	if err != nil {
		return err
	}
	s.traffic.reset()
	terms := make([]string, 0, freeTermCount)
	for index := 1; index <= freeTermCount; index++ {
		terms = append(terms, "smoke term "+strconv.Itoa(index))
	}
	_, err = counting.StartSearch(ctx, terms, &alsoasked.SearchOptions{Depth: new(3)})
	if !errors.Is(err, alsoasked.ErrInsufficientCredits) {
		return &failure{message: fmt.Sprintf("a 251-term search at depth 3 must match ErrInsufficientCredits, got %v", err)}
	}
	count := len(s.traffic.snapshot())
	if err := check(count == 1, "the free 402 takes one request, took %d", count); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "402 ok")
	return nil
}

// terms starts the other sandbox terms.
func (s *smoke) terms(ctx context.Context) error {
	for _, term := range []string{"[error]", "[no_results]", "[delay 1]"} {
		if _, err := s.start(ctx, s.client, []string{term}, nil); err != nil {
			return err
		}
	}
	fmt.Fprintln(os.Stdout, "terms ok")
	return nil
}

// iterate reads a few history items and stops, so a long history costs a page
// or two.
func (s *smoke) iterate(ctx context.Context) error {
	seen := 0
	for _, err := range s.client.IterateSearches(ctx, 0, 100) {
		if err != nil {
			return fmt.Errorf("iterate the history: %w", err)
		}
		seen++
		if seen >= iteratorItems {
			break
		}
	}
	fmt.Fprintln(os.Stdout, "iterate ok")
	return nil
}
