package alsoasked

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	resendAccountBody = `{"id":"6G8QgoK9ar0E1pB7Rl0LN5mxljdAvBWb","name":"N","email":"n@example.com","plan_type":"pro",` +
		`"credits":1,"web_credits":1,"api_credits":0,"credits_reset_at":"2027-01-01T00:00:00+00:00",` +
		`"registered_at":"2023-01-01T00:00:00+00:00"}`
	resendSearchBody = `{"id":"9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba","language":"en","region":"gb","status":"running",` +
		`"deleted":false,"depth":2,"cached":false,"created_at":"2026-12-01T12:00:00+00:00",` +
		`"updated_at":"2026-12-01T12:00:00+00:00","cached_at":null,"queries":null}`
)

// resendServer is a loopback HTTP/1.1 server that keeps its first connection
// alive, then kills it after reading the next request, as a server or a load
// balancer closing an idle connection at the wrong moment does.
type resendServer struct {
	listener net.Listener
	mu       sync.Mutex
	posts    []resendPost
	conns    int
}

// resendPost is a POST /search the server read.
type resendPost struct {
	body, key string
	conn      int
}

// startResendServer listens on a loopback port and serves until the test ends.
func startResendServer(t *testing.T) *resendServer {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &resendServer{listener: listener}
	t.Cleanup(func() { _ = listener.Close() })
	go server.accept()
	return server
}

func (s *resendServer) accept() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns++
		number := s.conns
		s.mu.Unlock()
		go s.serve(conn, number)
	}
}

// serve answers the requests of one connection. Connection 1 answers GET
// /account and then reads the first POST and closes without a reply; later
// connections answer everything.
func (s *resendServer) serve(conn net.Conn, number int) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	for {
		req, err := http.ReadRequest(reader)
		if err != nil {
			return
		}
		body, _ := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if req.Method == http.MethodPost {
			s.mu.Lock()
			s.posts = append(s.posts, resendPost{body: string(body), key: req.Header.Get("Idempotency-Key"), conn: number})
			s.mu.Unlock()
			if number == 1 {
				return
			}
		}
		payload := resendAccountBody
		if req.Method == http.MethodPost {
			payload = resendSearchBody
		}
		response := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: " +
			strconv.Itoa(len(payload)) + "\r\n\r\n" + payload
		if _, err := io.WriteString(conn, response); err != nil {
			return
		}
	}
}

// TestGoResendsAKeyedPostOnceOnADeadKeepAliveConnection is the Go-only test of
// net/http's resend: it may resend a keyed POST by itself, once,
// when a reused keep-alive connection dies before the first response byte,
// with the identical body and key. It isn't an SDK attempt, so the SDK sees
// one attempt and the mock-server runs, whose server closes every
// connection, never see a resend.
func TestGoResendsAKeyedPostOnceOnADeadKeepAliveConnection(t *testing.T) {
	t.Parallel()
	server := startResendServer(t)
	var attempts atomic.Int32
	set := realSeams()
	set.onAttempt = func(*http.Request, time.Duration) { attempts.Add(1) }
	// A transport of its own keeps the shared default transport's idle pool
	// from evicting the connection this test reuses.
	client, err := NewClient(sandboxKey,
		WithBaseURL("http://"+server.listener.Addr().String()+"/v1.1"),
		WithHTTPClient(&http.Client{Transport: &http.Transport{}}), withSeams(set))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	if _, err = client.GetAccount(ctx); err != nil {
		t.Fatal(err)
	}
	before := attempts.Load()
	search, err := client.StartSearch(ctx, []string{"broad beans"}, &SearchOptions{IdempotencyKey: "resend-key-1"})
	if err != nil {
		t.Fatalf("the resend should have hidden the dead connection: %v", err)
	}
	if search.ID == "" {
		t.Error("the search has no ID")
	}
	if got := attempts.Load() - before; got != 1 {
		t.Errorf("the SDK made %d attempts for the POST, want 1: net/http's resend isn't an SDK attempt", got)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.posts) != 2 {
		t.Fatalf("the server read %d POSTs, want the request and one resend: %+v", len(server.posts), server.posts)
	}
	first, second := server.posts[0], server.posts[1]
	if first.conn != 1 || second.conn == 1 {
		t.Errorf("the POSTs came on connections %d and %d, want the dead one and a new one", first.conn, second.conn)
	}
	if first.body != second.body || first.key != "resend-key-1" || second.key != "resend-key-1" {
		t.Errorf("the resend changed the request: %+v then %+v", first, second)
	}
}
