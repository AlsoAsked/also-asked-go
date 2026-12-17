// A webhook handler on gin: verify the delivery on c.Request, queue the search ID and answer at once.

package main

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"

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

	// A buffered channel stands in for your job queue.
	jobs := make(chan string, 1000)
	go func() {
		for searchID := range jobs {
			fmt.Println("Queued search", searchID)
		}
	}()

	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery())
	router.POST("/webhooks/alsoasked", webhookHandler(client, signingKey, jobs))
	server := &http.Server{Addr: "127.0.0.1:" + port, Handler: router, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(server.ListenAndServe())
}

// snippet:start webhooks_gin helper.verifyWebhook.request

// webhookHandler verifies a delivery and queues its search ID on jobs.
func webhookHandler(
	client *alsoasked.Client, signingKey string, jobs chan<- string,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		// gin sets no body limit on c.Request.Body (MaxMultipartMemory only sizes multipart forms). Large searches can
		// be hundreds of MB, so raise the SDK's 32 MiB default cap. Don't bind the body first: it must reach
		// VerifyWebhookRequest unread.
		event, err := alsoasked.VerifyWebhookRequest(c.Request, signingKey, alsoasked.WithMaxBodyBytes(1<<30))
		if err != nil {
			c.Status(webhookErrorStatus(err))
			return
		}
		// One signing key signs live and sandbox: ignore the other environment's events, and any with no
		// environment.
		if event.Environment == nil || *event.Environment != client.Environment() {
			c.Status(http.StatusOK)
			return
		}
		// Queue the search ID, never the request, and answer at once. The job fetches the search and checks IsComplete.
		select {
		case jobs <- event.Search.ID:
			c.Status(http.StatusOK)
		default:
			c.Status(http.StatusServiceUnavailable)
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
