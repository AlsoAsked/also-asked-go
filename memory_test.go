package alsoasked

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"testing"
	"time"
)

// memoryBody builds a depth-3 search body of the given number of terms, each
// with branch results at every level: a term holds branch + branch^2 +
// branch^3 results, each with the answer text, links and titles a real one has.
func memoryBody(terms, branch int) []byte {
	var b bytes.Buffer
	b.WriteString(`{"id":"abc123","status":"success","depth":3,"language":"en","region":"gb",` +
		`"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z","queries":[`)
	var level func(term int, position []int, depth int)
	level = func(term int, position []int, depth int) {
		for i := 1; i <= branch; i++ {
			if i > 1 {
				b.WriteByte(',')
			}
			here := append(append([]int(nil), position...), i)
			fmt.Fprintf(&b, `{"question":"Question %d %v about broad beans and when to plant them out?","position":%v,`,
				term, here, jsonInts(here))
			fmt.Fprintf(&b, `"answer_excerpt":"An answer excerpt that is a sentence or two long, as real ones are, `+
				`describing how and when to plant broad beans in %d.","answer_href":"https://example.com/page/%d/%v",`+
				`"answer_page_title":"A page title | Example Gardening","ai_overview":true,`+
				`"ai_overview_hrefs":["https://example.com/a/%d","https://example.com/b/%d"],`+
				`"ai_overview_page_titles":["Title of the first page","Title of the second page"],"results":[`,
				term, term, here, term, term)
			if depth < 3 {
				level(term, here, depth+1)
			}
			b.WriteString(`]}`)
		}
	}
	for term := range terms {
		if term > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"term":"term %d","status":"success","language_fallback":false,"region_fallback":false,"results":[`, term)
		level(term, nil, 1)
		b.WriteString(`]}`)
	}
	b.WriteString(`]}`)
	return b.Bytes()
}

// jsonInts writes positions as a JSON array.
func jsonInts(positions []int) string {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, p := range positions {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(p))
	}
	b.WriteByte(']')
	return b.String()
}

// heapSampler reads the heap's live objects while a function runs.
type heapSampler struct {
	samples [2]metrics.Sample
}

func newHeapSampler() *heapSampler {
	return &heapSampler{samples: [2]metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/heap/allocs:bytes"},
	}}
}

// measure runs f, sampling the heap every few milliseconds, and returns the
// peak of the heap's objects above the baseline, the bytes allocated and the
// time f took.
func (s *heapSampler) measure(f func()) (peak, allocated uint64, took time.Duration) {
	runtime.GC()
	metrics.Read(s.samples[:])
	baseline := s.samples[0].Value.Uint64()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	stop, done := make(chan struct{}), make(chan uint64)
	go func() {
		var highest uint64
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		for {
			select {
			case <-stop:
				done <- highest
				return
			case <-ticker.C:
				metrics.Read(sample)
				highest = max(highest, sample[0].Value.Uint64())
			}
		}
	}()
	started := time.Now()
	f()
	took = time.Since(started)
	runtime.ReadMemStats(&after)
	close(stop)
	highest := <-done
	metrics.Read(s.samples[:])
	return highest - min(highest, baseline), after.TotalAlloc - before.TotalAlloc, took
}

// TestDecodeMemoryReport logs the peak heap and the time of GetSearch on a
// large generated body. It reports and asserts nothing, and is skipped unless
// ALSOASKED_MEMORY_REPORT is set: ALSOASKED_MEMORY_TERMS (default 1000) and
// ALSOASKED_MEMORY_BRANCH (default 8) size the body.
func TestDecodeMemoryReport(t *testing.T) { //nolint:paralleltest // The measurement needs the process to itself.
	if _, set := os.LookupEnv("ALSOASKED_MEMORY_REPORT"); !set { //nolint:forbidigo // A test-only switch.
		t.Skip("set ALSOASKED_MEMORY_REPORT=1 to measure the decoder's memory")
	}
	terms, branch := envInt(t, "ALSOASKED_MEMORY_TERMS", 1000), envInt(t, "ALSOASKED_MEMORY_BRANCH", 8)
	body := memoryBody(terms, branch)
	t.Logf("body: %d terms, branch %d, %d MB", terms, branch, len(body)>>20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(sandboxKey, WithBaseURL(server.URL+"/v1.1"), WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	var count int
	peak, allocated, took := newHeapSampler().measure(func() {
		search, getErr := client.GetSearch(t.Context(), "abc123")
		if getErr != nil {
			t.Error(getErr)
			return
		}
		for range search.ResultsDepthFirst() {
			count++
		}
	})
	t.Logf("GetSearch: %d results, peak heap above the baseline %d MB (%.1fx the body), allocated %d MB, took %v",
		count, peak>>20, float64(peak)/float64(len(body)), allocated>>20, took.Round(time.Millisecond))
}

// envInt reads a positive integer test setting.
func envInt(t *testing.T, name string, fallback int) int {
	t.Helper()
	text, set := os.LookupEnv(name) //nolint:forbidigo // A test-only setting.
	if !set {
		return fallback
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 {
		t.Fatalf("%s must be a positive integer, not %q", name, text)
	}
	return n
}

// memoryV1Body builds a v1 webhook body as the live API sends it: each query
// lists its root results with their subtrees, then every descendant again at
// the top level, with its own subtree.
func memoryV1Body(terms, branch int) []byte {
	var b bytes.Buffer
	b.WriteString(`{"id":"abc123","status":"success","depth":3,"language":"en","region":"gb",` +
		`"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z","queries":[`)
	var level func(term int, position []int, depth int, copies *[]string) []string
	level = func(term int, position []int, depth int, copies *[]string) []string {
		var siblings []string
		for i := 1; i <= branch; i++ {
			here := append(append([]int(nil), position...), i)
			var children []string
			if depth < 3 {
				children = level(term, here, depth+1, copies)
			}
			text := fmt.Sprintf(`{"question":"Question %d %v about broad beans and when to plant them out?","position":%v,`+
				`"answer_excerpt":"An answer excerpt that is a sentence or two long, as real ones are, `+
				`describing how and when to plant broad beans in %d.","answer_href":"https://example.com/page/%d/%v",`+
				`"answer_page_title":"A page title | Example Gardening","ai_overview":true,`+
				`"ai_overview_hrefs":["https://example.com/a/%d","https://example.com/b/%d"],`+
				`"ai_overview_page_titles":["Title of the first page","Title of the second page"],"results":[%s]}`,
				term, here, jsonInts(here), term, term, here, term, term, strings.Join(children, ","))
			siblings = append(siblings, text)
		}
		if depth > 1 {
			*copies = append(*copies, siblings...)
		}
		return siblings
	}
	for term := range terms {
		if term > 0 {
			b.WriteByte(',')
		}
		var copies []string
		roots := level(term, nil, 1, &copies)
		fmt.Fprintf(&b, `{"term":"term %d","language_fallback":false,"region_fallback":false,"results":[%s`, term,
			strings.Join(roots, ","))
		for _, text := range copies {
			b.WriteByte(',')
			b.WriteString(text)
		}
		b.WriteString(`]}`)
	}
	b.WriteString(`]}`)
	return b.Bytes()
}

