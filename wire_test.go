package alsoasked

import (
	"errors"
	"testing"
	"time"
)

// TestLenientIntegersReadWhatTheAsHelpersRead checks that lenInt reads an
// integer however it is written, and nothing else.
func TestLenientIntegersReadWhatTheAsHelpersRead(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		n  int64
		ok bool
	}{
		`52`: {52, true}, `52.0`: {52, true}, `-3`: {-3, true}, `1e2`: {100, true}, `0`: {0, true}, `-0`: {0, true},
		`9223372036854775807`: {9223372036854775807, true}, `9007199254740993`: {9007199254740993, true},
		`9223372036854775808`: {0, false}, `1e999`: {0, false}, `52.5`: {0, false}, `"52"`: {0, false},
		`null`: {0, false}, `true`: {0, false}, `[52]`: {0, false}, `{}`: {0, false},
	}
	for text, want := range cases {
		var got lenInt
		if err := got.UnmarshalJSON([]byte(text)); err != nil || got.n != want.n || got.ok != want.ok {
			t.Errorf("%s: got %+v, %v; want %+v", text, got, err, want)
		}
	}
}

// TestLenientScalarsReadOnlyTheirOwnType checks that each optional scalar type
// reads its own JSON type and treats every other, null included, as missing.
func TestLenientScalarsReadOnlyTheirOwnType(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]optText{
		`"a"`: {"a", true}, `""`: {"", true}, `"a\"b\u00e9\n"`: {"a\"bé\n", true}, `"é"`: {"é", true},
		`null`: {}, `5`: {}, `true`: {}, `["a"]`: {}, `{}`: {},
	} {
		var got optText
		if err := got.UnmarshalJSON([]byte(text)); err != nil || got != want {
			t.Errorf("text %s: got %+v, %v; want %+v", text, got, err, want)
		}
	}
	for text, want := range map[string]optBool{
		`true`: {true, true}, `false`: {false, true}, `null`: {}, `"true"`: {}, `1`: {}, `[]`: {},
	} {
		var got optBool
		if err := got.UnmarshalJSON([]byte(text)); err != nil || got != want {
			t.Errorf("bool %s: got %+v, %v; want %+v", text, got, err, want)
		}
	}
	for text, want := range map[string]optFloat{
		`51.5`: {51.5, true}, `-0.12`: {-0.12, true}, `0`: {0, true}, `3`: {3, true}, `1e999`: {}, `null`: {}, `"51.5"`: {}, `true`: {},
	} {
		var got optFloat
		if err := got.UnmarshalJSON([]byte(text)); err != nil || got != want {
			t.Errorf("float %s: got %+v, %v; want %+v", text, got, err, want)
		}
	}
	var missing, empty optText
	if missing.ptr() != nil || empty.ptr() != nil {
		t.Error("a missing text has a pointer")
	}
	if text := (optText{"x", true}).ptr(); text == nil || *text != "x" {
		t.Error("a text has no pointer")
	}
}

// TestLenientTimestampsKeepTheFormRules checks that lenTime reads only a JSON
// string in RFC 3339 form and gives the epoch or nil for anything else.
func TestLenientTimestampsKeepTheFormRules(t *testing.T) {
	t.Parallel()
	var good lenTime
	if err := good.UnmarshalJSON([]byte(`"2026-12-01T17:30:00+05:30"`)); err != nil ||
		!good.ok || !good.t.Equal(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("good = %+v, %v", good, err)
	}
	for _, text := range []string{`null`, `5`, `"nonsense"`, `"2026-12-01"`, `"2026-12-01T12:00:00+01:60"`, `["2026-12-01T12:00:00Z"]`} {
		bad := lenTime{t: time.Now(), ok: true}
		if err := bad.UnmarshalJSON([]byte(text)); err != nil || bad.ok || !bad.orEpoch().Equal(epoch()) || bad.optional() != nil {
			t.Errorf("%s: got %+v, %v", text, bad, err)
		}
	}
	if got := good.optional(); got == nil || !got.Equal(good.t) {
		t.Error("optional lost the time")
	}
}

