package alsoasked_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// conformanceDir is the conformance repository, a submodule. The runner
	// never reads fixtures from the module cache, whose zips hold no
	// submodule files.
	conformanceDir = "conformance"
	// languageName is this SDK's name in the manifest.
	languageName = "go"
	// defaultClockStart is the epoch of a scenario without a clock:
	// 2026-12-01T12:00:00Z.
	defaultClockStart = 1796126400
	// sandboxKey and liveKey are the placeholder keys of CONTRACT.md.
	sandboxKey = "aa-sandbox-conformance0000000000000000000000000000"
	liveKey    = "aa-live-conformance0000000000000000000000000000"
)

// caseEntry is one named case of a scenario in the manifest.
type caseEntry struct {
	name     string
	onlyFor  []string
	requires string
}

// scenarioEntry is a scenario of the manifest.
type scenarioEntry struct {
	id       string
	file     string
	tags     []string
	onlyFor  []string
	requires string
	cases    []caseEntry
	// controlKey is the expectation key a negative control gets wrong.
	controlKey string
}

// vectorEntry is a webhook vector of the manifest.
type vectorEntry struct {
	name    string
	onlyFor []string
}

// condition is a runtime condition of the manifest.
type condition struct {
	requires  string
	passes    []string
	languages []string
}

// manifest is the scenario manifest of the pinned contract.
type manifest struct {
	count      int
	scenarios  []scenarioEntry
	vectors    []vectorEntry
	conditions []condition
}

// hasTag reports whether the scenario carries the tag.
func (e scenarioEntry) hasTag(tag string) bool {
	return slices.Contains(e.tags, tag)
}

// forGo reports whether a language filter lets Go run: absent means all
// six.
func forGo(onlyFor []string) bool {
	return len(onlyFor) == 0 || slices.Contains(onlyFor, languageName)
}

// scenarioKey is a result's key: the id, or id#case.
func scenarioKey(id, caseName string) string {
	if caseName == "" {
		return id
	}
	return id + "#" + caseName
}

// runItem is one scenario or case a Go runner reports.
type runItem struct {
	entry    scenarioEntry
	caseName string
	// requires holds the scenario's and the case's runtime conditions.
	requires []string
}

// key is the item's results key.
func (r runItem) key() string {
	return scenarioKey(r.entry.id, r.caseName)
}

// loadManifest reads scenarios/manifest.json.
func loadManifest() (*manifest, error) {
	raw, err := readJSONFile(filepath.Join(conformanceDir, "scenarios", "manifest.json"))
	if err != nil {
		return nil, err
	}
	root := asObject(raw)
	count, _ := asInt(root["count"])
	result := &manifest{count: count}
	for _, item := range asList(root["scenarios"]) {
		object := asObject(item)
		entry := scenarioEntry{
			id:         asString(object["id"]),
			file:       asString(object["file"]),
			tags:       asStrings(object["tags"]),
			onlyFor:    asStrings(object["onlyFor"]),
			requires:   asString(object["requires"]),
			controlKey: asString(object["negativeControlKey"]),
		}
		for _, raw := range asList(object["cases"]) {
			caseObject := asObject(raw)
			entry.cases = append(entry.cases, caseEntry{
				name:     asString(caseObject["name"]),
				onlyFor:  asStrings(caseObject["onlyFor"]),
				requires: asString(caseObject["requires"]),
			})
		}
		result.scenarios = append(result.scenarios, entry)
	}
	for _, item := range asList(root["vectors"]) {
		object := asObject(item)
		result.vectors = append(result.vectors, vectorEntry{
			name:    asString(object["name"]),
			onlyFor: asStrings(object["onlyFor"]),
		})
	}
	for _, item := range asList(root["conditions"]) {
		object := asObject(item)
		result.conditions = append(result.conditions, condition{
			requires:  asString(object["requires"]),
			passes:    asStrings(object["passes"]),
			languages: asStrings(object["languages"]),
		})
	}
	return result, nil
}

