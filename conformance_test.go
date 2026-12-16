package alsoasked_test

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

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// defaultPasses are the passes that run when ALSOASKED_PASSES is unset: the
// in-process one, so every `go test` runs the scenarios and a missing
// conformance directory fails CI.
const defaultPasses = "in-process"

// passSet is the passes ALSOASKED_PASSES selects: in-process, socket, and
// wire (the server for the wire-only scenarios alone).
type passSet struct {
	inProcess, socket, wire bool
}

// selectedPasses reads ALSOASKED_PASSES.
func selectedPasses() passSet {
	text := lookupEnv("ALSOASKED_PASSES")
	if text == "" {
		text = defaultPasses
	}
	list := strings.Split(text, ",")
	return passSet{
		inProcess: slices.Contains(list, "in-process"),
		socket:    slices.Contains(list, "socket"),
		wire:      slices.Contains(list, "wire"),
	}
}

// any reports whether a pass is selected.
func (p passSet) any() bool {
	return p.inProcess || p.socket || p.wire
}

// conformanceState is what the tests of one process share: the mock server
// and the results.
type conformanceState struct {
	mu           sync.Mutex
	server       *mockServer
	startEr      error
	started      bool
	results      map[string]*resultEntry
	observations map[string]map[string]jsonObject
}

// resultEntry is a results-file entry that the passes add to.
type resultEntry struct {
	status        string
	passes        []string
	reason        string
	note          string
	notApplicable map[string]string
	trace         jsonObject
}

var state = &conformanceState{
	results:      map[string]*resultEntry{},
	observations: map[string]map[string]jsonObject{},
}

// mock starts the mock server on first use.
func (s *conformanceState) mock() (*mockServer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		s.started = true
		s.server, s.startEr = startMockServer()
	}
	return s.server, s.startEr
}

// record merges a pass's result into the entry of its key.
func (s *conformanceState) record(key string, result runResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.results[key]
	if entry == nil {
		entry = &resultEntry{status: "passed"}
		s.results[key] = entry
	}
	entry.merge(result)
}

// merge folds one pass's result into an entry. A failure is never overwritten
// by a later pass, and a skip never hides an earlier failure.
func (e *resultEntry) merge(result runResult) {
	switch result.status {
	case "failed":
		if e.status != "failed" {
			e.status, e.reason = "failed", result.reason
		}
	case "skipped":
		if e.status != "failed" {
			e.status, e.reason = "skipped", result.reason
		}
	}
	for _, pass := range result.passes {
		if !slices.Contains(e.passes, pass) {
			e.passes = append(e.passes, pass)
		}
	}
	if result.note != "" {
		e.note = result.note
	}
	for pass, reason := range result.notApplicable {
		if e.notApplicable == nil {
			e.notApplicable = map[string]string{}
		}
		e.notApplicable[pass] = reason
	}
	if result.trace != nil {
		e.trace = result.trace
	}
}

// TestResultMergeKeepsAFailureOverALaterSkipAndPass checks the result merge
// ordering: once a pass fails, neither a skip nor a pass hides it.
func TestResultMergeKeepsAFailureOverALaterSkipAndPass(t *testing.T) {
	t.Parallel()
	entry := &resultEntry{status: "passed"}
	entry.merge(runResult{status: "passed", passes: []string{"in-process"}})
	entry.merge(runResult{status: "failed", passes: []string{"socket"}, reason: "first failure"})
	entry.merge(runResult{status: "skipped", passes: []string{"socket"}, reason: "later skip"})
	if entry.status != "failed" || entry.reason != "first failure" {
		t.Errorf("after failure and skip: %+v", entry)
	}
	entry.merge(runResult{status: "passed", passes: []string{"wire"}})
	if entry.status != "failed" {
		t.Errorf("a later pass overwrote the failure: %+v", entry)
	}
	skipped := &resultEntry{status: "passed"}
	skipped.merge(runResult{status: "skipped", reason: "skip first"})
	skipped.merge(runResult{status: "failed", reason: "failure second"})
	if skipped.status != "failed" || skipped.reason != "failure second" {
		t.Errorf("a failure after a skip: %+v", skipped)
	}
}

