package alsoasked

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
	"time"
)

const (
	// cfConformanceDir is the conformance repository, a submodule. The runner
	// never reads fixtures from the module cache, whose zips hold no
	// submodule files.
	cfConformanceDir = "conformance"
	// cfLanguageName is this SDK's name in the manifest.
	cfLanguageName = "go"
	// cfDefaultClockStart is the epoch of a scenario without a clock:
	// 2026-12-01T12:00:00Z.
	cfDefaultClockStart = 1796126400
	// cfSandboxKey and cfLiveKey are the placeholder keys of CONTRACT.md.
	cfSandboxKey = "aa-sandbox-conformance0000000000000000000000000000"
	cfLiveKey    = "aa-live-conformance0000000000000000000000000000"
)

// cfCaseEntry is one named case of a scenario in the manifest.
type cfCaseEntry struct {
	name     string
	onlyFor  []string
	requires string
}

// cfScenarioEntry is a scenario of the manifest.
type cfScenarioEntry struct {
	id       string
	file     string
	tags     []string
	onlyFor  []string
	requires string
	cases    []cfCaseEntry
	// controlKey is the expectation key a negative control gets wrong.
	controlKey string
}

// cfVectorEntry is a webhook vector of the manifest.
type cfVectorEntry struct {
	name    string
	onlyFor []string
}

// cfCondition is a runtime cfCondition of the manifest.
type cfCondition struct {
	requires  string
	passes    []string
	languages []string
}

// cfManifest is the scenario cfManifest of the pinned contract.
type cfManifest struct {
	count      int
	scenarios  []cfScenarioEntry
	vectors    []cfVectorEntry
	conditions []cfCondition
}

// hasTag reports whether the scenario carries the tag.
func (e cfScenarioEntry) hasTag(tag string) bool {
	return slices.Contains(e.tags, tag)
}

// cfForGo reports whether a language filter lets Go run: absent means all
// six.
func cfForGo(onlyFor []string) bool {
	return len(onlyFor) == 0 || slices.Contains(onlyFor, cfLanguageName)
}

// cfScenarioKey is a result's key: the id, or id#case.
func cfScenarioKey(id, caseName string) string {
	if caseName == "" {
		return id
	}
	return id + "#" + caseName
}

// cfRunItem is one scenario or case a Go runner reports.
type cfRunItem struct {
	entry    cfScenarioEntry
	caseName string
	// requires holds the scenario's and the case's runtime conditions.
	requires []string
}

// key is the item's results key.
func (r cfRunItem) key() string {
	return cfScenarioKey(r.entry.id, r.caseName)
}

// cfLoadManifest reads scenarios/manifest.json.
func cfLoadManifest() (*cfManifest, error) {
	raw, err := cfReadJSONFile(filepath.Join(cfConformanceDir, "scenarios", "manifest.json"))
	if err != nil {
		return nil, err
	}
	root := cfAsObject(raw)
	count, _ := cfAsInt(root["count"])
	result := &cfManifest{count: count}
	for _, item := range cfAsList(root["scenarios"]) {
		object := cfAsObject(item)
		entry := cfScenarioEntry{
			id:         cfAsString(object["id"]),
			file:       cfAsString(object["file"]),
			tags:       cfAsStrings(object["tags"]),
			onlyFor:    cfAsStrings(object["onlyFor"]),
			requires:   cfAsString(object["requires"]),
			controlKey: cfAsString(object["negativeControlKey"]),
		}
		for _, raw := range cfAsList(object["cases"]) {
			caseObject := cfAsObject(raw)
			entry.cases = append(entry.cases, cfCaseEntry{
				name:     cfAsString(caseObject["name"]),
				onlyFor:  cfAsStrings(caseObject["onlyFor"]),
				requires: cfAsString(caseObject["requires"]),
			})
		}
		result.scenarios = append(result.scenarios, entry)
	}
	for _, item := range cfAsList(root["vectors"]) {
		object := cfAsObject(item)
		result.vectors = append(result.vectors, cfVectorEntry{
			name:    cfAsString(object["name"]),
			onlyFor: cfAsStrings(object["onlyFor"]),
		})
	}
	for _, item := range cfAsList(root["conditions"]) {
		object := cfAsObject(item)
		result.conditions = append(result.conditions, cfCondition{
			requires:  cfAsString(object["requires"]),
			passes:    cfAsStrings(object["passes"]),
			languages: cfAsStrings(object["languages"]),
		})
	}
	return result, nil
}

