package main

import (
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	signingKey := os.Getenv("ALSOASKED_WEBHOOK_SIGNING_KEY")
	jobs := make(chan string, 1000)
	go func() {
		for searchID := range jobs {
			log.Printf("search %s changed", searchID)
		}
	}()
	http.HandleFunc("POST /webhooks/alsoasked", webhookHandler(client, signingKey, jobs))
	server := &http.Server{Addr: "127.0.0.1:3000", ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(server.ListenAndServe())
}

// snippet:start webhooks_nethttp helper.verifyWebhook.request

// webhookHandler verifies a delivery and queues its search ID on jobs.
func webhookHandler(client *alsoasked.Client, signingKey string, jobs chan<- string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// net/http sets no body limit; VerifyWebhookRequest reads at most 1 GiB (WithMaxBodyBytes changes it).
		event, err := alsoasked.VerifyWebhookRequest(r, signingKey)
		if err != nil {
			w.WriteHeader(webhookErrorStatus(err))
			return
		}
		// One signing key signs live and sandbox: ignore the other environment's events. A v1 body has no
		// environment; accept it only for a search ID this app made.
		if event.Environment != nil && *event.Environment != client.Environment() {
			w.WriteHeader(http.StatusOK)
			return
		}
		// Queue the search ID and answer at once; the job deduplicates on event.EventID.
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
	log.Printf("webhook error: %v", err)
	return http.StatusInternalServerError
}

// snippet:end
