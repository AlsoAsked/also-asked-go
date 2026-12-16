package alsoasked

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestNewClientRefusesBadKeysAndOptions checks that new client refuses bad
// keys and options.
func TestNewClientRefusesBadKeysAndOptions(t *testing.T) {
	t.Parallel()
	liveKey := "aa-live-" + strings.Repeat("0", 40)
	cases := map[string]struct {
		key  string
		opts []ClientOption
	}{
		"empty key":            {"", nil},
		"key with a space":     {"aa-live-ab cd", nil},
		"key with a newline":   {"aa-live-abcd\n", nil},
		"key with a tab":       {"aa-live-\tabcd", nil},
		"key with DEL":         {"aa-live-ab\x7fcd", nil},
		"key with non-ASCII":   {"aa-live-abcdé", nil},
		"unknown prefix":       {"zz-live-abcd", nil},
		"environment mismatch": {liveKey, []ClientOption{WithEnvironment(EnvironmentSandbox)}},
		"unknown environment":  {liveKey, []ClientOption{WithEnvironment("staging")}},
		"environment without a known key": {
			"zz-abcd", []ClientOption{WithEnvironment(EnvironmentLive)},
		},
		"zero request timeout":     {liveKey, []ClientOption{WithRequestTimeout(0)}},
		"negative request timeout": {liveKey, []ClientOption{WithRequestTimeout(-time.Second)}},
		"negative retries":         {liveKey, []ClientOption{WithMaxRetries(-1)}},
		"negative retry wait":      {liveKey, []ClientOption{WithMaxRetryWait(-time.Second)}},
		"suffix with a newline":    {liveKey, []ClientOption{WithUserAgentSuffix("a\nb")}},
		"suffix with non-ASCII":    {liveKey, []ClientOption{WithUserAgentSuffix("é")}},
		"suffix with a tab":        {liveKey, []ClientOption{WithUserAgentSuffix("a\tb")}},
		"base URL with whitespace": {liveKey, []ClientOption{WithBaseURL(" https://example.com/v1.1")}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, err := NewClient(tc.key, tc.opts...)
			configuration, ok := errors.AsType[*ConfigurationError](err)
			if !ok || client != nil || configuration.Retryable {
				t.Fatalf("client = %v, err = %v", client, err)
			}
			if tc.key != "" && strings.Contains(err.Error(), tc.key) {
				t.Errorf("the message holds the key: %q", err)
			}
		})
	}
}

// TestNewClientAcceptsEdgeValues checks that new client accepts edge values.
func TestNewClientAcceptsEdgeValues(t *testing.T) {
	t.Parallel()
	for name, opts := range map[string][]ClientOption{
		"no retries":            {WithMaxRetries(0)},
		"no retry wait":         {WithMaxRetryWait(0)},
		"a tiny timeout":        {WithRequestTimeout(time.Nanosecond)},
		"a printable suffix":    {WithUserAgentSuffix("my-app/1.0 (+https://example.com)")},
		"the right environment": {WithEnvironment(EnvironmentSandbox)},
	} {
		if _, err := NewClient(sandboxKey, opts...); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestEnvironmentAndBaseURLComeFromTheKeyPrefix checks that environment and
// base U R L come from the key prefix.
func TestEnvironmentAndBaseURLComeFromTheKeyPrefix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		key         string
		opts        []ClientOption
		environment Environment
		baseURL     string
	}{
		{"aa-live-abcd", nil, EnvironmentLive, "https://alsoaskedapi.com/v1.1"},
		{sandboxKey, nil, EnvironmentSandbox, "https://sandbox.alsoaskedapi.com/v1.1"},
		{sandboxKey, []ClientOption{WithBaseURL("https://gateway.example/alsoasked/v1.1/")}, EnvironmentSandbox, "https://gateway.example/alsoasked/v1.1"},
		{"custom-key", []ClientOption{WithBaseURL("http://localhost:8080/v1.1")}, "", "http://localhost:8080/v1.1"},
		{"custom-key", []ClientOption{WithBaseURL("https://x.example/v1.1"), WithEnvironment(EnvironmentLive)}, EnvironmentLive, "https://x.example/v1.1"},
	}
	for _, tc := range cases {
		client, err := NewClient(tc.key, tc.opts...)
		if err != nil {
			t.Fatalf("%v: %v", tc.opts, err)
		}
		if client.Environment() != tc.environment || client.cfg.baseURL != tc.baseURL {
			t.Errorf("environment = %q, base URL = %q", client.Environment(), client.cfg.baseURL)
		}
	}
}