// TestMain writes the results file and stops the mock server once the tests
// are done.
func TestMain(m *testing.M) {
	child := lookupEnv("ALSOASKED_CHILD_SCENARIO") != ""
	// A run that names its passes or its results file wants the file: a stale one must not survive it.
	asked := lookupEnv("ALSOASKED_PASSES") != "" || lookupEnv("ALSOASKED_RESULTS") != ""
	if asked && !child {
		_ = os.Remove(resultsPath())
		for _, path := range observationFiles() {
			_ = os.Remove(path)
		}
	}
	code := m.Run()
	state.mu.Lock()
	server := state.server
	recorded := len(state.results)
	state.mu.Unlock()
	server.stop()
	if !child && (asked || recorded > 0) {
		if err := writeResults(recorded); err != nil {
			fmt.Fprintln(os.Stderr, "conformance results:", err)
			code = 1
		}
	}
	os.Exit(code) //nolint:forbidigo // TestMain's exit status carries a failed results write.
}

// resultsPath is where the results file goes.
func resultsPath() string {
	if path := lookupEnv("ALSOASKED_RESULTS"); path != "" {
		return path
	}
	return filepath.Join(".cache", "conformance-results.json")
}

// observationFiles lists the raw-observation dumps the runner writes.
func observationFiles() []string {
	directory := filepath.Dir(resultsPath())
	return []string{
		observationsPath("in-process"),
		observationsPath("socket"),
		filepath.Join(directory, "conformance-observations-in-process-request.json"),
	}
}

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// contractCommit is the commit of the conformance repository, when git can
// say.
func contractCommit() string {
	if commit := lookupEnv("ALSOASKED_CONTRACT_COMMIT"); commitPattern.MatchString(commit) {
		return commit
	}
	out, err := exec.CommandContext(context.Background(), "git", "-C", conformanceDir, "rev-parse", "HEAD").Output()
	if err != nil {
		return ""
	}
	if commit := strings.TrimSpace(string(out)); commitPattern.MatchString(commit) {
		return commit
	}
	return ""
}

// goRuntime names the Go toolchain: go1.27.5, without build suffixes.
func goRuntime() string {
	version := runtime.Version()
	if cut := strings.IndexAny(version, " -"); cut > 0 {
		version = version[:cut]
	}
	return version
}

// writeResults writes the results file of CONTRACT.md, "Runners".
func writeResults(recorded int) error {
	contract, err := contractVersion()
	if err != nil {
		if recorded == 0 && lookupEnv("CI") != "true" {
			// No conformance directory outside CI: the scenario tests skipped, and there is nothing to report.
			return nil
		}
		return err
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	results := jsonObject{}
	for key, entry := range state.results {
		results[key] = entry.toJSON()
	}
	document := jsonObject{
		"sdk": languageName, "sdkVersion": alsoasked.SDKVersion, "contract": contract,
		"runtime": goRuntime(), "results": results,
	}
	if commit := contractCommit(); commit != "" {
		document["contractCommit"] = commit
	}
	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the results: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(resultsPath()), 0o750); err != nil {
		return fmt.Errorf("create the results directory: %w", err)
	}
	if err := os.WriteFile(resultsPath(), append(encoded, '\n'), 0o600); err != nil {
		return fmt.Errorf("write the results: %w", err)
	}
	return nil
}

// toJSON renders a results entry; one whose every pass was left out is
// not-applicable.
func (e *resultEntry) toJSON() jsonObject {
	passes := make([]any, 0, len(e.passes))
	for _, pass := range e.passes {
		passes = append(passes, pass)
	}
	out := jsonObject{"status": e.status, "pass": passes}
	switch {
	case len(e.passes) == 0 && len(e.notApplicable) > 0:
		reasons := make([]string, 0, len(e.notApplicable))
		for _, pass := range sortedKeys(toObject(e.notApplicable)) {
			reasons = append(reasons, e.notApplicable[pass])
		}
		out["status"], out["reason"] = "not-applicable", strings.Join(reasons, "; ")
		return out
	case len(e.notApplicable) > 0:
		out["notApplicable"] = toObject(e.notApplicable)
	}
	if e.reason != "" {
		out["reason"] = e.reason
	}
	if e.note != "" {
		out["note"] = e.note
	}
	if e.trace != nil && e.status == "passed" {
		out["trace"] = e.trace
	}
	return out
}

