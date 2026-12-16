package alsoasked

import (
	"bytes"
	"compress/gzip"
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

// TestDecodeContentEncodingDecodesConcatenatedGzipAndIgnoresTrailingBytes
// checks the gzip rules: two concatenated members decode as one body, bytes
// after a complete member are ignored, a cut member still fails, and an
// encoding the SDK doesn't decode is left for UnexpectedResponseError.
func TestDecodeContentEncodingDecodesConcatenatedGzipAndIgnoresTrailingBytes(t *testing.T) {
	t.Parallel()
	plain := []byte(accountBody)
	member := gzipMember(t, plain)
	half := len(plain) / 2
	concatenated := append(gzipMember(t, plain[:half]), gzipMember(t, plain[half:])...)
	cases := map[string][]byte{
		"one member":              member,
		"concatenated":            concatenated,
		"trailing zeros":          append(append([]byte(nil), member...), 0, 0, 0),
		"trailing garbage":        append(append([]byte(nil), member...), []byte("not another member")...),
		"trailing lone 0x1f":      append(append([]byte(nil), member...), 0x1f),
		"trailing 0x1f not magic": append(append([]byte(nil), member...), 0x1f, 0x00),
	}
	for name, compressed := range cases {
		header := http.Header{"Content-Encoding": {"gzip"}}
		got, err := decodeContentEncoding(compressed, header)
		if err != nil || !bytes.Equal(got, plain) || header.Get("Content-Encoding") != "" {
			t.Errorf("%s: err = %v, header = %v, %d bytes", name, err, header, len(got))
		}
	}
	for name, compressed := range map[string][]byte{
		"half member":             member[:len(member)/2],
		"lone magic byte":         []byte{0x1f},
		"truncated second member": append(append([]byte(nil), member...), gzipMember(t, []byte("second"))[:5]...),
		"corrupt second member":   append(append([]byte(nil), member...), append(gzipMember(t, []byte("second"))[:len(gzipMember(t, []byte("second")))-12], []byte("corrupt")...)...),
	} {
		header := http.Header{"Content-Encoding": {"gzip"}}
		if _, err := decodeContentEncoding(compressed, header); err == nil {
			t.Errorf("%s decoded", name)
		}
		if header.Get("Content-Encoding") != "gzip" {
			t.Errorf("%s: a failed decode removed the header: %v", name, header)
		}
	}
	unknown := http.Header{"Content-Encoding": {"br"}}
	if got, err := decodeContentEncoding(plain, unknown); err != nil || !bytes.Equal(got, plain) ||
		unknown.Get("Content-Encoding") != "br" {
		t.Errorf("unknown encoding: %q, %v, %v", got, err, unknown)
	}
}

// TestTheDefaultClientDecodesGzipConcatenatedAndTrailingBodies checks the
// default client on the wire: it asks for gzip and decodes both a concatenated
// stream and a member with trailing bytes.
func TestTheDefaultClientDecodesGzipConcatenatedAndTrailingBodies(t *testing.T) {
	t.Parallel()
	plain := []byte(accountBody)
	member := gzipMember(t, plain)
	half := len(plain) / 2
	concatenated := append(gzipMember(t, plain[:half]), gzipMember(t, plain[half:])...)
	for name, body := range map[string][]byte{
		"concatenated":   concatenated,
		"trailing bytes": append(append([]byte(nil), member...), 0, 0, 0),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var encoding string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				encoding = r.Header.Get("Accept-Encoding")
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Encoding", "gzip")
				_, _ = w.Write(body)
			}))
			t.Cleanup(server.Close)
			account, err := newLoopbackClient(t, server).GetAccount(t.Context())
			if err != nil || account.ID != "6G8QgoK9ar0E1pB7Rl0LN5mxljdAvBWb" {
				t.Fatalf("account = %+v, err = %v", account, err)
			}
			if encoding != "gzip" {
				t.Errorf("Accept-Encoding = %q", encoding)
			}
		})
	}
}

// TestEmptyGzipBodyDecodesAsEmpty checks that an empty body labelled gzip is
// not a decode failure, and that a successful DELETE 204 carrying that header
// and no body succeeds.
func TestEmptyGzipBodyDecodesAsEmpty(t *testing.T) {
	t.Parallel()
	header := http.Header{"Content-Encoding": {"gzip"}}
	got, err := decodeContentEncoding(nil, header)
	if err != nil || len(got) != 0 || header.Get("Content-Encoding") != "" {
		t.Errorf("empty gzip body = %q, %v, header %v", got, err, header)
	}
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
