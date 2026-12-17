package alsoasked

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// config is the validated, immutable configuration of a client.
type config struct {
	// apiKey returns the key. It is a function so that no fmt verb, a verb that
	// the type doesn't take included, prints it.
	apiKey         func() string
	environment    Environment
	baseURL        string
	requestTimeout time.Duration // 0 means unset: the 130-second default applies to every operation.
	maxRetries     int
	maxRetryWait   time.Duration
	userAgent      string
	httpClient     *http.Client // nil means the SDK's own client.
	logger         *slog.Logger
	seams          seams
}

// settings are what the client options record, before newConfig validates
// them. The options run in order, so a later one of a kind wins.
type settings struct {
	environment       Environment
	environmentSet    bool
	baseURL           string
	baseURLSet        bool
	requestTimeout    time.Duration
	requestTimeoutSet bool
	maxRetries        int
	maxRetriesSet     bool
	maxRetryWait      time.Duration
	maxRetryWaitSet   bool
	userAgentSuffix   string
	httpClient        *http.Client
	logger            *slog.Logger
	seams             *seams
}

const unrecognisedPrefix = "The API key's prefix isn't recognised; pass WithBaseURL to use it."

// newConfig applies opts and validates the result.
func newConfig(apiKey string, opts []ClientOption) (*config, error) {
	var s settings
	for _, opt := range opts {
		if opt.apply != nil {
			opt.apply(&s)
		}
	}
	return newConfigFromSettings(apiKey, &s)
}

// newConfigFromSettings validates settings whose options have been applied.
func newConfigFromSettings(apiKey string, s *settings) (*config, error) {
	if err := validateAPIKey(apiKey); err != nil {
		return nil, err
	}
	if err := s.validateLimits(); err != nil {
		return nil, err
	}
	if err := validateUserAgentSuffix(s.userAgentSuffix); err != nil {
		return nil, err
	}
	environment, err := s.resolveEnvironment(apiKey)
	if err != nil {
		return nil, err
	}
	baseURL, err := s.resolveBaseURL(environment)
	if err != nil {
		return nil, err
	}
	cfg := &config{
		apiKey:         func() string { return apiKey },
		environment:    environment,
		baseURL:        baseURL,
		requestTimeout: s.requestTimeout,
		maxRetries:     maxRetriesDefault,
		maxRetryWait:   maxRetryWaitDefault,
		userAgent:      userAgent(s.userAgentSuffix),
		httpClient:     s.httpClient,
		logger:         s.logger,
		seams:          realSeams(),
	}
	if s.maxRetriesSet {
		cfg.maxRetries = s.maxRetries
	}
	if s.maxRetryWaitSet {
		cfg.maxRetryWait = s.maxRetryWait
	}
	if s.seams != nil {
		cfg.seams = *s.seams
	}
	return cfg, nil
}

// log passes a diagnostic message to the logger at debug level, redacting the
// API key, and catches and drops any panic the logger's handler raises.
func (c *config) log(message string) {
	if c.logger == nil {
		return
	}
	message = redactSecret(message, c.apiKey())
	defer func() {
		_ = recover()
	}()
	c.logger.Debug(message)
}

func (s *settings) validateLimits() error {
	if s.requestTimeoutSet && s.requestTimeout <= 0 {
		return configurationError("WithRequestTimeout must be a duration above zero.")
	}
	if s.maxRetryWaitSet && s.maxRetryWait < 0 {
		return configurationError("WithMaxRetryWait must be zero or more.")
	}
	if s.maxRetriesSet && s.maxRetries < 0 {
		return configurationError("WithMaxRetries must be zero or more.")
	}
	return nil
}

func (s *settings) resolveEnvironment(apiKey string) (Environment, error) {
	inferred := inferEnvironment(apiKey)
	if !s.environmentSet {
		return inferred, nil
	}
	if s.environment != EnvironmentLive && s.environment != EnvironmentSandbox {
		return "", configurationError(`WithEnvironment must be "live" or "sandbox".`)
	}
	if inferred != "" && inferred != s.environment {
		return "", configurationError("The API key is for " + string(inferred) + ", not " + string(s.environment) + ".")
	}
	if inferred == "" && !s.baseURLSet {
		return "", configurationError(unrecognisedPrefix)
	}
	return s.environment, nil
}

func (s *settings) resolveBaseURL(environment Environment) (string, error) {
	if s.baseURLSet {
		return validateBaseURL(s.baseURL)
	}
	switch environment {
	case EnvironmentLive:
		return liveBaseURL, nil
	case EnvironmentSandbox:
		return sandboxBaseURL, nil
	}
	return "", configurationError(unrecognisedPrefix)
}

func inferEnvironment(apiKey string) Environment {
	switch {
	case strings.HasPrefix(apiKey, liveKeyPrefix):
		return EnvironmentLive
	case strings.HasPrefix(apiKey, sandboxKeyPrefix):
		return EnvironmentSandbox
	}
	return ""
}

// validateAPIKey refuses an empty key, one with whitespace or control
// characters, and one with a character outside printable ASCII.
func validateAPIKey(apiKey string) error {
	if apiKey == "" {
		return configurationError("The API key is empty.")
	}
	for _, r := range apiKey {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return configurationError("The API key contains whitespace or control characters.")
		}
	}
	for _, r := range apiKey {
		if r < '!' || r > '~' {
			return configurationError("The API key contains characters outside printable ASCII.")
		}
	}
	return nil
}

func validateUserAgentSuffix(suffix string) error {
	for _, r := range suffix {
		if r < ' ' || r > '~' {
			return configurationError("WithUserAgentSuffix must be printable ASCII, without control characters.")
		}
	}
	return nil
}

// isLoopbackHost reports whether host is a loopback host for plain http:
// localhost, or an IP address the standard parser reports as loopback.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// validateBaseURL parses baseURL with the standard URL parser and returns it
// without one trailing slash from its path.
func validateBaseURL(baseURL string) (string, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return "", configurationError("The base URL isn't a valid URL.")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", configurationError("The base URL must be an https URL, except to a loopback host.")
	}
	if parsed.User != nil {
		return "", configurationError("The base URL must not hold a user name or password; the API key goes in the apiKey argument.")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", configurationError("The base URL must not have a query or a fragment.")
	}
	if parsed.Hostname() == "" {
		return "", configurationError("The base URL has no host.")
	}
	if scheme == "http" && !isLoopbackHost(parsed.Hostname()) {
		return "", configurationError("Plain http base URLs are allowed only to a loopback host.")
	}
	parsed.Path = strings.TrimSuffix(parsed.Path, "/")
	parsed.RawPath = ""
	if parsed.Path == "" {
		return "", configurationError("The base URL " + parsed.String() + " has no path. Include the API version, for example " + liveBaseURL + ".")
	}
	segments := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
	if segments[len(segments)-1] == "v1" {
		return "", configurationError("The base URL " + parsed.String() + " points at API v1, which this SDK doesn't support. Use /v1.1 instead, for example " + liveBaseURL + ".")
	}
	return parsed.String(), nil
}
