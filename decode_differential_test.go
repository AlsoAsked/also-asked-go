package alsoasked

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

// handWrittenBodies are bodies that probe the decoders' leniency: a field of
// every wrong type, nulls, odd numbers and lists, and what isn't JSON.
var handWrittenBodies = []string{
	``, `{}`, `[]`, `null`, `5`, `"x"`, `true`, " \n{\"id\":\"a\"}\n", "\ufeff{}", `{"id":"a"} {}`, `{"id":"a"}x`, `{"id":`,
	"{\"id\":\"a\xff\"}",
	`{"id":"a"}`, `{"id":null}`, `{"id":1}`, `{"id":true}`, `{"id":["a"]}`, `{"id":{"a":1}}`, `{"id":"a","id":"b"}`,
	`{"id":"a","queries":null}`, `{"id":"a","queries":[]}`, `{"id":"a","queries":{}}`, `{"id":"a","queries":5}`,
	`{"id":"a","queries":"x"}`, `{"id":"a","queries":false}`, `{"id":"a","queries":[null,5,"x",[],{}]}`,
	`{"id":"a","status":"weird","queries":[]}`, `{"id":"a","status":"running","queries":[{}]}`, `{"id":"a","status":5}`,
	`{"id":"a","language":null,"region":7,"deleted":"yes","depth":2.0,"cached":null}`,
	`{"id":"a","depth":2.5}`, `{"id":"a","depth":"2"}`, `{"id":"a","depth":1e2}`, `{"id":"a","depth":-3}`,
	`{"id":"a","depth":9223372036854775807}`, `{"id":"a","depth":9223372036854775808}`, `{"id":"a","depth":1e999}`,
	`{"id":"a","depth":-0}`, `{"id":"a","depth":0.0}`, `{"id":"a","depth":null}`, `{"id":"a","depth":[1]}`,
	`{"id":"a","created_at":"nonsense","updated_at":5,"cached_at":null}`,
	`{"id":"a","created_at":"2026-12-01T12:00:00Z","updated_at":"2026-12-01T17:30:00+05:30","cached_at":"2026-12-01T12:00:00.123456789123Z"}`,
	`{"id":"a","created_at":"2026-12-01T12:00:00+01:60","updated_at":"2026-02-30T00:00:00Z","cached_at":"2026-12-01 12:00:00Z"}`,
	`{"id":"a","latitude":51.5,"longitude":null}`, `{"id":"a","latitude":51.5,"longitude":-0.12}`,
	`{"id":"a","latitude":"51.5","longitude":0}`, `{"id":"a","latitude":1e999,"longitude":0}`,
	`{"id":"a","latitude":0,"longitude":0}`,
	`{"id":"a","queries":[{"term":4,"status":null,"language_fallback":"x","region_fallback":true,"results":null}]}`,
	`{"id":"a","queries":[{"term":"t","results":[{"position":[1,"x",2.0,null,[1],2.5,1e2],"results":null,` +
		`"ai_overview_hrefs":null,"ai_overview_page_titles":["a",1,null,["x"]],"ai_overview":"true"}]}]}`,
	`{"id":"a","queries":[{"term":"t","results":[{"position":"1","results":{},"answer_excerpt":5,"answer_href":null,` +
		`"answer_page_title":"","question":null}]}]}`,
	`{"id":"a","queries":[{"term":"t","results":[5,"x",null,[],{"results":[{"results":[{}]}]}]}]}`,
	`{"id":"a","queries":[{"results":{"results":[]}}]}`,
	`{"id":"a","queries":[{"term":"t","results":[{"question":"q","position":[1],"ai_overview":true,"results":[]}]}],"unknown":{"a":[1,2]}}`,
	`{"results":[{"id":"a","terms":["x",1,null],"status":"success"}],"total":1,"page":2}`,
	`{"results":null}`, `{"results":{}}`, `{"results":[]}`, `{"results":[{"id":"a"},{"name":"x"}]}`, `{"results":[5]}`,
	`{"results":[{"id":"a","terms":null}],"total":"9","page":null}`, `{"results":[{"id":"a","terms":"x"}],"total":9.0}`,
	`{"id":"acc","plan_type":"pro","credits":110,"web_credits":100.0,"api_credits":9007199254740993,` +
		`"credits_reset_at":"2023-02-01T00:00:00+00:00","registered_at":"2023-01-01T00:00:00Z","name":"N","email":"e"}`,
	`{"id":"acc","credits":null,"name":5,"email":null,"plan_type":[]}`, `{"id":"acc","credits_reset_at":"x"}`,
	`{"event_id":"e","id":"a"}`, `{"event_id":null,"id":"a"}`, `{"event_id":1,"id":"a"}`, `{"event_id":"e"}`,
	`{"event_id":"e","id":3}`, `{"event_id":"e","event_type":"search_succeeded","environment":"live","id":"a"}`,
	`{"event_id":"e","event_type":5,"environment":null,"id":"a","status":"success","queries":null}`,
	`{"id":"a","status":"success","queries":[{"results":[{"results":[{}]},{}]}]}`,
	`{"id":"a","status":"success","queries":[{"term":"t","results":[{"question":"q","results":[{"question":"c"}]},` +
		`{"question":"c"}]}]}`,
	`{"id":"a","status":"running","queries":[{"term":"t"}]}`, `{"id":"a","status":"running","queries":null}`,
	`{"id":"a","queries":{}}`, `{"id":"a","queries":[5]}`, `{"id":"a","queries":[{"results":5}]}`,
	`{"id":"a","queries":[{"results":[5]}]}`, `{"id":"a","queries":[{"results":[{"results":5}]}]}`,
	`{"id":"a","status":"success","queries":[{"results":[{"results":[{"results":[{}]},{"results":[{}]}]}]}]}`,
}

