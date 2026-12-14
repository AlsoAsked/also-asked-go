// Command runexamples runs the examples of the nested examples module
// against the conformance mock server and checks them (plan section 2.17).
//
// Each runnable example gets an example session of the mock server, runs
// with ALSOASKED_BASE_URL set to the session's base URL, and must exit 0
// with the standard output of examples/expected/<name>.txt. Each webhook
// handler runs on a loopback port and the mock server delivers to it a
// valid, a tampered, a stale, an empty, an other-environment and a large
// event.
//
// Run it from the module root, as mise run examples:run does. It needs
// Python 3.11 or later for the mock server.
//
//	go run ./internal/cmd/runexamples [-write] [-package] [-advisory names] [name ...]
//
// With -advisory chi,gin a failure of those handlers is reported, with a
// GitHub warning annotation, but doesn't fail the run: only the net/http
// handler of the README gates (plan section 2.17).
//
// With -package it runs only the quick start, built the way a user of the
// module builds it: from the module zip, in a clean consumer module (the
// packaging test of plan section 4.1).
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// scratch holds the built programs and the mock server's port file.
	scratch = ".examples"
	// timeScale shortens the mock server's sleeps, as the example
	// sessions assume.
	timeScale = 0.01
	// exampleTimeout bounds one example, whose polls can take 5 s each.
	exampleTimeout = 2 * time.Minute
	// queuedDeliveries is how many deliveries a sandbox handler queues:
	// the valid and the large event.
	queuedDeliveries = 2
)

// sandboxKey and signingKey are the credentials every program runs with.
var (
	sandboxKey = "aa-sandbox-conformance" + strings.Repeat("0", 32)
	signingKey = strings.Repeat("0", 96)
)

// example is one runnable example: its scenario and its package.
type example struct {
	name    string
	pkg     string
	session bool
}

// handler is one webhook handler: its framework and its package.
type handler struct {
	name string
	pkg  string
}

var examples = []example{
	{"quickstart", "core/quickstart", true},
	{"get_account", "core/get_account", true},
	{"perform_search", "core/perform_search", true},
	{"search_options", "core/search_options", true},
	{"start_and_wait", "core/start_and_wait", true},
	{"get_search", "core/get_search", true},
	{"delete_search", "core/delete_search", true},
	{"list_searches", "core/list_searches", true},
	{"iterate_searches", "core/iterate_searches", true},
	{"verify_webhook", "core/verify_webhook", false},
	{"idempotency_key", "core/idempotency_key", true},
	{"custom_http_client", "core/custom_http_client", true},
	{"configuration", "core/configuration", true},
	{"catch_errors", "core/catch_errors", true},
	{"handle_errors", "core/handle_errors", true},
	{"safe_resend", "core/safe_resend", true},
	{"retry_loop", "core/retry_loop", true},
	{"rate_limits", "core/rate_limits", true},
	{"timeouts_and_cancellation", "core/timeouts_and_cancellation", true},
	{"wait_timeout", "core/wait_timeout", true},
	{"bulk_search", "core/bulk_search", true},
	{"queue_job", "jobs/goroutines", true},
	{"serverless", "serverless/lambda", true},
	{"sign_webhook", "core/sign_webhook", false},
	{"testing", "core/testing", false},
}

var handlers = []handler{
	{"nethttp", "webhooks/nethttp"},
	{"chi", "webhooks/chi"},
	{"gin", "webhooks/gin"},
}

// deliveries are the kinds the mock server delivers, with the answer each
// needs.
var deliveries = []struct {
	kind   string
	accept func(status int) bool
}{
	{"valid", is2xx},
	{"tampered", isUnauthorized},
	{"stale", isUnauthorized},
	{"empty", is2xx},
	{"other-environment", is2xx},
	{"large", is2xx},
}

var queuedLine = regexp.MustCompile(`^Queued search (\S+)$`)

func is2xx(status int) bool { return status >= 200 && status < 300 }

func isUnauthorized(status int) bool { return status == http.StatusUnauthorized }

func main() {
	write := flag.Bool("write", false,
		"record the standard output as the expected files instead of comparing")
	packaged := flag.Bool("package", false,
		"build the quick start from the module zip in a clean module and run only that")
	advisory := flag.String("advisory", "",
		"comma-separated handlers whose failures are reported but don't fail the run")
	flag.Parse()
	failures, err := run(context.Background(), runOptions{
		write:    *write,
		packaged: *packaged,
		advisory: strings.Split(*advisory, ","),
	}, flag.Args())
	if err != nil {
		fmt.Fprintln(os.Stderr, "runexamples:", err)
		os.Exit(1)
	}
	if failures > 0 {
		os.Exit(1)
	}
}

// say writes one line of progress to standard output.
func say(format string, args ...any) {
	fmt.Fprintf(os.Stdout, format+"\n", args...)
}

