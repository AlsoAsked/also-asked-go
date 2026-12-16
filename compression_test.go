package alsoasked

import (
	"bytes"
	"compress/gzip"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
)

// gzipMember returns plain compressed as one gzip member.
func gzipMember(t *testing.T, plain []byte) []byte {
	t.Helper()
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

// TestTheSDKDoesNotSetAcceptEncoding checks that the SDK leaves compression to
// the HTTP stack: no Accept-Encoding header is set on the request it builds.
func TestTheSDKDoesNotSetAcceptEncoding(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, accountBody)}}
		if _, err := newUnitClient(t, stack).GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		if encoding := stack.seen()[0].header.Get("Accept-Encoding"); encoding != "" {
			t.Errorf("Accept-Encoding = %q", encoding)
		}
	})
}

// TestAnInjectedDefaultClientDecodesGzip checks that an injected client whose
// transport supports gzip still gets the body decoded by net/http.
func TestAnInjectedDefaultClientDecodesGzip(t *testing.T) {
	t.Parallel()
	var encoding string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encoding = r.Header.Get("Accept-Encoding")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(gzipMember(t, []byte(accountBody)))
	}))
	t.Cleanup(server.Close)
	account, err := newLoopbackClient(t, server, WithHTTPClient(&http.Client{})).GetAccount(t.Context())
	if err != nil || account.ID != "6G8QgoK9ar0E1pB7Rl0LN5mxljdAvBWb" {
		t.Fatalf("account = %+v, err = %v", account, err)
	}
	if encoding != "gzip" {
		t.Errorf("Accept-Encoding = %q", encoding)
	}
}

// TestAnInjectedClientsCompressionSettingIsRespected checks that the SDK
// neither sets Accept-Encoding nor overrides an injected transport's
// DisableCompression: with decoding off, the gzip body stays undecoded and is
// an UnexpectedResponseError.
func TestAnInjectedClientsCompressionSettingIsRespected(t *testing.T) {
	t.Parallel()
	var encoding string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encoding = r.Header.Get("Accept-Encoding")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(gzipMember(t, []byte(accountBody)))
	}))
	t.Cleanup(server.Close)
	injected := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	_, err := newLoopbackClient(t, server, WithHTTPClient(injected)).GetAccount(t.Context())
	if _, ok := errors.AsType[*UnexpectedResponseError](err); !ok {
		t.Errorf("err = %v", err)
	}
	if encoding != "" {
		t.Errorf("Accept-Encoding = %q", encoding)
	}
}

// TestEmptyBodyWithContentEncodingSucceeds checks that a successful DELETE
// with an empty body labelled gzip isn't decompressed, failed or retried.
func TestEmptyBodyWithContentEncodingSucceeds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{{
			status: http.StatusNoContent, header: http.Header{"Content-Encoding": {"gzip"}, "X-Request-Id": {"req_204"}},
		}}}
		meta, err := newUnitClient(t, stack).DeleteSearch(t.Context(), "abc")
		if err != nil || meta == nil || meta.RequestID != "req_204" || len(stack.seen()) != 1 {
			t.Errorf("meta = %+v, err = %v, %d requests", meta, err, len(stack.seen()))
		}
	})
}
