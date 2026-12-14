package alsoasked

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// cfDefaultPasses are the passes that run when ALSOASKED_PASSES is unset: the
// in-process one, which needs no Python, so every `go test` runs the
// scenarios and a missing conformance directory fails CI.
const cfDefaultPasses = "in-process"

// cfPassSet is the passes ALSOASKED_PASSES selects: in-process, socket, and
// wire (the server for the wire-only scenarios alone).
type cfPassSet struct {
	inProcess, socket, wire bool
}

// cfSelectedPasses reads ALSOASKED_PASSES.
func cfSelectedPasses() cfPassSet {
	text := cfLookupEnv("ALSOASKED_PASSES")
	if text == "" {
		text = cfDefaultPasses
	}
	list := strings.Split(text, ",")
	return cfPassSet{
		inProcess: slices.Contains(list, "in-process"),
		socket:    slices.Contains(list, "socket"),
		wire:      slices.Contains(list, "wire"),
	}
}

// any reports whether a pass is selected.
func (p cfPassSet) any() bool {
	return p.inProcess || p.socket || p.wire
}

// cfConformanceState is what the tests of one process share: the mock server
// and the results.
type cfConformanceState struct {
	mu      sync.Mutex
	server  *cfMockServer
	startEr error
	started bool
	results map[string]*cfResultEntry
}

// cfResultEntry is a results-file entry that the passes add to.
type cfResultEntry struct {
	status        string
	passes        []string
	reason        string
	notApplicable map[string]string
	trace         cfJSONObject
}

var cfState = &cfConformanceState{results: map[string]*cfResultEntry{}}

// mock starts the mock server on first use.
func (s *cfConformanceState) mock() (*cfMockServer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		s.started = true
		s.server, s.startEr = cfStartMockServer()
	}
	return s.server, s.startEr
}

// record merges a pass's result into the entry of its key.
func (s *cfConformanceState) record(key string, result cfRunResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.results[key]
	if entry == nil {
		entry = &cfResultEntry{status: "passed"}
		s.results[key] = entry
	}
	if result.status == "failed" && entry.status != "failed" {
		entry.status, entry.reason = "failed", result.reason
	}
	if result.status == "skipped" {
		entry.status, entry.reason = "skipped", result.reason
	}
	entry.passes = append(entry.passes, result.passes...)
	for pass, reason := range result.notApplicable {
		if entry.notApplicable == nil {
			entry.notApplicable = map[string]string{}
		}
		entry.notApplicable[pass] = reason
	}
	if result.trace != nil {
		entry.trace = result.trace
	}
}

// TestMain writes the results file and stops the mock server once the tests
// are done.
func TestMain(m *testing.M) {
	passes := cfSelectedPasses()
	child := cfLookupEnv("ALSOASKED_CHILD_SCENARIO") != ""
	if passes.any() && !child {
		_ = os.Remove(cfResultsPath())
	}
	code := m.Run()
	cfState.mu.Lock()
	server := cfState.server
	cfState.mu.Unlock()
	server.stop()
	if passes.any() && !child {
		if err := cfWriteResults(); err != nil {
			fmt.Fprintln(os.Stderr, "conformance results:", err)
			code = 1
		}
	}
	os.Exit(code) //nolint:forbidigo // TestMain's exit status carries a failed results write.
}

// cfResultsPath is where the results file goes.
func cfResultsPath() string {
	if path := cfLookupEnv("ALSOASKED_RESULTS"); path != "" {
		return path
	}
	return filepath.Join(".cache", "conformance-results.json")
}

var cfCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// cfContractCommit is the commit of the conformance repository, when git can
// say.
func cfContractCommit() string {
	if commit := cfLookupEnv("ALSOASKED_CONTRACT_COMMIT"); cfCommitPattern.MatchString(commit) {
		return commit
	}
	out, err := exec.CommandContext(context.Background(), "git", "-C", cfConformanceDir, "rev-parse", "HEAD").Output()
	if err != nil {
		return ""
	}
	if commit := strings.TrimSpace(string(out)); cfCommitPattern.MatchString(commit) {
		return commit
	}
	return ""
}

// cfGoRuntime names the Go toolchain: go1.27.5, without build suffixes.
func cfGoRuntime() string {
	version := runtime.Version()
	if cut := strings.IndexAny(version, " -"); cut > 0 {
		version = version[:cut]
	}
	return version
}

