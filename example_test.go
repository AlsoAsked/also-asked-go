package alsoasked_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

const (
	searchID        = "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba"
	deletedSearchID = "5S8YdxC3vq9M5zF1Vb4Xh3zylpfZgIba"
	signingKey      = "a-test-signing-key"

	accountJSON = `{"id":"6G8QgoK9ar0E1pB7Rl0LN5mxljdAvBWb","name":"Example","email":"example@example.com",` +
		`"plan_type":"pro","credits":110,"web_credits":100,"api_credits":10,` +
		`"credits_reset_at":"2023-02-01T00:00:00+00:00","registered_at":"2023-01-01T00:00:00+00:00"}`

	// searchPrefix and searchSuffix wrap the status and the queries of a search.
	searchPrefix = `{"id":"` + searchID + `","language":"en","region":"gb","latitude":null,"longitude":null,`
	searchSuffix = `,"deleted":false,"depth":2,"cached":false,"created_at":"2023-01-01T00:00:00+00:00",` +
		`"updated_at":"2023-01-01T00:00:10+00:00","cached_at":null`

	completeSearchJSON = searchPrefix + `"status":"success"` + searchSuffix + `,"queries":[` +
		`{"term":"When to plant out broad beans?","status":"success","language_fallback":false,` +
		`"region_fallback":false,"results":[{"question":"When to plant out broad beans?","position":[1],` +
		`"answer_excerpt":null,"answer_href":null,"answer_page_title":null,"ai_overview":false,` +
		`"ai_overview_hrefs":[],"ai_overview_page_titles":[],"results":[{"question":"When can I transplant broad beans?",` +
		`"position":[1,1],"answer_excerpt":null,"answer_href":null,"answer_page_title":null,"ai_overview":false,` +
		`"ai_overview_hrefs":[],"ai_overview_page_titles":[],"results":[]}]}]}]}`
	pendingSearchJSON = searchPrefix + `"status":"pending"` + searchSuffix + `,"queries":null}`

	deletedSearchJSON = `{"id":"` + deletedSearchID + `","language":null,"region":null,"latitude":null,` +
		`"longitude":null,"status":null,"deleted":true,"depth":null,"cached":null,` +
		`"created_at":"2023-01-10T15:00:00+00:00","updated_at":"2023-01-10T15:05:00+00:00","cached_at":null,` +
		`"queries":[]}`

	searchListJSON = `{"results":[` +
		`{"id":"` + deletedSearchID + `","language":null,"region":null,"latitude":null,"longitude":null,` +
		`"status":null,"deleted":true,"depth":null,"cached":null,"created_at":"2023-01-10T15:00:00+00:00",` +
		`"updated_at":"2023-01-10T15:05:00+00:00","cached_at":null,"terms":null},` +
		`{"id":"7T1aKjx9Vb8YX2tksUeQwTPn6N0ku2E6","language":"en","region":"gb","latitude":null,"longitude":null,` +
		`"status":"success","deleted":false,"depth":2,"cached":true,"created_at":"2023-01-05T10:30:00+00:00",` +
		`"updated_at":"2023-01-05T10:32:00+00:00","cached_at":null,"terms":["What are the best pasta recipes?"]}],` +
		`"total":32,"page":1}`
)

// exampleServer is a server that answers like the API with fixed bodies, so
// the examples run without a network.
var exampleServer = sync.OnceValue(func() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(serveExampleAPI))
})