// TestBaseURLRules checks that base U R L rules.
func TestBaseURLRules(t *testing.T) {
	t.Parallel()
	valid := []string{
		"https://example.com/v1.1", "https://example.com/v1.1/", "http://localhost/v1.1", "http://LOCALHOST:3000/v1.1",
		"http://127.0.0.1:8080/v1.1", "http://127.255.0.9/v1.1", "http://[::1]:9/v1.1", "HTTPS://example.com/v1.1",
		"https://example.com/v1/alsoasked/v1.1", "https://example.com:443/gw/v1.1", "https://xn--bcher-kva.example/v1.1",
		"https://example.com/v10", "https://example.com/v1.1/v1.1",
		"https://example.com/v1.1/gateway..v2", "https://example.com/v1.1/v1.0",
	}
	for _, baseURL := range valid {
		if _, err := NewClient(sandboxKey, WithBaseURL(baseURL)); err != nil {
			t.Errorf("%q: %v", baseURL, err)
		}
	}
	refused := map[string]string{ //nolint:gosec // Test data, not credentials.
		"":                                     "empty",
		"https://example.com":                  "has no path",
		"https://example.com/":                 "has no path",
		"https://example.com//":                "empty path segment",
		"https://example.com/v1.1//":           "empty path segment",
		"https://example.com//v1.1":            "empty path segment",
		"https://example.com/v1":               "points at API v1",
		"https://example.com/v1/":              "points at API v1",
		"https://example.com/alsoasked/v1":     "points at API v1",
		"https://user:pass@example.com/v1.1":   "user name or password",
		"https://user@example.com/v1.1":        "user name or password",
		"https://example.com/v1.1?x=1":         "query or a fragment",
		"https://example.com/v1.1?":            "query or a fragment",
		"https://example.com/v1.1#frag":        "query or a fragment",
		"https://example.com/v1.1#":            "query or a fragment",
		"https://example.com?x=1":              "query or a fragment",
		"http://example.com/v1.1":              "loopback",
		"http://0.0.0.0/v1.1":                  "loopback",
		"http://127.1/v1.1":                    "loopback",
		"http://[::ffff:127.0.0.1]/v1.1":       "loopback",
		"http://127.0.0.1.example.com/v1.1":    "loopback",
		"http://127.00.0.1/v1.1":               "loopback",
		"ftp://example.com/v1.1":               "https URL",
		"example.com/v1.1":                     "valid URL",
		"https:///v1.1":                        "no host",
		"https://:8080/v1.1":                   "no host",
		"https://bücher.example/v1.1":          "ASCII",
		"https://example.com:0/v1.1":           "port",
		"https://example.com:65536/v1.1":       "port",
		"https://example.com:99999999999/v1.1": "port",
		"https://example.com:/v1.1":            "port",
		"http://127.0.0.1:/v1.1":               "port",
		"http://[::1]:/v1.1":                   "port",
		"https://example.com/v1.1\n":           "whitespace",
		"\thttps://example.com/v1.1":           "whitespace",
		"https://exa mple.com/v1.1":            "whitespace",
		"https://example.com/v1.1\t":           "whitespace",
		"https://example.com/v\t1.1":           "whitespace",
		"https://example.com/v1.1\x00":         "control",
		"https://example.com/v1.1\u00a0":       "whitespace",
		"https://example.com/./v1.1":           "dot segments",
		"https://example.com/v1.1/.":           "dot segments",
		"https://example.com/v1.1/..":          "dot segments",
		"https://example.com/../v1.1":          "dot segments",
		"https://example.com/v1.1/%2e/gateway": "dot segments",
		"https://example.com/v1.1/%2E%2E":      "dot segments",
		"https://example.com/v1.1/.%2e":        "dot segments",
		"https://example.com/v1.1/%2e%2e/":     "dot segments",
		"https://example.com\\v1.1":            "backslash",
		"https://example.com/v1.1\\x":          "backslash",
		"https://example.com/v1.1/..\\x":       "backslash",
	}
	for baseURL, fragment := range refused {
		_, err := NewClient(sandboxKey, WithBaseURL(baseURL))
		if _, ok := errors.AsType[*ConfigurationError](err); !ok {
			t.Errorf("%q: err = %v", baseURL, err)
			continue
		}
		if !strings.Contains(err.Error(), fragment) {
			t.Errorf("%q: message %q lacks %q", baseURL, err, fragment)
		}
		if strings.Contains(err.Error(), "user:pass") || strings.Contains(err.Error(), "user@") || strings.Contains(err.Error(), sandboxKey) {
			t.Errorf("%q: message %q leaks a secret", baseURL, err)
		}
	}
}