// cfWriteResults writes the results file of CONTRACT.md, "Runners".
func cfWriteResults() error {
	contract, err := cfContractVersion()
	if err != nil {
		return err
	}
	cfState.mu.Lock()
	defer cfState.mu.Unlock()
	results := cfJSONObject{}
	for key, entry := range cfState.results {
		results[key] = entry.toJSON()
	}
	document := cfJSONObject{
		"sdk": cfLanguageName, "sdkVersion": version, "contract": contract,
		"runtime": cfGoRuntime(), "results": results,
	}
	if commit := cfContractCommit(); commit != "" {
		document["contractCommit"] = commit
	}
	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the results: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(cfResultsPath()), 0o750); err != nil {
		return fmt.Errorf("create the results directory: %w", err)
	}
	if err := os.WriteFile(cfResultsPath(), append(encoded, '\n'), 0o600); err != nil {
		return fmt.Errorf("write the results: %w", err)
	}
	return nil
}

// toJSON renders a results entry; one whose every pass was left out is
// not-applicable.
func (e *cfResultEntry) toJSON() cfJSONObject {
	passes := make([]any, 0, len(e.passes))
	for _, pass := range e.passes {
		passes = append(passes, pass)
	}
	out := cfJSONObject{"status": e.status, "pass": passes}
	switch {
	case len(e.passes) == 0 && len(e.notApplicable) > 0:
		reasons := make([]string, 0, len(e.notApplicable))
		for _, pass := range cfSortedKeys(cfToObject(e.notApplicable)) {
			reasons = append(reasons, e.notApplicable[pass])
		}
		out["status"], out["reason"] = "not-applicable", strings.Join(reasons, "; ")
		return out
	case len(e.notApplicable) > 0:
		out["notApplicable"] = cfToObject(e.notApplicable)
	}
	if e.reason != "" {
		out["reason"] = e.reason
	}
	if e.trace != nil && e.status == "passed" {
		out["trace"] = e.trace
	}
	return out
}

func cfToObject(values map[string]string) cfJSONObject {
	out := cfJSONObject{}
	for key, value := range values {
		out[key] = value
	}
	return out
}

// cfLoadSkips reads the committed skips file.
func cfLoadSkips() (map[string]string, error) {
	raw, err := cfReadJSONFile("conformance-skips.json")
	if err != nil {
		return nil, err
	}
	skips := map[string]string{}
	for _, item := range cfAsList(raw) {
		object := cfAsObject(item)
		skips[cfAsString(object["id"])] = cfAsString(object["reason"])
	}
	return skips, nil
}

// cfUnmetConditions are the runtime conditions the Go stack doesn't meet,
// each with its reason. None: net/http resends only on a reused connection
// and the mock closes every one; [http.Header] holds the raw Retry-After text;
// the SDK's copy of the client never follows a redirect; the transport
// delivers a 407; the other conditions are claimed by other languages alone.
var cfUnmetConditions = map[string]string{}

// cfUnmetRequirement gives the reason a pass is left out: a requirement of
// the scenario or case that Go's stack doesn't meet and that may leave out
// the pass.
func cfUnmetRequirement(m *cfManifest, pass string, requirements []string) string {
	for _, requirement := range requirements {
		reason, unmet := cfUnmetConditions[requirement]
		if !unmet {
			continue
		}
		for _, entry := range m.conditions {
			if entry.requires == requirement && slices.Contains(entry.passes, pass) && (len(entry.languages) == 0 || slices.Contains(entry.languages, cfLanguageName)) {
				return requirement + ": " + reason
			}
		}
	}
	return ""
}

// cfFixturesAvailable decides what a test does without the conformance
// directory: fail in CI, skip with the way to get it elsewhere.
func cfFixturesAvailable(t *testing.T) *cfManifest {
	t.Helper()
	m, err := cfManifestOnce()
	if err == nil {
		scenarios, _ := m.fixturesPresent()
		if scenarios >= len(m.scenarios) && len(m.scenarios) >= m.count && m.count > 0 {
			return m
		}
	}
	if cfLookupEnv("CI") == "true" {
		t.Fatalf("the conformance directory is empty or holds fewer scenarios than its manifest lists (%v): check out the submodule", err)
	}
	t.Skip("the conformance fixtures are missing: run `git submodule update --init`")
	return nil
}

// TestConformanceFixturesArePresent fails in CI, and skips elsewhere, when
// the conformance directory is empty or holds fewer scenarios than the
// manifest.
func TestConformanceFixturesArePresent(t *testing.T) { //nolint:paralleltest // It reads a shared directory and has nothing to gain.
	m := cfFixturesAvailable(t)
	scenarios, vectors := m.fixturesPresent()
	if scenarios < len(m.scenarios) || vectors < len(m.vectors) {
		t.Fatalf("the manifest lists %d scenarios and %d vectors; the directory holds %d and %d",
			len(m.scenarios), len(m.vectors), scenarios, vectors)
	}
}

