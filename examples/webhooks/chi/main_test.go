package main

import (
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"

	alsoasked "github.com/AlsoAsked/also-asked-go"

	"github.com/AlsoAsked/also-asked-go/examples/internal/webhooktest"
)

func TestWebhookHandler(t *testing.T) {
	webhooktest.Run(t, func(client *alsoasked.Client, startedHere func(string) bool, jobs chan<- string) http.Handler {
		router := chi.NewRouter()
		router.Post(webhooktest.Path, webhookHandler(client, webhooktest.SigningKey, startedHere, jobs))
		return router
	})
}
