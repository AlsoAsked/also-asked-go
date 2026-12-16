package alsoasked

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// config is the validated, immutable configuration of a client.
type config struct {
	// apiKey returns the key. It is a function so that no fmt verb, a verb that
	// the type doesn't take included, prints it.
	apiKey         func() string
	environment    Environment
	baseURL        string
	requestTimeout time.Duration // 0 means unset: the per-request default applies.
	maxRetries     int
	maxRetryWait   time.Duration
	userAgent      string
	httpClient     *http.Client // nil means the SDK's own client.
	logger         func(string)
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
	logger            func(string)
	seams             *seams
}

const (
	unrecognisedPrefix = "The API key's prefix isn't recognised; pass WithBaseURL to use it."
	maxPort            = 65535
)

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

// log passes a diagnostic message to the logger, redacting the API key, when
// one is set.
func (c *config) log(message string) {
	if c.logger == nil {
		return
	}
	c.logger(redactSecret(message, c.apiKey()))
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

// rawURL holds the parts of a base URL as written, before any parser
// normalises them.
type rawURL struct {
	scheme      string
	host        string
	port        string
	hasPort     bool
	path        string
	hasUserinfo bool
}

// splitBaseURL splits candidate into its scheme, authority and path; ok is
// false when it has no scheme://.
func splitBaseURL(candidate string) (parts rawURL, ok bool) {
	scheme, rest, found := strings.Cut(candidate, "://")
	if !found || scheme == "" {
		return rawURL{}, false
	}
	end := strings.IndexAny(rest, "/?#")
	authority, path := rest, ""
	if end != -1 {
		authority, path = rest[:end], rest[end:]
	}
	at := strings.LastIndexByte(authority, '@')
	hostPort := authority[at+1:]
	host, port, hasPort := hostPort, "", false
	if i := strings.LastIndexByte(hostPort, ':'); i != -1 && !strings.HasSuffix(hostPort, "]") {
		host, port, hasPort = hostPort[:i], hostPort[i+1:], true
	}
	return rawURL{
		scheme: strings.ToLower(scheme), host: host, port: port, hasPort: hasPort, path: path, hasUserinfo: at != -1,
	}, true
}

// isLoopback reports whether host, as written, is a loopback host for plain
// http: localhost, a four-part dotted-decimal 127.x.y.z, or [::1].
func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") || host == "[::1]" {
		return true
	}
	octets := strings.Split(host, ".")
	if len(octets) != 4 || octets[0] != "127" {
		return false
	}
	for _, octet := range octets[1:] {
		if !isDecimalOctet(octet) {
			return false
		}
	}
	return true
}

// isDecimalOctet reports whether s is 0 to 255 written without leading zeros.
func isDecimalOctet(s string) bool {
	if s == "" || len(s) > 3 || (len(s) > 1 && s[0] == '0') {
		return false
	}
	n, err := strconv.Atoi(s)
	return err == nil && allDigits(s) && n <= 255
}

func hasEdgeSpace(s string) bool {
	first, _ := utf8.DecodeRuneInString(s)
	last, _ := utf8.DecodeLastRuneInString(s)
	return unicode.IsSpace(first) || unicode.IsSpace(last)
}

// validateBaseURL checks a base URL as written: it is never trimmed or
// normalised. It returns the URL without its one trailing slash.
func validateBaseURL(baseURL string) (string, error) {
	if baseURL == "" {
		return "", configurationError("The base URL is empty. Include the API version, for example " + liveBaseURL + ".")
	}
	candidate := strings.TrimSuffix(baseURL, "/")
	if hasEdgeSpace(baseURL) || hasEdgeSpace(candidate) {
		return "", configurationError("The base URL has leading or trailing whitespace, which the SDK never trims.")
	}
	for _, r := range baseURL {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", configurationError("The base URL contains whitespace or control characters.")
		}
	}
	if strings.ContainsRune(baseURL, '\\') {
		return "", configurationError("The base URL must not contain a backslash.")
	}
	// The parser's own error text would repeat the URL, which may hold userinfo, so none of it is used.
	parts, ok := splitBaseURL(candidate)
	if _, err := url.Parse(candidate); !ok || err != nil {
		return "", configurationError("The base URL isn't a valid URL.")
	}
	if parts.scheme != "https" && parts.scheme != "http" {
		return "", configurationError("The base URL must be an https URL, except to a loopback host.")
	}
	if parts.hasUserinfo {
		return "", configurationError("The base URL must not hold a user name or password; the API key goes in the apiKey argument.")
	}
	if strings.ContainsAny(candidate, "?#") {
		return "", configurationError("The base URL must not have a query or a fragment.")
	}
	if err := checkHost(parts); err != nil {
		return "", err
	}
	if err := checkPath(candidate, parts.path); err != nil {
		return "", err
	}
	if parts.scheme == "http" && !isLoopback(parts.host) {
		return "", configurationError("Plain http base URLs are allowed only to a loopback host.")
	}
	return candidate, nil
}

// checkHost refuses an empty or non-ASCII host and a port outside 1 to 65535.
func checkHost(parts rawURL) error {
	if parts.host == "" {
		return configurationError("The base URL has no host.")
	}
	for i := range len(parts.host) {
		if parts.host[i] < '!' || parts.host[i] > '~' {
			return configurationError("The base URL host must be ASCII; write an internationalised name in its xn-- form.")
		}
	}
	if !parts.hasPort {
		return nil
	}
	port, err := strconv.Atoi(parts.port)
	if err != nil || !allDigits(parts.port) || port < 1 || port > maxPort {
		return configurationError("The base URL port must be from 1 to 65535.")
	}
	return nil
}

// checkPath refuses a base URL without a path, with an empty segment, with a
// dot segment (written or percent-encoded), or ending in the v1 segment. The
// SDK appends paths to the base URL by concatenation, never reference
// resolution, so a dot segment would resolve on the wire to something else.
func checkPath(candidate, path string) error {
	if path == "" || path[0] != '/' {
		return configurationError("The base URL " + candidate + " has no path. Include the API version, for example " + liveBaseURL + ".")
	}
	segments := strings.Split(path[1:], "/")
	if slices.Contains(segments, "") {
		return configurationError("The base URL has an empty path segment (//).")
	}
	decodedPath, err := url.PathUnescape(path)
	if err != nil {
		return configurationError("The base URL isn't a valid URL.")
	}
	for segment := range strings.SplitSeq(decodedPath[1:], "/") {
		if segment == "." || segment == ".." {
			return configurationError("The base URL path must not hold dot segments (. or ..), written or percent-encoded.")
		}
	}
	if segments[len(segments)-1] == "v1" {
		return configurationError("The base URL " + candidate + " points at API v1, which this SDK doesn't support. Use /v1.1 instead, for example " + liveBaseURL + ".")
	}
	return nil
}