// cfPassesOf lists the passes a scenario runs in this process.
func cfPassesOf(entry cfScenarioEntry, passes cfPassSet) []string {
	var out []string
	if passes.inProcess && !entry.hasTag("wire-only") {
		out = append(out, "in-process")
	}
	socket := passes.socket || (passes.wire && entry.hasTag("wire-only"))
	if socket && !entry.hasTag("in-process") && !entry.hasTag("local") {
		out = append(out, "socket")
	}
	return out
}

// cfControlPattern matches a failure reason that opens with the expectation
// key, as tools/check_results.py requires of a negative control.
func cfControlPattern(key string) *regexp.Regexp {
	return regexp.MustCompile(`^(?:(?:[scp][0-9]+|exchange x[0-9]+): )?(?:expected )?(?:(?:meta|error)\.)?` + regexp.QuoteMeta(key) + `(?:[^A-Za-z0-9(]|$)`)
}

// TestConformanceScenarios runs every scenario and case through the selected
// passes.
func TestConformanceScenarios(t *testing.T) { //nolint:paralleltest // Scenarios set the process environment and share the mock server.
	passes := cfSelectedPasses()
	if !passes.any() {
		t.Skip("set ALSOASKED_PASSES (in-process, socket, wire) or run `mise run conformance`")
	}
	m := cfFixturesAvailable(t)
	skips, err := cfLoadSkips()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range m.items() { //nolint:paralleltest // Scenarios set the process environment and share the mock server.
		for _, pass := range cfPassesOf(item.entry, passes) {
			t.Run(item.key()+"/"+pass, func(t *testing.T) {
				cfRunScenarioTest(t, m, item, pass, skips)
			})
		}
	}
}

// cfRunScenarioTest runs one scenario through one pass and records its
// result.
func cfRunScenarioTest(t *testing.T, m *cfManifest, item cfRunItem, pass string, skips map[string]string) {
	t.Helper()
	key := item.key()
	if reason, skipped := skips[key]; skipped {
		cfState.record(key, cfRunResult{status: "skipped", reason: reason})
		t.Skip(reason)
	}
	if reason := cfUnmetRequirement(m, pass, item.requires); reason != "" {
		cfState.record(key, cfRunResult{status: "passed", notApplicable: map[string]string{pass: reason}})
		return
	}
	result := cfRunOne(t, item, pass)
	cfState.record(key, result)
	if item.entry.hasTag("negative-control") {
		if result.status != "failed" {
			t.Errorf("the negative control passed, but must fail on %s", item.entry.controlKey)
		} else if !cfControlPattern(item.entry.controlKey).MatchString(result.reason) {
			t.Errorf("the negative control's reason must open with %q: %s", item.entry.controlKey, result.reason)
		}
		return
	}
	if result.status == "failed" {
		t.Error(result.reason)
	}
}

// cfRunOne runs a scenario through a pass: in a child process when the stack
// reads the scenario's environment once per process, else here.
func cfRunOne(t *testing.T, item cfRunItem, pass string) cfRunResult {
	t.Helper()
	var server *cfMockServer
	if pass == "socket" {
		var err error
		if server, err = cfState.mock(); err != nil {
			return cfFailedResult(pass, err.Error())
		}
	}
	scenario, err := cfLoadScenario(item.entry, item.caseName)
	if err != nil {
		return cfFailedResult(pass, err.Error())
	}
	if pass == "socket" && cfNeedsOwnProcess(scenario) {
		return cfRunInChild(item, server)
	}
	return cfRunScenarioPass(t, item, pass, server)
}

// cfRunScenarioPass runs a scenario in this process.
func cfRunScenarioPass(t *testing.T, item cfRunItem, pass string, server *cfMockServer) cfRunResult {
	t.Helper()
	r, err := cfNewRunner(item, pass, server)
	if err != nil {
		return cfFailedResult(pass, err.Error())
	}
	defer r.close()
	r.setEnvironment(t)
	if pass == "socket" {
		return r.execute()
	}
	result := cfFailedResult(pass, "the bubble ended without a result")
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				result = cfFailedResult(pass, cfPanicText(recovered))
			}
		}()
		synctest.Test(t, func(*testing.T) {
			result = r.execute()
		})
	}()
	return result
}

// cfNeedsOwnProcess reports whether a scenario sets an environment variable
// the HTTP stack caches: net/http reads HTTPS_PROXY once per process.
func cfNeedsOwnProcess(scenario cfJSONObject) bool {
	for name := range cfAsObject(cfAsObject(scenario["client"])["env"]) {
		if !strings.HasPrefix(name, "ALSOASKED_") {
			return true
		}
	}
	return false
}

const cfChildMarker = "ALSOASKED_CHILD_RESULT "

