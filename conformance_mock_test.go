package alsoasked_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// lookupEnv reads an environment variable of the runner (ALSOASKED_PASSES
// and the like), never the API key. It is the one place the tests read the
// environment.
func lookupEnv(name string) string {
	return os.Getenv(name) //nolint:forbidigo // The runner's own settings; the SDK reads ALSOASKED_API_KEY only in env.go.
}

// pause waits in real time.
func pause(d time.Duration) {
	timer := time.NewTimer(d)
	<-timer.C
}

// sessionServer is what a socket-pass run needs of the server that answers
// its scenario: the mock server, or the httptest server of the extra pass.
type sessionServer interface {
	createSession(scenario, caseName string, timeScale float64) (jsonObject, error)
	verdict(id string) (jsonObject, error)
	forget(id string)
	connects(reset bool) ([]any, error)
}

// requestTracer is a server that can hand over the raw request trace of one
// of its sessions, which the Go httptest host records.
type requestTracer interface {
	requests(id string) []any
}

// mockServer is the conformance repository's mock server, started once per
// test process on a loopback port.
type mockServer struct {
	cmd    *exec.Cmd
	dir    string
	base   string
	client *http.Client
	stderr *bytes.Buffer
}

// newControlClient is the HTTP client of the control routes; it never uses
// a proxy.
func newControlClient() *http.Client {
	return &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{}}
}

// startMockServer starts mock/server.py with the Python of
// ALSOASKED_MOCK_PYTHON or python3, on a free loopback port.
func startMockServer() (*mockServer, error) {
	python := pythonBinary()
	if err := os.MkdirAll(".cache", 0o750); err != nil {
		return nil, fmt.Errorf("create .cache: %w", err)
	}
	dir, err := os.MkdirTemp(".cache", "mock-")
	if err != nil {
		return nil, fmt.Errorf("create the mock server's directory: %w", err)
	}
	portFile := filepath.Join(dir, "port")
	server := &mockServer{dir: dir, stderr: &bytes.Buffer{}}
	// -I -S keeps the server to the standard library, as CI runs it.
	server.cmd = exec.CommandContext(context.Background(), python, "-I", "-S", //nolint:gosec // The Python of the runner's settings.
		filepath.Join(conformanceDir, "mock", "server.py"), "--port", "0", "--port-file", portFile)
	server.cmd.Stderr = server.stderr
	if err := server.cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("start the mock server with %s: %w", python, err)
	}
	exited := make(chan error, 1)
	go func() { exited <- server.cmd.Wait() }()
	for range 750 {
		if data, readErr := os.ReadFile(portFile); readErr == nil && strings.TrimSpace(string(data)) != "" { //nolint:gosec // The server's own port file.
			server.base = "http://127.0.0.1:" + strings.TrimSpace(string(data))
			server.client = newControlClient()
			return server, nil
		}
		select {
		case exitErr := <-exited:
			_ = os.RemoveAll(dir)
			status := "exit status 0"
			if exitErr != nil {
				status = exitErr.Error()
			}
			return nil, fmt.Errorf("the mock server exited before it listened (%s): %s", status, server.stderr.String())
		default:
			pause(20 * time.Millisecond)
		}
	}
	server.stop()
	return nil, errors.New("the mock server didn't write its port")
}

// pythonBinary is the Python the runner's tools use: ALSOASKED_MOCK_PYTHON,
// or python3.
func pythonBinary() string {
	if python := lookupEnv("ALSOASKED_MOCK_PYTHON"); python != "" {
		return python
	}
	return "python3"
}

// stop kills the server and removes its directory.
func (m *mockServer) stop() {
	if m == nil {
		return
	}
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
	}
	if m.client != nil {
		m.client.CloseIdleConnections()
	}
	_ = os.RemoveAll(m.dir)
}

// request calls a control route and decodes its JSON answer.
func (m *mockServer) request(method, path string, body any) (jsonObject, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode the control request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, m.base+path, reader)
	if err != nil {
		return nil, fmt.Errorf("build the control request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("read the answer of %s: %w", path, err)
	}
	decoded, err := decodeJSON(data)
	if err != nil {
		return nil, fmt.Errorf("%s %s answered %d: %w", method, path, response.StatusCode, err)
	}
	return asObject(decoded), nil
}

// createSession opens a session for a scenario and a case; timeScale scales
// the server's real sleeps.
func (m *mockServer) createSession(scenario, caseName string, timeScale float64) (jsonObject, error) {
	body := jsonObject{"scenario": scenario, "case": nil, "timeScale": timeScale}
	if caseName != "" {
		body["case"] = caseName
	}
	session, err := m.request(http.MethodPost, "/_mock/sessions", body)
	if err != nil {
		return nil, err
	}
	if asString(session["id"]) == "" {
		return nil, fmt.Errorf("the mock server refused the session: %s", show(session))
	}
	return session, nil
}

// verdict is the server's verdict on a session.
func (m *mockServer) verdict(id string) (jsonObject, error) {
	return m.request(http.MethodGet, "/_mock/sessions/"+id, nil)
}

// forget deletes a session.
func (m *mockServer) forget(id string) {
	_, _ = m.request(http.MethodDelete, "/_mock/sessions/"+id, nil)
}

// connects lists the CONNECT lines the proxy case recorded, and clears them
// first when asked.
func (m *mockServer) connects(reset bool) ([]any, error) {
	method := http.MethodGet
	if reset {
		method = http.MethodDelete
	}
	answer, err := m.request(method, "/_mock/connects", nil)
	if err != nil {
		return nil, err
	}
	return asList(answer["connects"]), nil
}
