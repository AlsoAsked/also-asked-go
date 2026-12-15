package main

import (
	"net/http"
	"testing"

	alsoasked "github.com/AlsoAsked/also-asked-go"

	"github.com/AlsoAsked/also-asked-go/examples/internal/webhooktest"
)

func TestWebhookHandler(t *testing.T) {
	t.Parallel()
	webhooktest.Run(t, func(client *alsoasked.Client, startedHere func(string) bool, jobs chan<- string) http.Handler {
		mux := http.NewServeMux()
		mux.HandleFunc("POST "+webhooktest.Path, webhookHandler(client, webhooktest.SigningKey, startedHere, jobs))
		return mux
	})
}
