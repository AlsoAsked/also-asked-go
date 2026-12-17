package alsoasked

import (
	"errors"
	"testing"
	"time"
)

// TestLenientIntegersUseTheStandardDecoder checks that lenInt reads a plain
// JSON integer in int64 and treats anything else as missing.
func TestLenientIntegersUseTheStandardDecoder(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		n  int64
		ok bool
	}{
		`52`: {52, true}, `-3`: {-3, true}, `0`: {0, true}, `-0`: {0, true},
		`9223372036854775807`: {9223372036854775807, true},
		`9223372036854775808`: {0, false}, `52.0`: {0, false}, `1.1e2`: {0, false}, `1e2`: {0, false},
		`52.5`: {0, false}, `"52"`: {0, false}, `null`: {0, false}, `true`: {0, false},
		`[52]`: {0, false}, `{}`: {0, false},
	}
	for text, want := range cases {
		var got lenInt
		if err := got.UnmarshalJSON([]byte(text)); err != nil || got.n != want.n || got.ok != want.ok {
			t.Errorf("%s: got %+v, %v; want %+v", text, got, err, want)
		}
	}
}

// TestLenientInt32IntegersUseTheDeclaredRange checks that int32 fields accept
// plain integers in int32 only.
func TestLenientInt32IntegersUseTheDeclaredRange(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		n  int64
		ok bool
	}{
		`52`: {52, true}, `2147483647`: {2147483647, true}, `-2147483648`: {-2147483648, true},
		`2147483648`: {0, false}, `-2147483649`: {0, false}, `9223372036854775808`: {0, false},
		`52.0`: {0, false}, `1.1e2`: {0, false}, `52.5`: {0, false}, `"52"`: {0, false},
		`true`: {0, false}, `null`: {0, false},
	}
	for text, want := range cases {
		var got lenInt32
		if err := got.UnmarshalJSON([]byte(text)); err != nil || got.n != want.n || got.ok != want.ok {
			t.Errorf("%s: got %+v, %v; want %+v", text, got, err, want)
		}
	}
}