func serveExampleAPI(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Type", "application/json")
	header.Set("X-Request-ID", "req_00000000000000000000000000000001")
	header.Set("X-Alsoasked-Credits", "110")
	header.Set("X-Ratelimit-Limit", "200")
	header.Set("X-Ratelimit-Remaining", "199")
	header.Set("X-Ratelimit-Reset", "1796126700")

	path := strings.TrimPrefix(r.URL.Path, "/v1.1")
	switch {
	case r.Method == http.MethodGet && path == "/account":
		fmt.Fprint(w, accountJSON)
	case r.Method == http.MethodPost && path == "/search":
		var request struct {
			Async bool `json:"async"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		if request.Async {
			fmt.Fprint(w, pendingSearchJSON)
		} else {
			fmt.Fprint(w, completeSearchJSON)
		}
	case r.Method == http.MethodGet && path == "/search":
		fmt.Fprint(w, searchListJSON)
	case r.Method == http.MethodGet && path == "/search/"+deletedSearchID:
		fmt.Fprint(w, deletedSearchJSON)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/search/"):
		fmt.Fprint(w, completeSearchJSON)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/search/"):
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

// newExampleClient returns a client for the example server. A real program
// uses NewClientFromEnv, which reads ALSOASKED_API_KEY.
func newExampleClient() *alsoasked.Client {
	client, err := alsoasked.NewClient("aa-sandbox-example",
		alsoasked.WithBaseURL(exampleServer().URL+"/v1.1"))
	if err != nil {
		panic(err)
	}
	return client
}

// ExampleClient_GetAccount reads the plan and the credits of the account.
func ExampleClient_GetAccount() {
	// Built as in the README, but pointed at a local test server.
	client := newExampleClient()

	account, err := client.GetAccount(context.Background())
	if err != nil {
		panic(err)
	}
	fmt.Println(account.PlanType, account.Credits)
	// Output: pro 110
}

// ExampleClient_ListSearches reads one page of the search history.
func ExampleClient_ListSearches() {
	// Built as in the README, but pointed at a local test server.
	client := newExampleClient()

	page, err := client.ListSearches(context.Background(), 1, 2)
	if err != nil {
		panic(err)
	}
	for index := range page.Results {
		summary := &page.Results[index]
		if summary.IsDeleted() {
			fmt.Printf("%s: deleted\n", summary.ID)
		} else {
			status := "unknown"
			if summary.Status != nil {
				status = string(*summary.Status)
			}
			fmt.Printf("%s: %s\n", summary.ID, status)
		}
	}
	fmt.Printf("Page %d of %d searches\n", page.Page, page.Total)
	// Output:
	// 5S8YdxC3vq9M5zF1Vb4Xh3zylpfZgIba: deleted
	// 7T1aKjx9Vb8YX2tksUeQwTPn6N0ku2E6: success
	// Page 1 of 32 searches
}

// ExampleClient_GetSearch gets a search and prints every question.
func ExampleClient_GetSearch() {
	// Built as in the README, but pointed at a local test server.
	client := newExampleClient()

	search, err := client.GetSearch(context.Background(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")
	if err != nil {
		panic(err)
	}
	status := "unknown"
	if search.Status != nil {
		status = string(*search.Status)
	}
	fmt.Println(search.ID, status)
	for result := range search.ResultsDepthFirst() {
		fmt.Println(result.Question)
	}
	// Output:
	// 9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba success
	// When to plant out broad beans?
	// When can I transplant broad beans?
}

// ExampleClient_DeleteSearch deletes a search from the search history.
func ExampleClient_DeleteSearch() {
	// Built as in the README, but pointed at a local test server.
	client := newExampleClient()

	meta, err := client.DeleteSearch(context.Background(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")
	if err != nil {
		panic(err)
	}
	fmt.Println("Deleted; request ID", meta.RequestID)
	// Output: Deleted; request ID req_00000000000000000000000000000001
}

// ExampleClient_PerformSearch performs a search with options and waits for
// it.
func ExampleClient_PerformSearch() {
	// Built as in the README, but pointed at a local test server.
	client := newExampleClient()

	search, err := client.PerformSearch(
		context.Background(),
		[]string{"When to plant out broad beans?"},
		&alsoasked.SearchOptions{Language: alsoasked.LanguageEn, Region: alsoasked.RegionGB, Depth: new(2)},
	)
	if err != nil {
		panic(err)
	}
	for _, query := range search.Queries {
		fmt.Printf("%s: %s\n", query.Term, query.Status)
	}
	// Output: When to plant out broad beans?: success
}

// ExampleClient_StartSearch starts a search and returns before it is
// complete.
func ExampleClient_StartSearch() {
	// Built as in the README, but pointed at a local test server.
	client := newExampleClient()

	search, err := client.StartSearch(context.Background(), []string{"When to plant out broad beans?"}, nil)
	if err != nil {
		panic(err)
	}
	status := "unknown"
	if search.Status != nil {
		status = string(*search.Status)
	}
	fmt.Println(search.ID, status, search.IsComplete())
	// Output: 9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba pending false
}

// ExampleClient_WaitForSearch waits for a search that was started earlier.
func ExampleClient_WaitForSearch() {
	// Built as in the README, but pointed at a local test server.
	client := newExampleClient()
	ctx := context.Background()

	pending, err := client.StartSearch(ctx, []string{"When to plant out broad beans?"}, nil)
	if err != nil {
		panic(err)
	}
	search, err := client.WaitForSearch(ctx, pending.ID, alsoasked.WithWaitTimeout(2*time.Minute))
	if err != nil {
		panic(err)
	}
	status := "unknown"
	if search.Status != nil {
		status = string(*search.Status)
	}
	fmt.Println(search.ID, status)
	// Output: 9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba success
}

// ExampleClient_IterateSearches loops over the whole search history.
func ExampleClient_IterateSearches() {
	// Built as in the README, but pointed at a local test server.
	client := newExampleClient()

	for summary, err := range client.IterateSearches(context.Background(), 1, 100) {
		if err != nil {
			panic(err)
		}
		fmt.Println(summary.ID)
	}
	// Output:
	// 5S8YdxC3vq9M5zF1Vb4Xh3zylpfZgIba
	// 7T1aKjx9Vb8YX2tksUeQwTPn6N0ku2E6
}

// ExampleClient_NewIdempotencyKey creates a key before the call and passes it
// to the search.
func ExampleClient_NewIdempotencyKey() {
	// Built as in the README, but pointed at a local test server.
	client := newExampleClient()

	// Create the key once, store it with the job, and pass it every time the job runs.
	key := client.NewIdempotencyKey()
	search, err := client.PerformSearch(
		context.Background(),
		[]string{"When to plant out broad beans?"},
		&alsoasked.SearchOptions{IdempotencyKey: key},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(key), search.ID)
	// Output: 36 9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba
}

// ExampleVerifyWebhook verifies a signed body and reads its event.
func ExampleVerifyWebhook() {
	body := alsoaskedtest.SampleWebhookBody()
	headers := alsoaskedtest.SignWebhookForTesting(body, signingKey, time.Now())

	event, err := alsoasked.VerifyWebhook(body, headers, signingKey)
	if err != nil {
		panic(err)
	}
	fmt.Println(*event.EventID, event.Search.ID)
	// Output: k3N8y7xBDvJMlXgy19pzKr14jGZamoQg k3N8y7xBDvJMlXgY6JpzKr14jGZamoQg
}

// ExampleVerifyWebhookRequest verifies the request a handler receives.
func ExampleVerifyWebhookRequest() {
	body := alsoaskedtest.SampleWebhookBody()
	request, err := http.NewRequestWithContext(
		context.Background(), http.MethodPost, "/webhooks/alsoasked", bytes.NewReader(body),
	)
	if err != nil {
		panic(err)
	}
	request.Header = alsoaskedtest.SignWebhookForTesting(body, signingKey, time.Now())

	event, err := alsoasked.VerifyWebhookRequest(request, signingKey)
	if err != nil {
		panic(err)
	}
	fmt.Println(event.Format, *event.Type, event.Search.ID)
	// Output: v1.1 search_succeeded k3N8y7xBDvJMlXgY6JpzKr14jGZamoQg
}

// ExampleSearch_IsComplete tells a running search from a finished one.
func ExampleSearch_IsComplete() {
	running := alsoasked.Search{Status: new(alsoasked.SearchStatusRunning)}
	succeeded := alsoasked.Search{Status: new(alsoasked.SearchStatusSuccess)}
	fmt.Println(running.IsComplete(), succeeded.IsComplete())
	// Output: false true
}

// ExampleSearch_IsDeleted gets a search that was deleted.
func ExampleSearch_IsDeleted() {
	// Built as in the README, but pointed at a local test server.
	client := newExampleClient()

	search, err := client.GetSearch(context.Background(), "5S8YdxC3vq9M5zF1Vb4Xh3zylpfZgIba")
	if err != nil {
		panic(err)
	}
	fmt.Println(search.IsDeleted())
	// Output: true
}

// ExampleSearchSummary_IsDeleted tells a deleted search in the search history
// from one that is kept.
func ExampleSearchSummary_IsDeleted() {
	deleted := alsoasked.SearchSummary{ID: "5S8YdxC3vq9M5zF1Vb4Xh3zylpfZgIba", Deleted: true}
	kept := alsoasked.SearchSummary{ID: "7T1aKjx9Vb8YX2tksUeQwTPn6N0ku2E6"}
	fmt.Println(deleted.IsDeleted(), kept.IsDeleted())
	// Output: true false
}

// ExampleQuery_IsSuccess checks a term's status before it reads its results.
func ExampleQuery_IsSuccess() {
	found := alsoasked.Query{Term: "broad beans", Status: alsoasked.QueryStatusSuccess}
	empty := alsoasked.Query{Term: "no such thing", Status: alsoasked.QueryStatusNoResults}
	fmt.Println(found.IsSuccess(), empty.IsSuccess())
	// Output: true false
}

// exampleSearch is a search with one query and a question with two children.
func exampleSearch() *alsoasked.Search {
	return &alsoasked.Search{
		Queries: []alsoasked.Query{{
			Term: "broad beans",
			Results: []alsoasked.Result{{
				Question: "When to plant out broad beans?",
				Results: []alsoasked.Result{
					{Question: "When can I transplant broad beans?"},
					{Question: "What not to plant with broad beans?"},
				},
			}},
		}},
	}
}

// ExampleSearch_ResultsDepthFirst walks every question of a search in one loop.
func ExampleSearch_ResultsDepthFirst() {
	for result := range exampleSearch().ResultsDepthFirst() {
		fmt.Println(result.Question)
	}
	// Output:
	// When to plant out broad beans?
	// When can I transplant broad beans?
	// What not to plant with broad beans?
}

// ExampleQuery_ResultsDepthFirst walks the questions of one term.
func ExampleQuery_ResultsDepthFirst() {
	query := exampleSearch().Queries[0]
	for result := range query.ResultsDepthFirst() {
		fmt.Println(result.Question)
	}
	// Output:
	// When to plant out broad beans?
	// When can I transplant broad beans?
	// What not to plant with broad beans?
}

// ExampleResult_ResultsDepthFirst walks the questions under one question.
func ExampleResult_ResultsDepthFirst() {
	question := exampleSearch().Queries[0].Results[0]
	for result := range question.ResultsDepthFirst() {
		fmt.Println(result.Question)
	}
	// Output:
	// When can I transplant broad beans?
	// What not to plant with broad beans?
}