// items lists the scenarios and cases Go reports.
func (m *manifest) items() []runItem {
	var items []runItem
	for index := range m.scenarios {
		entry := m.scenarios[index]
		if !forGo(entry.onlyFor) {
			continue
		}
		if len(entry.cases) == 0 {
			items = append(items, runItem{entry: entry, requires: nonEmpty(entry.requires)})
			continue
		}
		for _, one := range entry.cases {
			if forGo(one.onlyFor) {
				items = append(items, runItem{
					entry: entry, caseName: one.name,
					requires: nonEmpty(entry.requires, one.requires),
				})
			}
		}
	}
	return items
}

// nonEmpty drops the empty strings.
func nonEmpty(values ...string) []string {
	var out []string
	for _, value := range values {
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

// goVectors lists the webhook vectors that Go runs, sorted by name.
func (m *manifest) goVectors() []string {
	var names []string
	for _, entry := range m.vectors {
		if forGo(entry.onlyFor) {
			names = append(names, entry.name)
		}
	}
	slices.Sort(names)
	return names
}

// fixturesPresent counts the manifest's scenario files that exist, and the
// vectors.
func (m *manifest) fixturesPresent() (scenarios, vectors int) {
	for index := range m.scenarios {
		if _, err := os.Stat(filepath.Join(conformanceDir, m.scenarios[index].file)); err == nil {
			scenarios++
		}
	}
	for _, entry := range m.vectors {
		if _, err := os.Stat(vectorPath(entry.name)); err == nil {
			vectors++
		}
	}
	return scenarios, vectors
}

// manifestOnce loads the manifest a single time per test binary.
var manifestOnce = sync.OnceValues(loadManifest)

// loadScenario reads a scenario with one of its cases merged over it, as
// merge_case in mock/server.py does.
func loadScenario(entry scenarioEntry, caseName string) (jsonObject, error) {
	raw, err := readJSONFile(filepath.Join(conformanceDir, entry.file))
	if err != nil {
		return nil, err
	}
	scenario := asObject(raw)
	if caseName == "" {
		return scenario, nil
	}
	chosen := asObject(asObject(scenario["cases"])[caseName])
	if chosen == nil {
		return nil, fmt.Errorf("scenario %s has no case %s", entry.id, caseName)
	}
	merged := jsonObject{}
	for key, value := range scenario {
		if key != "cases" {
			merged[key] = value
		}
	}
	if client := asObject(chosen["client"]); client != nil {
		base := jsonObject{}
		maps.Copy(base, asObject(scenario["client"]))
		maps.Copy(base, client)
		merged["client"] = base
	}
	for _, key := range []string{"exchanges", "expect", "onlyFor"} {
		if value, ok := chosen[key]; ok {
			merged[key] = value
		}
	}
	return merged, nil
}

// TestRunnerLoadScenarioMergesCaseClientAndReplacesLists checks the case merge:
// the case's client keys merge over the scenario's one level deep, and its
// exchanges, expect and onlyFor replace the scenario's.
func TestRunnerLoadScenarioMergesCaseClientAndReplacesLists(t *testing.T) {
	t.Parallel()
	fixturesAvailable(t)
	entry := scenarioEntry{id: "faults/post-undecodable-2xx-then-replay", file: "scenarios/expanded/faults/post-undecodable-2xx-then-replay.json"}
	parent, err := loadScenario(entry, "")
	if err != nil {
		t.Fatal(err)
	}
	merged, err := loadScenario(entry, "stalled-body")
	if err != nil {
		t.Fatal(err)
	}
	if _, hasCases := merged["cases"]; hasCases {
		t.Error("the merged scenario still has cases")
	}
	client := asObject(merged["client"])
	if asString(client["apiKey"]) != "$sandboxKey" || asObject(client["options"])["baseUrl"] == nil ||
		asObject(client["seams"])["bodyInactivityLimit"] == nil {
		t.Errorf("merged client = %s", show(client))
	}
	if asString(merged["id"]) != "faults/post-undecodable-2xx-then-replay" {
		t.Errorf("id = %q", asString(merged["id"]))
	}
	if !has(merged, "exchanges") || !has(merged, "expect") {
		t.Error("the case didn't replace exchanges/expect")
	}
	caseObject := asObject(asObject(parent["cases"])["stalled-body"])
	if has(caseObject, "exchanges") {
		if show(merged["exchanges"]) != show(caseObject["exchanges"]) {
			t.Error("exchanges weren't replaced by the case's")
		}
	}
	if _, err := loadScenario(entry, "no-such-case"); err == nil {
		t.Error("a missing case was accepted")
	}
}

// vectorPath is the file of a webhook vector.
func vectorPath(name string) string {
	return filepath.Join(conformanceDir, "webhooks", "vectors", name+".json")
}

// loadVector reads a webhook vector.
func loadVector(name string) (jsonObject, error) {
	raw, err := readJSONFile(vectorPath(name))
	if err != nil {
		return nil, err
	}
	return asObject(raw), nil
}

// contractVersion reads the contract tag from "Contract version:" of
// CONTRACT.md.
func contractVersion() (string, error) {
	data, err := os.ReadFile(filepath.Join(conformanceDir, "CONTRACT.md"))
	if err != nil {
		return "", fmt.Errorf("read the contract: %w", err)
	}
	match := regexp.MustCompile("Contract version: `(contract-v\\d[^`]*)`").FindSubmatch(data)
	if match == nil {
		return "", fmt.Errorf("%s/CONTRACT.md has no contract version line", conformanceDir)
	}
	return string(match[1]), nil
}

// names holds the Go symbols of the names table and the call forms.
type names struct {
	symbols   map[string]string
	callForms map[string]string
}

// loadNames reads contract/names.json and contract/errors.json for Go.
func loadNames() (*names, error) {
	result := &names{symbols: map[string]string{}, callForms: map[string]string{}}
	raw, err := readJSONFile(filepath.Join(conformanceDir, "contract", "names.json"))
	if err != nil {
		return nil, err
	}
	for _, row := range asList(asObject(raw)["rows"]) {
		object := asObject(row)
		cell := asObject(asObject(object["cells"])[languageName])
		if symbol := asString(cell["symbol"]); symbol != "" {
			// The last dotted part: alsoasked.Client.PerformSearch is PerformSearch.
			result.symbols[asString(object["id"])] = symbol[strings.LastIndex(symbol, ".")+1:]
		}
	}
	errorsRaw, err := readJSONFile(filepath.Join(conformanceDir, "contract", "errors.json"))
	if err != nil {
		return nil, err
	}
	for name, forms := range asObject(asObject(errorsRaw)["callForms"]) {
		if form := asString(asObject(forms)[languageName]); form != "" {
			result.callForms[name] = form
		}
	}
	return result, nil
}

// namesOnce loads the names a single time per test binary.
var namesOnce = sync.OnceValues(loadNames)

var placeholderPattern = regexp.MustCompile(`\{([A-Za-z]+(?:\.[A-Za-z0-9_]+)*)\}`)

// fill replaces the {concept} and {call.name} placeholders of a message
// part with this SDK's names and the given values.
func fill(text string, values map[string]string) string {
	table, err := namesOnce()
	if err != nil {
		return text
	}
	return placeholderPattern.ReplaceAllStringFunc(text, func(whole string) string {
		name := whole[1 : len(whole)-1]
		if value, ok := values[name]; ok {
			return value
		}
		if form, ok := table.callForms[strings.TrimPrefix(name, "call.")]; ok && strings.HasPrefix(name, "call.") {
			return fill(form, values)
		}
		if symbol, ok := table.symbols[name]; ok {
			return symbol
		}
		return whole
	})
}

// apiKeyOf is the API key a scenario's client sends, or "" without one.
func apiKeyOf(scenario jsonObject) string {
	client := asObject(scenario["client"])
	key := asString(client["apiKey"])
	if key == "" {
		key = asString(asObject(client["env"])["ALSOASKED_API_KEY"])
	}
	switch key {
	case "$sandboxKey":
		return sandboxKey
	case "$liveKey":
		return liveKey
	default:
		return key
	}
}

// startOf is the scenario's clock start as a time, defaulting to
// 2026-12-01T12:00:00Z.
func startOf(scenario jsonObject) (time.Time, error) {
	text := asString(asObject(scenario["clock"])["start"])
	if text == "" {
		return time.Unix(defaultClockStart, 0).UTC(), nil
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}, fmt.Errorf("clock start %q: %w", text, err)
	}
	return parsed.UTC(), nil
}

// replyBody returns the bytes of a scripted reply's body.
func replyBody(reply jsonObject) ([]byte, error) {
	body := asObject(reply["body"])
	if body == nil {
		return nil, nil
	}
	if value, ok := body["json"]; ok {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("encode a reply body: %w", err)
		}
		return encoded, nil
	}
	if text, ok := body["text"]; ok {
		return []byte(asString(text)), nil
	}
	if file := asString(body["file"]); file != "" {
		return readBodyFile(file)
	}
	generated := asObject(body["generated"])
	size, _ := asInt(generated["bytes"])
	switch asString(generated["kind"]) {
	case "filler-html":
		text := "<html><body>" + strings.Repeat("<p>Bad gateway.</p>", size/19+1)
		return []byte(text[:size]), nil
	case "filler-bytes":
		return []byte(strings.Repeat("x", size)), nil
	default:
		terms, _ := asInt(generated["terms"])
		depth, _ := asInt(generated["depth"])
		return generatedSearch(max(terms, 1), max(depth, 1)), nil
	}
}

