// A pool of goroutines reading jobs that carry their idempotency key, so a rerun can't charge twice.

// snippet:start queue_job op.performSearch helper.newIdempotencyKey
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// searchJob is what your queue stores: the terms and the key, created when the job is enqueued.
type searchJob struct {
	Terms          []string
	IdempotencyKey string
}

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	// Stop the workers on Ctrl-C or SIGTERM; a call in flight ends with its context.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	jobs := make(chan searchJob, 100)
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			for queued := range jobs {
				if err := run(ctx, client, queued); err != nil {
					log.Printf("search failed; run the job again with the same key %s: %v", queued.IdempotencyKey, err)
				}
			}
		})
	}

	// Create the key once, when the job is enqueued, and store it with the job.
	jobs <- searchJob{Terms: []string{"When to plant out broad beans?"}, IdempotencyKey: client.NewIdempotencyKey()}
	close(jobs)
	workers.Wait()
}

// run performs the job's search. A redelivered or retried job passes the same key, so the search is replayed, not
// repeated.
func run(ctx context.Context, client *alsoasked.Client, queued searchJob) error {
	search, err := client.PerformSearch(ctx, queued.Terms, &alsoasked.SearchOptions{IdempotencyKey: queued.IdempotencyKey})
	if err != nil {
		return err
	}
	status := "unknown"
	if search.Status != nil {
		status = string(*search.Status)
	}
	fmt.Printf("%s: %s\n", search.ID, status)
	return nil
}

// snippet:end
