// A webhook handler on chi: the same thin handler, on a chi router.

package main

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	signingKey := os.Getenv("ALSOASKED_WEBHOOK_SIGNING_KEY")
	port := os.Getenv("PORT")
	if port == "" {
		port = "3000"
	}

	// The searches this app started: only a version 1 webhook body needs them (see the handler).
	startedHere := func(string) bool { return false }
	// A buffered channel stands in for your job queue.
	jobs := make(chan string, 1000)
	go func() {
		for searchID := range jobs {
			fmt.Println("Queued search", searchID)
		}
	}()

	router := chi.NewRouter()
	router.Use(middleware.Recoverer)
	router.Post("/webhooks/alsoasked", webhookHandler(client, signingKey, startedHere, jobs))
	server := &http.Server{Addr: "127.0.0.1:" + port, Handler: router, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(server.ListenAndServe())
}

// snippet:start webhooks_chi helper.verifyWebhook.request

// webhookHandler verifies a delivery and queues its search ID on jobs. startedHere reports whether this app started
// a search.
func webhookHandler(
	client *alsoasked.Client, signingKey string, startedHere func(searchID string) bool, jobs chan<- string,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// chi sets no body limit (middleware.RequestSize is opt-in; don't add it ahead of this route): the SDK's own
		// applies, and VerifyWebhookRequest reads at most 1 GiB (WithMaxBodyBytes changes it).
		event, err := alsoasked.VerifyWebhookRequest(r, signingKey)
		if err != nil {
			w.WriteHeader(webhookErrorStatus(err))
			return
		}
		// One signing key signs live and sandbox: ignore the other environment's events. A version 1 body has no
		// environment, so accept it only for a search this app started.
		var ours bool
		if event.Environment == nil {
			ours = startedHere(event.Search.ID)
		} else {
			ours = *event.Environment == client.Environment()
		}
		if !ours {
			w.WriteHeader(http.StatusOK)
			return
		}
		// Queue the search ID, never the request, and answer at once. The job fetches the search and checks IsComplete.
		select {
		case jobs <- event.Search.ID:
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
}

// webhookErrorStatus answers a delivery VerifyWebhookRequest refused.
func webhookErrorStatus(err error) int {
	if _, ok := errors.AsType[*alsoasked.WebhookVerificationError](err); ok {
		return http.StatusUnauthorized
	}
	if _, ok := errors.AsType[*alsoasked.WebhookMalformedBodyError](err); ok {
		log.Printf("ignoring a malformed webhook body: %v", err)
		return http.StatusOK
	}
	if _, ok := errors.AsType[*alsoasked.WebhookBodyTooLargeError](err); ok {
		log.Printf("webhook body too large: %v", err)
		return http.StatusRequestEntityTooLarge
	}
	// Anything else is the body's read error, such as a client that hung up: answer 500, and the delivery is retried.
	log.Printf("webhook error: %v", err)
	return http.StatusInternalServerError
}

// snippet:end