// pause sleeps for d, or until ctx ends.
func pause(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// runOptions are the flags of a run.
type runOptions struct {
	write    bool
	packaged bool
	// advisory names the handlers whose failures don't fail the run.
	advisory []string
}

// selectPrograms returns the examples and the handlers called in names, or all
// of them when names is empty.
func selectPrograms(names []string) ([]example, []handler) {
	chosen := func(name string) bool {
		return len(names) == 0 || slices.Contains(names, name)
	}
	var selectedExamples []example
	for _, item := range examples {
		if chosen(item.name) {
			selectedExamples = append(selectedExamples, item)
		}
	}
	var selectedHandlers []handler
	for _, item := range handlers {
		if chosen(item.name) {
			selectedHandlers = append(selectedHandlers, item)
		}
	}
	return selectedExamples, selectedHandlers
}

// splitHandlers separates the handlers that gate from the advisory ones.
func splitHandlers(all []handler, advisory []string) (gated, advised []handler) {
	for _, item := range all {
		if slices.Contains(advisory, item.name) {
			advised = append(advised, item)
		} else {
			gated = append(gated, item)
		}
	}
	return gated, advised
}

// run builds the selected programs, starts the mock server and runs them,
// and returns the number of failures.
func run(ctx context.Context, options runOptions, names []string) (int, error) {
	write, packaged := options.write, options.packaged
	if packaged {
		names = []string{"quickstart"}
	}
	selectedExamples, selectedHandlers := selectPrograms(names)
	total := len(selectedExamples) + len(selectedHandlers)
	if total == 0 {
		return 0, fmt.Errorf("no example or handler is called %s",
			strings.Join(names, ", "))
	}

	if err := os.MkdirAll(scratch, 0o750); err != nil {
		return 0, fmt.Errorf("create %s: %w", scratch, err)
	}
	dir, err := os.MkdirTemp(scratch, "run-")
	if err != nil {
		return 0, fmt.Errorf("create a run directory: %w", err)
	}
	defer os.RemoveAll(dir)
	bin, err := filepath.Abs(filepath.Join(dir, "bin"))
	if err != nil {
		return 0, fmt.Errorf("resolve the run directory: %w", err)
	}
	// The advisory handlers build one by one, so that a build error of one of
	// them only warns, while the examples and the other handlers gate.
	gated, advised := splitHandlers(selectedHandlers, options.advisory)
	if buildErr := buildAll(ctx, dir, bin, packaged, selectedExamples, gated); buildErr != nil {
		return 0, buildErr
	}
	results := &tally{advisory: options.advisory}
	for _, item := range advised {
		if buildErr := build(ctx, bin, nil, []handler{item}); buildErr != nil {
			results.record(buildErr, item.name)
			continue
		}
		gated = append(gated, item)
	}
	mock, err := startMock(ctx, filepath.Join(dir, "port"))
	if err != nil {
		return 0, err
	}
	defer mock.stop()

	for _, item := range selectedExamples {
		if err = runExample(ctx, mock, bin, item, write); err != nil {
			results.failures++
			fmt.Fprintf(os.Stderr, "FAIL %s: %v\n", item.name, err)
			continue
		}
		say("ok %s", item.name)
	}
	for _, item := range gated {
		results.record(runHandler(ctx, mock, bin, item), item.name)
	}
	say("%d of %d passed", total-results.failures-results.advisoryFailures, total)
	if results.advisoryFailures > 0 {
		say("%d advisory handlers failed; they don't fail the run", results.advisoryFailures)
	}
	return results.failures, nil
}

// tally counts the failures of a run: a failure of an advisory handler only
// warns.
type tally struct {
	advisory         []string
	failures         int
	advisoryFailures int
}

// record reports a handler's build or run result.
func (t *tally) record(err error, name string) {
	switch {
	case err == nil:
	case slices.Contains(t.advisory, name):
		t.advisoryFailures++
		fmt.Fprintf(os.Stderr, "ADVISORY FAIL %s: %v\n", name, err)
		say("::warning title=Advisory webhook handler failed::%s", name)
	default:
		t.failures++
		fmt.Fprintf(os.Stderr, "FAIL %s: %v\n", name, err)
	}
}

// buildAll builds the programs of a run: from the module zip for the packaging
// test, from the examples module otherwise.
func buildAll(
	ctx context.Context, dir, bin string, packaged bool, selectedExamples []example,
	selectedHandlers []handler,
) error {
	if packaged {
		return buildPackaged(ctx, dir, bin)
	}
	return build(ctx, bin, selectedExamples, selectedHandlers)
}

// build compiles every selected program into bin.
func build(
	ctx context.Context, bin string, selectedExamples []example,
	selectedHandlers []handler,
) error {
	args := []string{"-C", "examples", "build", "-o", bin + string(filepath.Separator)}
	for _, item := range selectedExamples {
		args = append(args, "./"+item.pkg)
	}
	for _, item := range selectedHandlers {
		args = append(args, "./"+item.pkg)
	}
	command := exec.CommandContext(ctx, "go", args...) //nolint:gosec // G204: the arguments are the runner's own table.
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("build the examples: %w", err)
	}
	return nil
}