func toObject(values map[string]string) jsonObject {
	out := jsonObject{}
	for key, value := range values {
		out[key] = value
	}
	return out
}

// loadSkips reads the committed skips file.
func loadSkips() (map[string]string, error) {
	raw, err := readJSONFile("conformance-skips.json")
	if err != nil {
		return nil, err
	}
	skips := map[string]string{}
	for _, item := range asList(raw) {
		object := asObject(item)
		id, reason := asString(object["id"]), asString(object["reason"])
		if id == "" || reason == "" {
			return nil, fmt.Errorf("conformance-skips.json has an entry without an id or reason: %+v", object)
		}
		if _, duplicate := skips[id]; duplicate {
			return nil, fmt.Errorf("conformance-skips.json lists %s more than once", id)
		}
		skips[id] = reason
	}
	return skips, nil
}

// unmetConditions are the runtime conditions the Go stack doesn't meet,
// each with its reason. None: net/http resends only on a reused connection
// and the mock closes every one; [http.Header] holds the raw Retry-After text;
// the SDK's copy of the client never follows a redirect; the transport
// delivers a 407; the other conditions are claimed by other languages alone.
var unmetConditions = map[string]string{}

// unmetRequirement gives the reason a pass is left out: a requirement of
// the scenario or case that Go's stack doesn't meet and that may leave out
// the pass.
func unmetRequirement(m *manifest, pass string, requirements []string) string {
	for _, requirement := range requirements {
		reason, unmet := unmetConditions[requirement]
		if !unmet {
			continue
		}
		for _, entry := range m.conditions {
			if entry.requires == requirement && slices.Contains(entry.passes, pass) && (len(entry.languages) == 0 || slices.Contains(entry.languages, languageName)) {
				return requirement + ": " + reason
			}
		}
	}
	return ""
}

// fixturesAvailable decides what a test does without the conformance
// directory: fail in CI, skip with the way to get it elsewhere.
func fixturesAvailable(t *testing.T) *manifest {
	t.Helper()
	m, err := manifestOnce()
	if err == nil {
		scenarios, _ := m.fixturesPresent()
		if scenarios >= len(m.scenarios) && len(m.scenarios) >= m.count && m.count > 0 {
			return m
		}
	}
	if lookupEnv("CI") == "true" {
		t.Fatalf("the conformance directory is empty or holds fewer scenarios than its manifest lists (%v): check out the submodule", err)
	}
	t.Skip("the conformance fixtures are missing: run `git submodule update --init`")
	return nil
}

// TestConformanceFixturesArePresent fails in CI, and skips elsewhere, when
// the conformance directory is empty or holds fewer scenarios than the
// manifest.
func TestConformanceFixturesArePresent(t *testing.T) { //nolint:paralleltest // It reads a shared directory and has nothing to gain.
	m := fixturesAvailable(t)
	scenarios, vectors := m.fixturesPresent()
	if scenarios < len(m.scenarios) || vectors < len(m.vectors) {
		t.Fatalf("the manifest lists %d scenarios and %d vectors; the directory holds %d and %d",
			len(m.scenarios), len(m.vectors), scenarios, vectors)
	}
}

