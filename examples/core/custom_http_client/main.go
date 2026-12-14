// Inject your own HTTP client, here one that counts requests; the SDK still turns redirects off and sets the time limits.

// snippet:start custom_http_client option.httpClient
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"sync/atomic"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// countingTransport counts the requests that pass through it. Any http.RoundTripper works, for example the
// transport of your own proxy setup.
type countingTransport struct {
	next     http.RoundTripper
	requests atomic.Int64
}

// RoundTrip counts the request, then sends it on.
func (t *countingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	t.requests.Add(1)
	return t.next.RoundTrip(request)
}

func main() {
	transport := &countingTransport{next: http.DefaultTransport}
	// The SDK never follows a redirect, whatever this client's CheckRedirect says, and it sets the time limits
	// itself, so leave Timeout at zero.
	client, err := alsoasked.NewClientFromEnv(alsoasked.WithHTTPClient(&http.Client{Transport: transport}))
	if err != nil {
		log.Fatal(err)
	}
	account, err := client.GetAccount(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Credits: %d after %d request\n", account.Credits, transport.requests.Load())
}

// snippet:end