// program returns the path of a built program, named after the last
// element of its package path.
func program(bin, pkg string) string {
	return filepath.Join(bin, filepath.Base(pkg))
}

// environment returns the environment a program runs in: ours without any
// AlsoAsked setting, plus the key and the webhook signing key.
func environment() []string {
	var env []string
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "ALSOASKED_") {
			env = append(env, entry)
		}
	}
	return append(env,
		"ALSOASKED_API_KEY="+sandboxKey,
		"ALSOASKED_WEBHOOK_SIGNING_KEY="+signingKey)
}

// runExample runs one example against its session and compares its output.
func runExample(
	ctx context.Context, mock *mockServer, bin string, item example, write bool,
) error {
	env := environment()
	var sessionID string
	if item.session {
		opened, err := mock.openSession(ctx,
			map[string]any{"example": item.name, "timeScale": timeScale})
		if err != nil {
			return err
		}
		sessionID = opened.ID
		env = append(env, "ALSOASKED_BASE_URL="+opened.BaseURL)
	}

	ctx, cancel := context.WithTimeout(ctx, exampleTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, program(bin, item.pkg)) //nolint:gosec // G204: a program the runner built.
	command.Env = env
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("%w\n%s%s", err, stdout.String(), stderr.String())
	}
	if sessionID != "" {
		if err := mock.checkVerdict(ctx, sessionID); err != nil {
			return err
		}
	}

	path := filepath.Join("examples", "expected", item.name+".txt")
	if write {
		return os.WriteFile(path, stdout.Bytes(), 0o600)
	}
	expected, err := os.ReadFile(path) //nolint:gosec // G304: a path built from the table above.
	if err != nil {
		return fmt.Errorf("read the expected output: %w", err)
	}
	if !bytes.Equal(expected, stdout.Bytes()) {
		return fmt.Errorf("the output differs from %s\n--- expected\n%s--- got\n%s",
			path, expected, stdout.Bytes())
	}
	return nil
}

// runHandler starts a handler on a loopback port and has the mock server
// deliver every kind of event to it.
func runHandler(
	ctx context.Context, mock *mockServer, bin string, item handler,
) error {
	port, err := freePort(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	command := exec.CommandContext(ctx, program(bin, item.pkg)) //nolint:gosec // G204: a program the runner built.
	command.Env = append(environment(), "PORT="+strconv.Itoa(port))
	command.Stderr = os.Stderr
	out, err := command.StdoutPipe()
	if err != nil {
		return fmt.Errorf("pipe the handler's output: %w", err)
	}
	if err = command.Start(); err != nil {
		return fmt.Errorf("start the handler: %w", err)
	}
	queued := collectQueued(out)
	exited := make(chan struct{})
	go func() {
		_ = command.Wait()
		close(exited)
	}()
	defer func() {
		cancel()
		<-exited
	}()

	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if waitErr := waitForPort(ctx, address, exited); waitErr != nil {
		return waitErr
	}
	failures := 0
	for _, delivery := range deliveries {
		status, deliverErr := mock.deliver(ctx, "http://"+address+"/webhooks/alsoasked", delivery.kind)
		switch {
		case deliverErr != nil:
			return deliverErr
		case delivery.accept(status):
			say("ok %s %s: %d", item.name, delivery.kind, status)
		default:
			failures++
			fmt.Fprintf(os.Stderr, "FAIL %s %s: answered %d\n", item.name, delivery.kind, status)
		}
	}
	// A search is printed after the answer is sent: give the last one time
	// to arrive, and an extra one (an event from the other environment
	// that the handler should have ignored) time to show.
	for range 40 {
		if queued.count() >= queuedDeliveries {
			break
		}
		pause(ctx, 50*time.Millisecond)
	}
	pause(ctx, 250*time.Millisecond)
	if got := queued.count(); got != queuedDeliveries {
		failures++
		fmt.Fprintf(os.Stderr, "FAIL %s: queued %d searches, want %d\n",
			item.name, got, queuedDeliveries)
	} else {
		say("ok %s queued %d searches", item.name, got)
	}
	if failures > 0 {
		return fmt.Errorf("%d checks of the handler failed", failures)
	}
	return nil
}

// queue holds the search IDs a handler printed.
type queue struct {
	mu  sync.Mutex
	ids []string
}

func (q *queue) count() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.ids)
}