// passesOf lists the passes a scenario runs in this process.
func passesOf(entry scenarioEntry, passes passSet) []string {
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

// controlPattern matches a failure reason that opens with the expectation
// key, as tools/check_results.py requires of a negative control.
func controlPattern(key string) *regexp.Regexp {
	return regexp.MustCompile(`^(?:(?:[scp][0-9]+|exchange x[0-9]+): )?(?:expected )?(?:(?:meta|error)\.)?` + regexp.QuoteMeta(key) + `(?:[^A-Za-z0-9(]|$)`)
}

// TestConformanceScenarios runs every scenario and case through the selected
// passes.
func TestConformanceScenarios(t *testing.T) { //nolint:paralleltest,gocognit // Scenarios set the process environment and share the mock server.
	passes := selectedPasses()
	if !passes.any() {
		t.Skip("set ALSOASKED_PASSES (in-process, socket, wire) or run `mise run conformance`")
	}
	m := fixturesAvailable(t)
	skips, err := loadSkips()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	attempted := map[string]runItem{}
	for _, item := range m.items() {
		for _, pass := range passesOf(item.entry, passes) {
			t.Run(item.key()+"/"+pass, func(t *testing.T) {
				key := item.key()
				if reason, skipped := skips[key]; skipped {
					state.record(key, runResult{status: "skipped", reason: reason})
					t.Skip(reason)
				}
				if reason := unmetRequirement(m, pass, item.requires); reason != "" {
					state.record(key, runResult{status: "passed", notApplicable: map[string]string{pass: reason}})
					return
				}
				observation, runErr := observeOne(t, item, pass)
				if runErr != nil {
					state.record(key, failedResult(pass, runErr.Error()))
				} else {
					state.addObservation(pass, key, observation)
				}
				mu.Lock()
				attempted[key] = item
				mu.Unlock()
			})
		}
	}
	state.checkPass(t, "in-process")
	state.checkPass(t, "socket")
	for _, item := range m.items() { //nolint:paralleltest // Only checks the results the subtests recorded.
		if _, ran := attempted[item.key()]; !ran {
			continue
		}
		assertScenarioResult(t, item)
	}
}

// assertScenarioResult fails the test for a result the central checker
// recorded, keeping negative controls failing on their own expectation key.
func assertScenarioResult(t *testing.T, item runItem) {
	t.Helper()
	key := item.key()
	result, ok := state.resultSnapshot(key)
	if !ok {
		t.Errorf("%s: no result recorded", key)
		return
	}
	if item.entry.hasTag("negative-control") {
		if result.status != "failed" {
			t.Errorf("%s: the negative control passed, but must fail on %s", key, item.entry.controlKey)
		} else if !controlPattern(item.entry.controlKey).MatchString(result.reason) {
			t.Errorf("%s: the negative control's reason must open with %q: %s", key, item.entry.controlKey, result.reason)
		}
		return
	}
	if result.status == "failed" {
		t.Errorf("%s: %s", key, result.reason)
	}
}

// observeOne runs a scenario through a pass: in a child process when the
// stack reads the scenario's environment once per process, else here.
func observeOne(t *testing.T, item runItem, pass string) (jsonObject, error) {
	t.Helper()
	var server sessionServer
	var mock *mockServer
	if pass == "socket" {
		var err error
		if mock, err = state.mock(); err != nil {
			return nil, err
		}
		server = mock
	}
	if pass == "socket" {
		scenario, err := loadScenario(item.entry, item.caseName)
		if err != nil {
			return nil, err
		}
		if needsOwnProcess(scenario) {
			return runInChild(item, mock)
		}
	}
	return observeScenarioPass(t, item, pass, server)
}

// observeScenarioPass runs a scenario in this process and returns its raw
// observation.
func observeScenarioPass(t *testing.T, item runItem, pass string, server sessionServer) (observation jsonObject, err error) {
	t.Helper()
	r, newErr := newRunner(item, pass, server)
	if newErr != nil {
		return nil, newErr
	}
	defer r.close()
	r.setEnvironment(t)
	if pass == "socket" {
		return r.execute()
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			observation, err = nil, fmt.Errorf("%s", panicText(recovered))
		}
	}()
	synctest.Test(t, func(*testing.T) {
		observation, err = r.execute()
	})
	return observation, err
}

// needsOwnProcess reports whether a scenario sets an environment variable
// the HTTP stack caches: net/http reads HTTPS_PROXY once per process.
func needsOwnProcess(scenario jsonObject) bool {
	for name := range asObject(asObject(scenario["client"])["env"]) {
		if !strings.HasPrefix(name, "ALSOASKED_") {
			return true
		}
	}
	return false
}

const childMarker = "ALSOASKED_CHILD_RESULT "

