package alsoasked

import (
	"encoding/json"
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
		if err := json.Unmarshal([]byte(body), &wire); err != nil || wire.EventID != want {
			t.Errorf("%s: got %+v, %v; want %+v", body, wire.EventID, err, want)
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

// TestUnmarshalWireRefusesWhatIsNotAnObjectBody checks the checks that run
// before the fields are read.
func TestUnmarshalWireRefusesWhatIsNotAnObjectBody(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"empty": "", "BOM": "\xEF\xBB\xBF{}", "invalid UTF-8": "{\"id\":\"\xff\"}", "array": "[]", "null": "null",
		"string": `"x"`, "number": "5", "trailing value": "{} {}", "trailing garbage": "{}x", "truncated": `{"id":`,
		"blank": " \n\t",
	} {
		var wire wireSearch
		if err := unmarshalWire([]byte(body), &wire); !errors.Is(err, errDecode) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	var wire wireSearch
	if err := unmarshalWire([]byte(" \r\n{\"id\":5}\n"), &wire); err != nil || wire.ID.ok {
		t.Errorf("a wrong-typed field is skipped: err = %v, id = %+v", err, wire.ID)
	}
}