// TestDecodeWebhookV1MemoryReport logs the peak heap and the time of decoding
// a generated v1 webhook body, with the settings of TestDecodeMemoryReport.
func TestDecodeWebhookV1MemoryReport(t *testing.T) { //nolint:paralleltest // The measurement needs the process to itself.
	if _, set := os.LookupEnv("ALSOASKED_MEMORY_REPORT"); !set { //nolint:forbidigo // A test-only switch.
		t.Skip("set ALSOASKED_MEMORY_REPORT=1 to measure the decoder's memory")
	}
	terms, branch := envInt(t, "ALSOASKED_MEMORY_TERMS", 1000), envInt(t, "ALSOASKED_MEMORY_BRANCH", 8)
	body := memoryV1Body(terms, branch)
	t.Logf("v1 body: %d terms, branch %d, %d MB", terms, branch, len(body)>>20)
	var count int
	peak, allocated, took := newHeapSampler().measure(func() {
		event, err := readWebhook(body)
		if err != nil {
			t.Error(err)
			return
		}
		for range event.Search.ResultsDepthFirst() {
			count++
		}
	})
	t.Logf("readWebhook: %d results, peak heap above the baseline %d MB (%.1fx the body), allocated %d MB, took %v",
		count, peak>>20, float64(peak)/float64(len(body)), allocated>>20, took.Round(time.Millisecond))
}

// TestMemoryReportBodiesDecode keeps the generated memory-report bodies
// covered on every run, not only when ALSOASKED_MEMORY_REPORT is set, and
// checks the sampler helper.
func TestMemoryReportBodiesDecode(t *testing.T) {
	t.Parallel()
	body := memoryBody(2, 2)
	search, err := readSearch(body, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(search.Queries) != 2 || !search.IsComplete() || search.Depth == nil || *search.Depth != 3 {
		t.Fatalf("search = %d queries, complete %v, depth %v", len(search.Queries), search.IsComplete(), search.Depth)
	}
	count := 0
	for range search.ResultsDepthFirst() {
		count++
	}
	if want := 2 * (2 + 4 + 8); count != want {
		t.Errorf("results = %d, want %d", count, want)
	}
	event, err := readWebhook(memoryV1Body(2, 2))
	if err != nil {
		t.Fatal(err)
	}
	if event.Format != WebhookFormatV1 || len(event.Search.Queries) != 2 || !event.Search.IsComplete() {
		t.Fatalf("event = %s, %d queries, complete %v", event.Format, len(event.Search.Queries), event.Search.IsComplete())
	}
	v1Count := 0
	for range event.Search.ResultsDepthFirst() {
		v1Count++
	}
	if v1Count == 0 {
		t.Error("the v1 memory body decoded no results")
	}
	var ran bool
	var decoded *Search
	_, allocated, _ := newHeapSampler().measure(func() {
		ran = true
		decoded, _ = readSearch(body, nil)
	})
	// Keep the decoded tree alive until after the measurement, so the
	// compiler can't make the call allocation-free.
	runtime.KeepAlive(decoded)
	if !ran || decoded == nil || allocated == 0 {
		t.Errorf("sampler ran = %v, decoded = %v, allocated = %d", ran, decoded != nil, allocated)
	}
}