// items lists the scenarios and cases Go reports.
func (m *cfManifest) items() []cfRunItem {
	var items []cfRunItem
	for index := range m.scenarios {
		entry := m.scenarios[index]
		if !cfForGo(entry.onlyFor) {
			continue
		}
		if len(entry.cases) == 0 {
			items = append(items, cfRunItem{entry: entry, requires: cfNonEmpty(entry.requires)})
			continue
		}
		for _, one := range entry.cases {
			if cfForGo(one.onlyFor) {
				items = append(items, cfRunItem{
					entry: entry, caseName: one.name,
					requires: cfNonEmpty(entry.requires, one.requires),
				})
			}
		}
	}
	return items
}

// cfNonEmpty drops the empty strings.
func cfNonEmpty(values ...string) []string {
	var out []string
	for _, value := range values {
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

// goVectors lists the webhook vectors that Go runs, sorted by name.
func (m *cfManifest) goVectors() []string {
	var names []string
	for _, entry := range m.vectors {
		if cfForGo(entry.onlyFor) {
			names = append(names, entry.name)
		}
	}
	slices.Sort(names)
	return names
}

// fixturesPresent counts the manifest's scenario files that exist, and the
// vectors.
func (m *cfManifest) fixturesPresent() (scenarios, vectors int) {
	for index := range m.scenarios {
		if _, err := os.Stat(filepath.Join(cfConformanceDir, m.scenarios[index].file)); err == nil {
			scenarios++
		}
	}
	for _, entry := range m.vectors {
		if _, err := os.Stat(cfVectorPath(entry.name)); err == nil {
			vectors++
		}
	}
	return scenarios, vectors
}

// cfManifestOnce loads the manifest a single time per test binary.
var cfManifestOnce = sync.OnceValues(cfLoadManifest)

// cfLoadScenario reads a scenario with one of its cases merged over it, as
// merge_case in mock/server.py does.
func cfLoadScenario(entry cfScenarioEntry, caseName string) (cfJSONObject, error) {
	raw, err := cfReadJSONFile(filepath.Join(cfConformanceDir, entry.file))
	if err != nil {
		return nil, err
	}
	scenario := cfAsObject(raw)
	if caseName == "" {
		return scenario, nil
	}
	chosen := cfAsObject(cfAsObject(scenario["cases"])[caseName])
	if chosen == nil {
		return nil, fmt.Errorf("scenario %s has no case %s", entry.id, caseName)
	}
	merged := cfJSONObject{}
	for key, value := range scenario {
		if key != "cases" {
			merged[key] = value
		}
	}
	if client := cfAsObject(chosen["client"]); client != nil {
		base := cfJSONObject{}
		maps.Copy(base, cfAsObject(scenario["client"]))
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

// cfVectorPath is the file of a webhook vector.
func cfVectorPath(name string) string {
	return filepath.Join(cfConformanceDir, "webhooks", "vectors", name+".json")
}

// cfLoadVector reads a webhook vector.
func cfLoadVector(name string) (cfJSONObject, error) {
	raw, err := cfReadJSONFile(cfVectorPath(name))
	if err != nil {
		return nil, err
	}
	return cfAsObject(raw), nil
}

// cfContractVersion reads the contract tag from "Contract version:" of
// CONTRACT.md.
func cfContractVersion() (string, error) {
	data, err := os.ReadFile(filepath.Join(cfConformanceDir, "CONTRACT.md"))
	if err != nil {
		return "", fmt.Errorf("read the contract: %w", err)
	}
	match := regexp.MustCompile("Contract version: `(contract-v\\d[^`]*)`").FindSubmatch(data)
	if match == nil {
		return "", fmt.Errorf("%s/CONTRACT.md has no contract version line", cfConformanceDir)
	}
	return string(match[1]), nil
}

// cfNames holds the Go symbols of the names table and the call forms.
type cfNames struct {
	symbols   map[string]string
	callForms map[string]string
}

// cfLoadNames reads contract/names.json and contract/errors.json for Go.
func cfLoadNames() (*cfNames, error) {
	result := &cfNames{symbols: map[string]string{}, callForms: map[string]string{}}
	raw, err := cfReadJSONFile(filepath.Join(cfConformanceDir, "contract", "names.json"))
	if err != nil {
		return nil, err
	}
	for _, row := range cfAsList(cfAsObject(raw)["rows"]) {
		object := cfAsObject(row)
		cell := cfAsObject(cfAsObject(object["cells"])[cfLanguageName])
		if symbol := cfAsString(cell["symbol"]); symbol != "" {
			// The last dotted part: alsoasked.Client.PerformSearch is PerformSearch.
			result.symbols[cfAsString(object["id"])] = symbol[strings.LastIndex(symbol, ".")+1:]
		}
	}
	errorsRaw, err := cfReadJSONFile(filepath.Join(cfConformanceDir, "contract", "errors.json"))
	if err != nil {
		return nil, err
	}
	for name, forms := range cfAsObject(cfAsObject(errorsRaw)["callForms"]) {
		if form := cfAsString(cfAsObject(forms)[cfLanguageName]); form != "" {
			result.callForms[name] = form
		}
	}
	return result, nil
}

// cfNamesOnce loads the names a single time per test binary.
var cfNamesOnce = sync.OnceValues(cfLoadNames)

var cfPlaceholderPattern = regexp.MustCompile(`\{([A-Za-z]+(?:\.[A-Za-z0-9_]+)*)\}`)

// cfFill replaces the {concept} and {call.name} placeholders of a message
// part with this SDK's names and the given values.
func cfFill(text string, values map[string]string) string {
	table, err := cfNamesOnce()
	if err != nil {
		return text
	}
	return cfPlaceholderPattern.ReplaceAllStringFunc(text, func(whole string) string {
		name := whole[1 : len(whole)-1]
		if value, ok := values[name]; ok {
			return value
		}
		if form, ok := table.callForms[strings.TrimPrefix(name, "call.")]; ok && strings.HasPrefix(name, "call.") {
			return cfFill(form, values)
		}
		if symbol, ok := table.symbols[name]; ok {
			return symbol
		}
		return whole
	})
}

// cfAPIKeyOf is the API key a scenario's client sends, or "" without one.
func cfAPIKeyOf(scenario cfJSONObject) string {
	client := cfAsObject(scenario["client"])
	key := cfAsString(client["apiKey"])
	if key == "" {
		key = cfAsString(cfAsObject(client["env"])["ALSOASKED_API_KEY"])
	}
	switch key {
	case "$sandboxKey":
		return cfSandboxKey
	case "$liveKey":
		return cfLiveKey
	default:
		return key
	}
}

// cfStartOf is the scenario's clock start as a time, defaulting to
// 2026-12-01T12:00:00Z.
func cfStartOf(scenario cfJSONObject) (time.Time, error) {
	text := cfAsString(cfAsObject(scenario["clock"])["start"])
	if text == "" {
		return time.Unix(cfDefaultClockStart, 0).UTC(), nil
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}, fmt.Errorf("clock start %q: %w", text, err)
	}
	return parsed.UTC(), nil
}

// cfReplyBody returns the bytes of a scripted reply's body.
func cfReplyBody(reply cfJSONObject) ([]byte, error) {
	body := cfAsObject(reply["body"])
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
		return []byte(cfAsString(text)), nil
	}
	if file := cfAsString(body["file"]); file != "" {
		return cfReadBodyFile(file)
	}
	generated := cfAsObject(body["generated"])
	size, _ := cfAsInt(generated["bytes"])
	switch cfAsString(generated["kind"]) {
	case "filler-html":
		text := "<html><body>" + strings.Repeat("<p>Bad gateway.</p>", size/19+1)
		return []byte(text[:size]), nil
	case "filler-bytes":
		return []byte(strings.Repeat("x", size)), nil
	default:
		terms, _ := cfAsInt(generated["terms"])
		depth, _ := cfAsInt(generated["depth"])
		return cfGeneratedSearch(max(terms, 1), max(depth, 1)), nil
	}
}

// cfReadBodyFile reads a byte-exact body under scenarios/, decoding .b64
// files.
func cfReadBodyFile(file string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(cfConformanceDir, "scenarios", file)) //nolint:gosec // A fixture of the submodule.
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

// cfGeneratedSearch builds a search body with the given number of terms and
// depth.
func cfGeneratedSearch(terms, depth int) []byte {
	var build func(position []int, level int) cfJSONObject
	build = func(position []int, level int) cfJSONObject {
		var children []any
		if level < depth {
			for index := 1; index <= 3; index++ {
				children = append(children, build(append(slices.Clone(position), index), level+1))
			}
		}
		return cfJSONObject{
			"question": "Generated question?", "position": position,
			"answer_excerpt": strings.Repeat("x", 100), "answer_href": "https://example.com/answer",
			"answer_page_title": "Example", "ai_overview": false,
			"ai_overview_hrefs": []any{}, "ai_overview_page_titles": []any{}, "results": children,
		}
	}
	var queries []any
	for index := range terms {
		queries = append(queries, cfJSONObject{
			"term": fmt.Sprintf("generated term %d", index), "status": "success",
			"language_fallback": false, "region_fallback": false,
			"results": []any{build([]int{1}, 1)},
		})
	}
	encoded, err := json.Marshal(cfJSONObject{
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