// TestPresenceIsSeenForNullAndForWrongTypes checks that presentText records a
// field the body has, null and other types included.
func TestPresenceIsSeenForNullAndForWrongTypes(t *testing.T) {
	t.Parallel()
	cases := map[string]presentText{
		`{"event_id":"e"}`: {true, true, "e"}, `{"event_id":null}`: {true, false, ""}, `{"event_id":5}`: {true, false, ""},
		`{"event_id":["e"]}`: {true, false, ""}, `{"other":1}`: {},
	}
	for body, want := range cases {
		var wire wireWebhook
		scan, err := openBody([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		scan.webhook(&wire)
		if wire.EventID != want {
			t.Errorf("%s: got %+v; want %+v", body, wire.EventID, want)
		}
	}
}

// TestQueriesPresenceFollowsTheKeyNotTheType checks that a queries the API
// sent counts as sent whatever its type, and null or absent doesn't.
func TestQueriesPresenceFollowsTheKeyNotTheType(t *testing.T) {
	t.Parallel()
	for body, sent := range map[string]bool{
		`{"id":"a"}`: false, `{"id":"a","queries":null}`: false, `{"id":"a","queries":[]}`: true,
		`{"id":"a","queries":{}}`: true, `{"id":"a","queries":5}`: true, `{"id":"a","queries":"x"}`: true,
	} {
		search, err := readSearch([]byte(body), nil)
		if err != nil || search.queriesSent != sent || search.Queries == nil {
			t.Errorf("%s: sent = %v, err = %v", body, search != nil && search.queriesSent, err)
		}
	}
}

// TestOpenBodyRefusesWhatIsNotAnObjectBody checks the checks that run before
// the fields are read.
func TestOpenBodyRefusesWhatIsNotAnObjectBody(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"empty": "", "BOM": "\xEF\xBB\xBF{}", "invalid UTF-8": "{\"id\":\"\xff\"}", "array": "[]", "null": "null",
		"string": `"x"`, "number": "5", "trailing value": "{} {}", "trailing garbage": "{}x", "truncated": `{"id":`,
		"blank": " \n\t",
	} {
		if _, err := openBody([]byte(body)); !errors.Is(err, errDecode) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	scan, err := openBody([]byte(" \r\n{\"id\":5}\n"))
	if err != nil {
		t.Fatal(err)
	}
	var wire wireSearch
	scan.search(&wire)
	if wire.ID.ok {
		t.Errorf("a wrong-typed field is skipped: id = %+v", wire.ID)
	}
}

// TestKeysMatchTheirNamesExactly checks that a key that differs from the
// API's only in case is an unknown field, as encoding/json would not have it.
func TestKeysMatchTheirNamesExactly(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{"ID":"a"}`, `{"Id":"a"}`, `{"ID":"a","id":null}`, `{"i\u0044":"a"}`} {
		if search, err := readSearch([]byte(body), nil); !errors.Is(err, errDecode) {
			t.Errorf("%s: decoded to %+v, err = %v", body, search, err)
		}
	}
	search, err := readSearch([]byte(`{"id":"a","ID":"b","i\u0064":"c","Status":"success","QUERIES":[{}],`+
		`"Deleted":true,"Created_At":"2026-12-01T00:00:00Z","Depth":2,"Cached":true}`), nil)
	if err != nil || search.ID != "c" || search.Status != nil || search.queriesSent || search.Deleted ||
		search.Depth != nil || search.Cached != nil || !search.CreatedAt.Equal(epoch()) {
		t.Errorf("a key in another case was read: %+v, %v", search, err)
	}
	if _, err = readAccount([]byte(`{"Id":"acc"}`), nil); !errors.Is(err, errDecode) {
		t.Errorf("an account from Id: err = %v", err)
	}
	account, err := readAccount([]byte(`{"id":"acc","Credits":5,"PLAN_TYPE":"pro","Name":"n"}`), nil)
	if err != nil || account.Credits != 0 || account.PlanType != "" || account.Name != "" {
		t.Errorf("an account read keys in another case: %+v, %v", account, err)
	}
	page, err := readPage([]byte(`{"Results":[{"id":"a"}],"Total":3,"results":[{"id":"b","Terms":["x"]}]}`), nil)
	if err != nil || len(page.Results) != 1 || page.Results[0].ID != "b" || page.Total != 0 || len(page.Results[0].Terms) != 0 {
		t.Errorf("a page read keys in another case: %+v, %v", page, err)
	}
}

// TestWebhookEnvelopeKeysMatchExactly checks that only event_id tells a v1.1
// body from a v1 one, and event_type and environment are read by name.
func TestWebhookEnvelopeKeysMatchExactly(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{"id":"a","Event_ID":"e"}`, `{"id":"a","EVENT_ID":5}`, `{"id":"a","Event_Id":null}`} {
		event, err := readWebhook([]byte(body))
		if err != nil || event.Format != WebhookFormatV1 || event.EventID != nil {
			t.Errorf("%s: %+v, %v", body, event, err)
		}
	}
	event, err := readWebhook([]byte(`{"event_id":"e","Event_Type":"search_succeeded","ENVIRONMENT":"live","id":"a"}`))
	if err != nil || event.Format != WebhookFormatV11 || event.Type != nil || event.Environment != nil {
		t.Errorf("an envelope read keys in another case: %+v, %v", event, err)
	}
}

// TestV1CopiesAreFoundByTheirValue checks the v1 normalisation on bodies the
// vectors don't cover: a copy is a subtree equal as JSON, however its numbers
// and strings are spelled, and unknown fields count.
func TestV1CopiesAreFoundByTheirValue(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		body string
		want int
	}{
		"numbers by value":    {`[{"question":"q","results":[{"question":"c","position":[1,1]}]},{"question":"c","position":[1.0,1e0]}]`, 1},
		"strings by text":     {`[{"question":"q","results":[{"question":"cA"}]},{"question":"c\u0041"}]`, 1},
		"unknown fields":      {`[{"question":"q","results":[{"x":1,"y":[2,{"b":1,"a":2}]}]},{"y":[2,{"a":2,"b":1}],"x":1.0}]`, 1},
		"another unknown":     {`[{"question":"q","results":[{"x":1}]},{"x":2}]`, 2},
		"a missing field":     {`[{"question":"q","results":[{"question":"c"}]},{"question":"c","answer_href":null}]`, 2},
		"a repeated key":      {`[{"results":[{"x":1}]},{"x":2,"x":1}]`, 1},
		"a root like a child": {`[{"question":"q","results":[{"question":"c"}]},{"question":"c"},{"question":"c"}]`, 2},
	} {
		body := `{"id":"a","status":"success","queries":[{"results":` + test.body + `}]}`
		event, err := readWebhook([]byte(body))
		if err != nil || len(event.Search.Queries) != 1 || len(event.Search.Queries[0].Results) != test.want {
			t.Errorf("%s: %+v, %v", name, event, err)
			continue
		}
		for i, result := range event.Search.Queries[0].Results {
			if len(result.Position) != 1 || result.Position[0] != i+1 {
				t.Errorf("%s: root %d has position %v", name, i, result.Position)
			}
		}
	}
}