// cfRunInChild runs a socket-pass scenario in a fresh test process whose
// environment carries the scenario's variables from the start.
func cfRunInChild(item cfRunItem, server *cfMockServer) cfRunResult {
	scenario, err := cfLoadScenario(item.entry, item.caseName)
	if err != nil {
		return cfFailedResult("socket", err.Error())
	}
	executable, err := os.Executable()
	if err != nil {
		return cfFailedResult("socket", err.Error())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run=^TestConformanceChild$", "-test.count=1") //nolint:gosec // The test binary itself.
	command.Env = append(os.Environ(), "ALSOASKED_CHILD_SCENARIO="+item.key(), "ALSOASKED_MOCK_URL="+server.base)
	placeholders := map[string]string{"$mockProxyUrl": server.base}
	env := cfAsObject(cfAsObject(scenario["client"])["env"])
	for _, name := range cfSortedKeys(env) {
		if !strings.HasPrefix(name, "ALSOASKED_") {
			command.Env = append(command.Env, name+"="+cfReplacePlaceholders(cfAsString(env[name]), placeholders))
		}
	}
	output, runErr := command.CombinedOutput()
	for line := range strings.SplitSeq(string(output), "\n") {
		if payload, found := strings.CutPrefix(line, cfChildMarker); found {
			return cfDecodeChildResult(payload)
		}
	}
	return cfFailedResult("socket", fmt.Sprintf("the child test process printed no result (%v): %s", runErr, cfTail(string(output))))
}

func cfTail(text string) string {
	if len(text) > 600 {
		return text[len(text)-600:]
	}
	return text
}

func cfDecodeChildResult(payload string) cfRunResult {
	decoded, err := cfDecodeJSON([]byte(payload))
	if err != nil {
		return cfFailedResult("socket", err.Error())
	}
	object := cfAsObject(decoded)
	return cfRunResult{status: cfAsString(object["status"]), passes: []string{"socket"}, reason: cfAsString(object["reason"])}
}

// TestConformanceChild is the child process of runInChild; it does nothing
// otherwise.
func TestConformanceChild(t *testing.T) { //nolint:paralleltest // It sets the process environment.
	key := cfLookupEnv("ALSOASKED_CHILD_SCENARIO")
	if key == "" {
		t.Skip("runs only as the child of the scenarios that need their own process")
	}
	m := cfFixturesAvailable(t)
	server := &cfMockServer{base: cfLookupEnv("ALSOASKED_MOCK_URL"), client: cfNewControlClient()}
	for _, item := range m.items() {
		if item.key() != key {
			continue
		}
		result := cfRunScenarioPass(t, item, "socket", server)
		encoded, err := json.Marshal(cfJSONObject{"status": result.status, "reason": result.reason})
		if err != nil {
			t.Fatal(err)
		}
		t.Log(cfChildMarker + string(encoded))
		fmt.Fprintln(os.Stdout, cfChildMarker+string(encoded))
		return
	}
	t.Fatalf("no scenario %s", key)
}

// TestConformanceWebhookVectors runs the webhook vectors in the forms Go
// has.
func TestConformanceWebhookVectors(t *testing.T) { //nolint:paralleltest // The results are shared.
	passes := cfSelectedPasses()
	if !passes.inProcess {
		t.Skip("set ALSOASKED_PASSES=in-process or run `mise run conformance`")
	}
	m := cfFixturesAvailable(t)
	skips, err := cfLoadSkips()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range m.goVectors() { //nolint:paralleltest // The results are shared.
		t.Run(name, func(t *testing.T) {
			key := "webhook-vector/" + name
			if reason, skipped := skips[key]; skipped {
				cfState.record(key, cfRunResult{status: "skipped", reason: reason})
				t.Skip(reason)
			}
			failures := cfRunVectorForms(name)
			result := cfRunResult{status: "passed", passes: []string{"in-process"}}
			if len(failures) > 0 {
				result = cfFailedResult("in-process", failures...)
			}
			cfState.record(key, result)
			for _, failure := range failures {
				t.Error(failure)
			}
		})
	}
}

// cfRunVectorForms runs a vector through each form Go has and returns what
// differs.
func cfRunVectorForms(name string) []string {
	vector, err := cfLoadVector(name)
	if err != nil {
		return []string{err.Error()}
	}
	if !cfForGo(cfAsStrings(vector["onlyFor"])) {
		return nil
	}
	forms := cfVectorForms(vector)
	if len(forms) == 0 {
		return []string{"the vector has no raw or request form"}
	}
	var failures []string
	for _, form := range forms {
		for _, failure := range cfCheckVector(vector, cfRunVector(vector, form)) {
			failures = append(failures, form+": "+failure)
		}
	}
	return failures
}
