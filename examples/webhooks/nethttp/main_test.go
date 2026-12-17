package main

import (
	"net/http"
	"testing"

	alsoasked "github.com/AlsoAsked/also-asked-go"

	"github.com/AlsoAsked/also-asked-go/examples/internal/webhooktest"
)

func TestWebhookHandler(t *testing.T) {
	t.Parallel()
	webhooktest.Run(t, func(client *alsoasked.Client, jobs chan<- string) http.Handler {
		mux := http.NewServeMux()
		mux.HandleFunc("POST "+webhooktest.Path, webhookHandler(client, webhooktest.SigningKey, jobs))
		return mux
	})
}