// readBodyFile reads a byte-exact body under scenarios/, decoding .b64
// files.
func readBodyFile(file string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(conformanceDir, "scenarios", file)) //nolint:gosec // A fixture of the submodule.
	if err != nil {
		return nil, fmt.Errorf("read a body: %w", err)
	}
	if !strings.HasSuffix(file, ".b64") {
		return data, nil
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", file, err)
	}
	return decoded, nil
}

// generatedSearch builds a search body with the given number of terms and
// depth.
func generatedSearch(terms, depth int) []byte {
	var build func(position []int, level int) jsonObject
	build = func(position []int, level int) jsonObject {
		var children []any
		if level < depth {
			for index := 1; index <= 3; index++ {
				children = append(children, build(append(slices.Clone(position), index), level+1))
			}
		}
		return jsonObject{
			"question": "Generated question?", "position": position,
			"answer_excerpt": strings.Repeat("x", 100), "answer_href": "https://example.com/answer",
			"answer_page_title": "Example", "ai_overview": false,
			"ai_overview_hrefs": []any{}, "ai_overview_page_titles": []any{}, "results": children,
		}
	}
	var queries []any
	for index := range terms {
		queries = append(queries, jsonObject{
			"term": fmt.Sprintf("generated term %d", index), "status": "success",
			"language_fallback": false, "region_fallback": false,
			"results": []any{build([]int{1}, 1)},
		})
	}
	encoded, err := json.Marshal(jsonObject{
		"id": "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba", "language": "en", "region": "gb",
		"latitude": 51.5072, "longitude": -0.1276, "status": "success", "deleted": false, "depth": depth,
		"cached": false, "created_at": "2023-01-01T00:00:00+00:00",
		"updated_at": "2023-01-01T00:00:00+00:00", "cached_at": nil, "queries": queries,
	})
	if err != nil {
		return nil
	}
	return encoded
}