// differentialCorpus returns the hand-written bodies, the sample webhook body
// and every reply body and webhook body of the conformance fixtures.
func differentialCorpus(t *testing.T) [][]byte {
	t.Helper()
	var corpus [][]byte
	for _, body := range handWrittenBodies {
		corpus = append(corpus, []byte(body))
	}
	corpus = append(corpus, alsoaskedtest.SampleWebhookBody())
	if _, err := os.Stat("conformance/scenarios/expanded"); err != nil {
		t.Log("the conformance submodule is empty: only the hand-written bodies are compared")
		return corpus
	}
	walkJSON(t, "conformance/scenarios/expanded", func(document any) {
		collectReplyBodies(document, func(body []byte) { corpus = append(corpus, body) })
	})
	walkJSON(t, "conformance/webhooks/vectors", func(document any) {
		text := asText(asObject(asObject(document)["body"])["base64"])
		if body, err := base64.StdEncoding.DecodeString(text); err == nil {
			corpus = append(corpus, body)
		}
	})
	bodies, err := filepath.Glob("conformance/webhooks/bodies/server-test/*.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range bodies {
		body, readErr := os.ReadFile(name) //nolint:gosec // The names come from a glob of the fixtures.
		if readErr != nil {
			t.Fatal(readErr)
		}
		corpus = append(corpus, body)
	}
	return corpus
}

// walkJSON calls visit with every JSON document under dir.
func walkJSON(t *testing.T, dir string, visit func(document any)) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".json") {
			return err
		}
		data, readErr := os.ReadFile(path) //nolint:gosec // The path comes from walking the fixtures.
		if readErr != nil {
			return readErr
		}
		var document any
		if json.Unmarshal(data, &document) == nil {
			visit(document)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// collectReplyBodies finds the JSON and text bodies of every scripted reply.
func collectReplyBodies(node any, add func([]byte)) {
	switch value := node.(type) {
	case map[string]any:
		body := asObject(asObject(value["reply"])["body"])
		if document, has := body["json"]; has {
			if encoded, err := json.Marshal(document); err == nil {
				add(encoded)
			}
		}
		if text, has := body["text"].(string); has {
			add([]byte(text))
		}
		for _, child := range value {
			collectReplyBodies(child, add)
		}
	case []any:
		for _, child := range value {
			collectReplyBodies(child, add)
		}
	}
}

// compareDecoders checks that the typed decoder and the tree decoder agree on
// a body: both refuse it, or both give deeply equal models.
func compareDecoders[T any](t *testing.T, name string, body []byte, tree func(any) (*T, error), typed func([]byte) (*T, error)) {
	t.Helper()
	var want *T
	wire, parseErr := parseJSON(body)
	wantErr := parseErr
	if parseErr == nil {
		want, wantErr = tree(wire)
	}
	got, gotErr := typed(body)
	if (wantErr != nil) != (gotErr != nil) {
		t.Errorf("%s: tree error %v, typed error %v, for %.200q", name, wantErr, gotErr, body)
		return
	}
	if wantErr == nil && !reflect.DeepEqual(want, got) {
		t.Errorf("%s: the models differ for %.200q\ntree:  %+v\ntyped: %+v", name, body, want, got)
	}
}

// TestTypedDecodersAgreeWithTheTreeDecoders checks that every body of the
// corpus decodes the same through the typed wire structs and the generic tree
// that decoded bodies before.
func TestTypedDecodersAgreeWithTheTreeDecoders(t *testing.T) {
	t.Parallel()
	corpus := differentialCorpus(t)
	for _, body := range corpus {
		compareDecoders(t, "search", body,
			func(wire any) (*Search, error) { return decodeSearch(wire, nil) },
			func(body []byte) (*Search, error) { return readSearch(body, nil) })
		compareDecoders(t, "page", body,
			func(wire any) (*SearchPage, error) { return decodePage(wire, nil) },
			func(body []byte) (*SearchPage, error) { return readPage(body, nil) })
		compareDecoders(t, "account", body,
			func(wire any) (*Account, error) { return decodeAccount(wire, nil) },
			func(body []byte) (*Account, error) { return readAccount(body, nil) })
		wantEvent, wantErr := decodeWebhook(body)
		gotEvent, gotErr := readWebhook(body)
		if (wantErr != nil) != (gotErr != nil) || (wantErr == nil && !reflect.DeepEqual(wantEvent, gotEvent)) {
			t.Errorf("webhook: tree %v %+v, typed %v %+v, for %.200q", wantErr, wantEvent, gotErr, gotEvent, body)
		}
	}
	t.Logf("%d bodies compared", len(corpus))
}