// collectQueued reads a handler's standard output in the background and
// keeps the IDs of its "Queued search" lines.
func collectQueued(out io.Reader) *queue {
	collected := &queue{}
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			match := queuedLine.FindStringSubmatch(scanner.Text())
			if match == nil {
				continue
			}
			collected.mu.Lock()
			collected.ids = append(collected.ids, match[1])
			collected.mu.Unlock()
		}
	}()
	return collected
}

// freePort returns a loopback port nothing listens on.
func freePort(ctx context.Context) (int, error) {
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("find a free port: %w", err)
	}
	defer listener.Close()
	tcp, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("the listener has no TCP address")
	}
	return tcp.Port, nil
}

// waitForPort waits until something listens on address, or the handler
// exits.
func waitForPort(
	ctx context.Context, address string, exited <-chan struct{},
) error {
	for range 200 {
		select {
		case <-exited:
			return errors.New("the handler exited before it listened")
		default:
		}
		dialer := net.Dialer{Timeout: time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", address)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		pause(ctx, 50*time.Millisecond)
	}
	return fmt.Errorf("nothing listened on %s", address)
}

// mockServer is a running conformance mock server.
type mockServer struct {
	base    string
	client  *http.Client
	process *exec.Cmd
}

// session is the part of a mock session's description the runner reads.
type session struct {
	ID      string `json:"id"`
	BaseURL string `json:"baseUrl"` //nolint:tagliatelle // The mock server's own name.
}

// startMock starts the mock server on a free loopback port and returns once
// it has written its port.
func startMock(ctx context.Context, portFile string) (*mockServer, error) {
	process := exec.CommandContext(ctx, "python3", "-I", "-S", //nolint:gosec // G204: fixed arguments.
		"conformance/mock/server.py", "--port", "0", "--port-file", portFile)
	if err := process.Start(); err != nil {
		return nil, fmt.Errorf("start the mock server: %w", err)
	}
	for range 750 {
		data, err := os.ReadFile(portFile) //nolint:gosec // G304: the runner's own path.
		if port := strings.TrimSpace(string(data)); err == nil && port != "" {
			return &mockServer{
				base:    "http://127.0.0.1:" + port,
				client:  &http.Client{Timeout: 2 * time.Minute},
				process: process,
			}, nil
		}
		pause(ctx, 20*time.Millisecond)
	}
	_ = process.Process.Kill()
	return nil, errors.New("the mock server didn't write its port")
}

func (m *mockServer) stop() {
	_ = m.process.Process.Kill()
	_ = m.process.Wait()
}

// post sends a JSON body to a control route and decodes the JSON answer
// into result.
func (m *mockServer) post(ctx context.Context, path string, body, result any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode the request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, m.base+path, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("build the request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	return m.do(request, result)
}

func (m *mockServer) do(request *http.Request, result any) error {
	response, err := m.client.Do(request)
	if err != nil {
		return fmt.Errorf("%s %s: %w", request.Method, request.URL.Path, err)
	}
	defer response.Body.Close()
	if err = json.NewDecoder(response.Body).Decode(result); err != nil {
		return fmt.Errorf("decode the answer of %s: %w", request.URL.Path, err)
	}
	return nil
}

// openSession opens a mock session.
func (m *mockServer) openSession(ctx context.Context, body map[string]any) (session, error) {
	var opened session
	if err := m.post(ctx, "/_mock/sessions", body, &opened); err != nil {
		return session{}, err
	}
	if opened.ID == "" || opened.BaseURL == "" {
		return session{}, errors.New("the mock server opened no session")
	}
	return opened, nil
}

// checkVerdict fails when the mock server recorded a request that broke its
// rules.
func (m *mockServer) checkVerdict(ctx context.Context, id string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, m.base+"/_mock/sessions/"+id, http.NoBody)
	if err != nil {
		return fmt.Errorf("build the request: %w", err)
	}
	var verdict struct {
		Failures []string `json:"failures"`
	}
	if doErr := m.do(request, &verdict); doErr != nil {
		return doErr
	}
	if len(verdict.Failures) > 0 {
		return fmt.Errorf("the mock server's verdict: %s", strings.Join(verdict.Failures, "; "))
	}
	return nil
}

// deliver has the mock server sign and deliver a sandbox webhook of the
// given kind to url, and returns the status the handler answered with.
func (m *mockServer) deliver(ctx context.Context, url, kind string) (int, error) {
	var record struct {
		Status int `json:"status"`
	}
	body := map[string]any{
		"url": url, "signingKey": signingKey, "kind": kind, "environment": "sandbox",
	}
	if err := m.post(ctx, "/_mock/deliver", body, &record); err != nil {
		return 0, err
	}
	if record.Status == 0 {
		return 0, fmt.Errorf("the delivery record of %s has no status", kind)
	}
	return record.Status, nil
}