// TestOptionsLastOneWinsAndDefaultsApply checks that options last one wins
// and that the client's resolved defaults match the contract's literals, not
// just the production constants that produce them.
func TestOptionsLastOneWinsAndDefaultsApply(t *testing.T) {
	t.Parallel()
	client, err := NewClient(sandboxKey,
		WithMaxRetries(5), WithMaxRetries(1),
		WithRequestTimeout(7*time.Second),
		WithMaxRetryWait(9*time.Second), WithMaxRetryWait(4*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if client.cfg.maxRetries != 1 || client.cfg.requestTimeout != 7*time.Second || client.cfg.maxRetryWait != 4*time.Second {
		t.Errorf("cfg = %+v", client.cfg)
	}
	defaults, err := NewClient(sandboxKey)
	if err != nil {
		t.Fatal(err)
	}
	resolved := ResolvedDefaults(defaults)
	timeouts, ok := resolved["requestTimeout"].(map[string]any)
	if !ok {
		t.Fatalf("requestTimeout = %#v", resolved["requestTimeout"])
	}
	if timeouts["synchronousPerformSearchPost"] != 130.0 || timeouts["other"] != 30.0 {
		t.Errorf("requestTimeout = %#v", timeouts)
	}
	want := map[string]any{
		"maxRetries": 2, "maxRetryWait": 60.0, "waitTimeout": 1200.0,
		"bodyInactivityLimit": 30.0, "startSearchConflictBudget": 15.0,
		"conflictIntervalCap": 30.0, "backoffBase": 1.0, "backoffCap": 8.0,
	}
	for key, value := range want {
		if resolved[key] != value {
			t.Errorf("defaults[%s] = %#v, want %#v", key, resolved[key], value)
		}
	}
	if defaults.cfg.maxRetries != 2 || defaults.cfg.requestTimeout != 0 ||
		defaults.cfg.seams.bodyInactivityLimit != 30*time.Second {
		t.Errorf("default cfg = %+v", defaults.cfg)
	}
	// The resolved timeout is observable on the wire seams as well.
	var limits []time.Duration
	s := zeroJitter()
	s.onAttempt = func(_ *http.Request, d time.Duration) { limits = append(limits, d) }
	stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, accountBody)}}
	observed, err := NewClient(sandboxKey, WithHTTPClient(&http.Client{Transport: stack}), withSeams(s))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := observed.GetAccount(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(limits) != 1 || limits[0] != 30*time.Second {
		t.Errorf("default request timeout = %v, want 30s", limits)
	}
}

// TestNewClientFromEnvReadsTheVariables checks that new client from env
// reads the variables.
func TestNewClientFromEnvReadsTheVariables(t *testing.T) {
	t.Setenv(apiKeyVariable, sandboxKey)
	t.Setenv(baseURLVariable, "http://127.0.0.1:1234/v1.1\n")
	// The variable is never trimmed.
	if _, err := NewClientFromEnv(); !isConfigurationError(err) {
		t.Errorf("a base URL with a newline: %v", err)
	}
	// A WithBaseURL wins, so the invalid variable is never read.
	client, err := NewClientFromEnv(WithBaseURL("http://127.0.0.1:99/v1.1"))
	if err != nil || client.cfg.baseURL != "http://127.0.0.1:99/v1.1" {
		t.Errorf("client = %v, err = %v", client, err)
	}
	t.Setenv(baseURLVariable, "http://127.0.0.1:1234/v1.1")
	client, err = NewClientFromEnv()
	if err != nil || client.cfg.baseURL != "http://127.0.0.1:1234/v1.1" {
		t.Errorf("client = %v, err = %v", client, err)
	}
	t.Setenv(baseURLVariable, "")
	client, err = NewClientFromEnv()
	if err != nil || client.cfg.baseURL != sandboxBaseURL {
		t.Errorf("an empty variable is not read: %v, %v", client, err)
	}
	t.Setenv(apiKeyVariable, "")
	if _, err := NewClientFromEnv(); !isConfigurationError(err) || !strings.Contains(err.Error(), apiKeyVariable) {
		t.Errorf("no key: %v", err)
	}
	if err := os.Unsetenv(apiKeyVariable); err != nil {
		t.Fatal(err)
	}
	if _, err := NewClientFromEnv(); !isConfigurationError(err) {
		t.Errorf("unset key: %v", err)
	}
}

func isConfigurationError(err error) bool {
	_, ok := errors.AsType[*ConfigurationError](err)
	return ok
}

// TestAnInjectedClientIsCopiedAndNeverClosed checks that an injected client
// is copied and never closed.
func TestAnInjectedClientIsCopiedAndNeverClosed(t *testing.T) {
	t.Parallel()
	redirected := false
	injected := &http.Client{
		Timeout:       time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { redirected = true; return nil },
	}
	client, err := NewClient(sandboxKey, WithHTTPClient(injected))
	if err != nil {
		t.Fatal(err)
	}
	if client.http == injected || client.http.Timeout != 0 || client.ownsHTTP {
		t.Errorf("client.http = %+v", client.http)
	}
	if got := client.http.CheckRedirect(nil, nil); !errors.Is(got, http.ErrUseLastResponse) || redirected {
		t.Errorf("CheckRedirect = %v", got)
	}
	if injected.Timeout != time.Minute {
		t.Error("the injected client was changed")
	}
	own, err := NewClient(sandboxKey)
	if err != nil || !own.ownsHTTP || own.http.Transport == nil {
		t.Errorf("own = %+v, err = %v", own, err)
	}
	if err := own.Close(); err != nil {
		t.Error(err)
	}
}

// TestNewIdempotencyKeyIsARandomUUID checks that new idempotency keys are
// distinct random UUIDs of version 4.
func TestNewIdempotencyKeyIsARandomUUID(t *testing.T) {
	t.Parallel()
	client, err := NewClient(sandboxKey)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for range 200 {
		key := client.NewIdempotencyKey()
		if !uuidV4.MatchString(key) || seen[key] || validateIdempotencyKey(key) != nil {
			t.Fatalf("key = %q", key)
		}
		seen[key] = true
	}
}
