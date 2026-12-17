package main

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	alsoasked "github.com/AlsoAsked/also-asked-go"

	"github.com/AlsoAsked/also-asked-go/examples/internal/webhooktest"
)

func TestWebhookHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	webhooktest.Run(t, func(client *alsoasked.Client, jobs chan<- string) http.Handler {
		router := gin.New()
		router.POST(webhooktest.Path, webhookHandler(client, webhooktest.SigningKey, jobs))
		return router
	})
}