// TestWrongTypedResponseScalarsDecodeLikeMissing checks the shared scalar
// rule: a wrong-typed scalar, a fractional number or an out-of-range integer
// decodes like a missing field; coordinates accept finite numbers; and id
// still fails when it is missing, null or not a string.
//
//nolint:gocognit // one branch per scalar rule
func TestWrongTypedResponseScalarsDecodeLikeMissing(t *testing.T) {
	t.Parallel()
	depth := func(body string) *int {
		t.Helper()
		search, err := readSearch([]byte(body), nil)
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return search.Depth
	}
	if got := depth(`{"id":"a","depth":52}`); got == nil || *got != 52 {
		t.Errorf("depth 52 = %v", got)
	}
	for name, form := range map[string]string{
		"fraction": "52.5", "integral float": "52.0", "exponent": "1.1e2",
		"out of int64": "9223372036854775808", "out of int32": "2147483648",
		"string": `"52"`, "bool": "true", "null": "null", "list": "[52]", "object": "{}",
	} {
		if got := depth(`{"id":"a","depth":` + form + `}`); got != nil {
			t.Errorf("depth with %s = %d, want missing", name, *got)
		}
	}
	if got := depth(`{"id":"a","depth":-2147483648}`); got == nil || *got != -2147483648 {
		t.Errorf("depth min int32 = %v", got)
	}
	if got := depth(`{"id":"a","depth":2147483647}`); got == nil || *got != 2147483647 {
		t.Errorf("depth max int32 = %v", got)
	}
	search, err := readSearch([]byte(`{"id":"a","queries":[{"results":[{"position":[1,2147483647,-2147483648,3.9,"4",true,2147483648,-2147483649,null]}]}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	gotPosition := search.Queries[0].Results[0].Position
	wantPosition := []int{1, 2147483647, -2147483648, 0, 0, 0, 0, 0, 0}
	if len(gotPosition) != len(wantPosition) {
		t.Fatalf("position = %v, want %v", gotPosition, wantPosition)
	}
	for i := range wantPosition {
		if gotPosition[i] != wantPosition[i] {
			t.Errorf("position = %v, want %v", gotPosition, wantPosition)
		}
	}
	for form, want := range map[string]int64{
		"52": 52, "-9223372036854775808": -9223372036854775808,
	} {
		account, readErr := readAccount([]byte(`{"id":"acc","credits":`+form+`}`), nil)
		if readErr != nil || account.Credits != want {
			t.Errorf("credits %s = %+v, err = %v", form, account, readErr)
		}
	}
	for name, form := range map[string]string{
		"fraction": "52.5", "integral float": "52.0", "out of int64": "9223372036854775808",
		"string": `"52"`, "bool": "true", "null": "null",
	} {
		account, readErr := readAccount([]byte(`{"id":"acc","credits":`+form+`}`), nil)
		if readErr != nil || account.Credits != 0 {
			t.Errorf("credits with %s = %+v, err = %v", name, account, readErr)
		}
	}
	for body, want := range map[string]*Coordinates{
		`{"id":"a","latitude":52,"longitude":52.0}`:    {Latitude: 52, Longitude: 52},
		`{"id":"a","latitude":1.1e2,"longitude":-2.5}`: {Latitude: 110, Longitude: -2.5},
		`{"id":"a","latitude":52,"longitude":"0"}`:     nil,
		`{"id":"a","latitude":true,"longitude":0}`:     nil,
		`{"id":"a","latitude":null,"longitude":0}`:     nil,
		`{"id":"a","latitude":1e999,"longitude":0}`:    nil,
	} {
		decoded, readErr := readSearch([]byte(body), nil)
		if readErr != nil {
			t.Errorf("%s: %v", body, readErr)
			continue
		}
		if want == nil {
			if decoded.Coordinates != nil {
				t.Errorf("%s: coordinates = %+v, want nil", body, decoded.Coordinates)
			}
		} else if decoded.Coordinates == nil || *decoded.Coordinates != *want {
			t.Errorf("%s: coordinates = %+v, want %+v", body, decoded.Coordinates, want)
		}
	}
	for _, body := range []string{`{}`, `{"id":null}`, `{"id":5}`, `{"id":true}`, `{"id":["a"]}`} {
		if _, readErr := readSearch([]byte(body), nil); !errors.Is(readErr, errDecode) {
			t.Errorf("%s decoded: err = %v", body, readErr)
		}
	}
	for _, body := range []string{`{}`, `{"id":null}`, `{"id":5}`} {
		if _, readErr := readAccount([]byte(body), nil); !errors.Is(readErr, errDecode) {
			t.Errorf("account %s decoded: err = %v", body, readErr)
		}
	}
	search, err = readSearch([]byte(`{"id":"a","language":5,"region":[],"status":{},"deleted":"yes","cached":"no",`+
		`"created_at":false,"cached_at":123,"queries":5}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if search.Language != nil || search.Region != nil || search.Status != nil || search.Deleted ||
		search.Cached != nil || !search.CreatedAt.Equal(epoch()) || search.CachedAt != nil || len(search.Queries) != 0 {
		t.Errorf("wrong-typed scalars did not decode as missing: %+v", search)
	}
	account, err := readAccount([]byte(`{"id":"acc","name":5,"email":[],"plan_type":true,"credits":"5"}`), nil)
	if err != nil || account.Name != "" || account.Email != "" || account.PlanType != "" || account.Credits != 0 {
		t.Errorf("wrong-typed account scalars = %+v, err = %v", account, err)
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

// TestLenientTimestampsUseTheStandardParser checks that lenTime reads an RFC
// 3339 timestamp and gives the epoch or nil for anything else.
func TestLenientTimestampsUseTheStandardParser(t *testing.T) {
	t.Parallel()
	var good lenTime
	want := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if err := good.UnmarshalJSON([]byte(`"2026-12-01T17:30:00+05:30"`)); err != nil ||
		!good.ok || !good.t.Equal(want) || good.t.Location() != time.UTC {
		t.Errorf("good = %+v, %v", good, err)
	}
	for _, text := range []string{`null`, `5`, `"nonsense"`, `"2026-12-01"`, `"2026-12-01T12:00:00"`, `["2026-12-01T12:00:00Z"]`} {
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
		if err := decodeJSONBody([]byte(body), &wire); err != nil {
			t.Fatal(err)
		}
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

// TestWrongTypedListsDecodeLikeBase checks that plain typed slices keep the
// lenient rule: a wrong-typed list is empty and a wrong-typed item is its
// default, while the rest of the list still decodes.
func TestWrongTypedListsDecodeLikeBase(t *testing.T) {
	t.Parallel()
	search, err := readSearch([]byte(`{"id":"s","queries":[
		{"term":"a","results":[
			{"position":["1",2.5,3],"ai_overview_hrefs":["h",5,true,null,"ok"],
			 "results":[{"question":"q"},5,{"question":7,"position":[3]}]}
		]},
		{"term":"b","results":5}
	]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	first, second := search.Queries[0], search.Queries[1]
	if len(first.Results) != 1 || len(second.Results) != 0 {
		t.Fatalf("results = %d and %d, want 1 and 0", len(first.Results), len(second.Results))
	}
	result := first.Results[0]
	if len(result.Position) != 3 || result.Position[0] != 0 || result.Position[1] != 0 || result.Position[2] != 3 {
		t.Errorf("position = %v", result.Position)
	}
	wantHrefs := []string{"h", "", "", "", "ok"}
	if len(result.AiOverviewHrefs) != len(wantHrefs) {
		t.Fatalf("hrefs = %v, want %v", result.AiOverviewHrefs, wantHrefs)
	}
	for i := range wantHrefs {
		if result.AiOverviewHrefs[i] != wantHrefs[i] {
			t.Errorf("hrefs = %v, want %v", result.AiOverviewHrefs, wantHrefs)
		}
	}
	if len(result.Results) != 3 || result.Results[0].Question != "q" ||
		result.Results[1].Question != "" || result.Results[2].Question != "" {
		t.Errorf("nested results = %+v", result.Results)
	}
	if got := result.Results[2].Position; len(got) != 1 || got[0] != 3 {
		t.Errorf("nested position = %v", got)
	}

	page, err := readPage([]byte(`{"results":5,"terms":5}`), nil)
	if err != nil || len(page.Results) != 0 {
		t.Errorf("wrong-typed page lists = %+v, err = %v", page, err)
	}
	page, err = readPage([]byte(`{"results":[{"id":"a","terms":["t",7,null]}]}`), nil)
	if err != nil || len(page.Results) != 1 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	if got := page.Results[0].Terms; len(got) != 3 || got[0] != "t" || got[1] != "" || got[2] != "" {
		t.Errorf("terms = %v", got)
	}
}

// TestDecodeRefusesWhatIsNotJSONObjectText checks that the response decoders
// refuse a body that isn't one complete JSON object.
func TestDecodeRefusesWhatIsNotJSONObjectText(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"empty": "", "BOM": "\xEF\xBB\xBF{}", "invalid UTF-8": "{\"id\":\"\xff\"}", "array": "[]", "null": "null",
		"string": `"x"`, "number": "5", "trailing value": "{} {}", "trailing garbage": "{}x", "truncated": `{"id":`,
		"blank": " \n\t",
	} {
		if _, err := readSearch([]byte(body), nil); !errors.Is(err, errDecode) {
			t.Errorf("%s: err = %v", name, err)
		}
		if _, err := readAccount([]byte(body), nil); !errors.Is(err, errDecode) {
			t.Errorf("%s account: err = %v", name, err)
		}
		if _, err := readPage([]byte(body), nil); !errors.Is(err, errDecode) {
			t.Errorf("%s page: err = %v", name, err)
		}
	}
	for name, body := range map[string]string{
		"null": "null", "array": "[]", "trailing value": "{} {}", "trailing garbage": "{}x",
	} {
		if _, err := readWebhook([]byte(body)); !errors.Is(err, errWebhookBody) {
			t.Errorf("webhook %s: err = %v", name, err)
		}
	}
	if _, err := readWebhook([]byte("\xEF\xBB\xBF{}")); !errors.Is(err, errWebhookBody) {
		t.Errorf("a webhook body with a BOM: err = %v", err)
	}
}