// runInChild runs a socket-pass scenario in a fresh test process whose
// environment carries the scenario's variables from the start.
func runInChild(item runItem, server *mockServer) (jsonObject, error) {
	scenario, err := loadScenario(item.entry, item.caseName)
	if err != nil {
		return nil, err
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run=^TestConformanceChild$", "-test.count=1") //nolint:gosec // The test binary itself.
	command.Env = append(os.Environ(), "ALSOASKED_CHILD_SCENARIO="+item.key(), "ALSOASKED_MOCK_URL="+server.base)
	placeholders := map[string]string{"$mockProxyUrl": server.base}
	env := asObject(asObject(scenario["client"])["env"])
	for _, name := range sortedKeys(env) {
		if !strings.HasPrefix(name, "ALSOASKED_") {
			command.Env = append(command.Env, name+"="+replacePlaceholders(asString(env[name]), placeholders))
		}
	}
	output, runErr := command.CombinedOutput()
	for line := range strings.SplitSeq(string(output), "\n") {
		if payload, found := strings.CutPrefix(line, childMarker); found {
			return decodeChildObservation(payload)
		}
	}
	return nil, fmt.Errorf("the child test process printed no result (%w): %s", runErr, tail(string(output)))
}

func tail(text string) string {
	if len(text) > 600 {
		return text[len(text)-600:]
	}
	return text
}

func decodeChildObservation(payload string) (jsonObject, error) {
	decoded, err := decodeJSON([]byte(payload))
	if err != nil {
		return nil, err
	}
	object := asObject(decoded)
	if message := asString(object["error"]); message != "" {
		return nil, fmt.Errorf("%s", message)
	}
	observation := asObject(object["observation"])
	if observation == nil {
		return nil, fmt.Errorf("the child test process printed no observation: %s", payload)
	}
	return observation, nil
}

// TestConformanceChild is the child process of runInChild; it does nothing
// otherwise.
func TestConformanceChild(t *testing.T) { //nolint:paralleltest // It sets the process environment.
	key := lookupEnv("ALSOASKED_CHILD_SCENARIO")
	if key == "" {
		t.Skip("runs only as the child of the scenarios that need their own process")
	}
	m := fixturesAvailable(t)
	server := &mockServer{base: lookupEnv("ALSOASKED_MOCK_URL"), client: newControlClient()}
	for _, item := range m.items() {
		if item.key() != key {
			continue
		}
		observation, runErr := observeScenarioPass(t, item, "socket", server)
		payload := jsonObject{"observation": observation}
		if runErr != nil {
			payload = jsonObject{"error": runErr.Error()}
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		t.Log(childMarker + string(encoded))
		fmt.Fprintln(os.Stdout, childMarker+string(encoded))
		return
	}
	t.Fatalf("no scenario %s", key)
}

// TestConformanceWebhookVectors runs the webhook vectors in the forms Go
// has.
func TestConformanceWebhookVectors(t *testing.T) { //nolint:paralleltest,gocognit // The results are shared.
	passes := selectedPasses()
	if !passes.inProcess {
		t.Skip("set ALSOASKED_PASSES=in-process or run `mise run conformance`")
	}
	m := fixturesAvailable(t)
	skips, err := loadSkips()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	attempted := map[string]bool{}
	extra := map[string]map[string]jsonObject{}
	var extraOrder []string
	for _, name := range m.goVectors() {
		t.Run(name, func(t *testing.T) {
			key := "webhook-vector/" + name
			if reason, skipped := skips[key]; skipped {
				state.record(key, runResult{status: "skipped", reason: reason})
				t.Skip(reason)
			}
			vector, loadErr := loadVector(name)
			if loadErr != nil {
				state.record(key, failedResult("in-process", loadErr.Error()))
			} else if forms := vectorForms(vector); len(forms) == 0 {
				state.record(key, failedResult("in-process", "the vector has no raw or request form"))
			} else {
				state.addObservation("in-process", key, observeVector(vector, forms[0]))
				for _, form := range forms[1:] {
					mu.Lock()
					if extra[form] == nil {
						extra[form] = map[string]jsonObject{}
						extraOrder = append(extraOrder, form)
					}
					extra[form][key] = observeVector(vector, form)
					mu.Unlock()
				}
			}
			mu.Lock()
			attempted[name] = true
			mu.Unlock()
		})
	}
	state.checkPass(t, "in-process")
	for _, form := range extraOrder {
		state.checkExtra(t, "in-process-"+form, "in-process", extra[form])
	}
	for _, name := range m.goVectors() { //nolint:paralleltest // Only checks the results the subtests recorded.
		if !attempted[name] {
			continue
		}
		key := "webhook-vector/" + name
		result, ok := state.resultSnapshot(key)
		if !ok {
			t.Errorf("%s: no result recorded", key)
			continue
		}
		if result.status == "failed" {
			t.Errorf("%s: %s", key, result.reason)
		}
	}
}
