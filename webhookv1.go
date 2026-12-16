package alsoasked

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
)

// errWebhookBody is an authentic webhook body that can't be decoded.
var errWebhookBody = errors.New("alsoasked: the webhook body can't be decoded")

// canonical returns a JSON value as text with sorted keys, so equal values
// compare equal whatever their key order or number spelling.
func canonical(v any) string {
	var out strings.Builder
	writeCanonical(&out, v)
	return out.String()
}

func writeCanonical(out *strings.Builder, v any) {
	switch value := v.(type) {
	case []any:
		out.WriteByte('[')
		for i, item := range value {
			if i > 0 {
				out.WriteByte(',')
			}
			writeCanonical(out, item)
		}
		out.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		out.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			out.WriteString(strconv.Quote(key))
			out.WriteByte(':')
			writeCanonical(out, value[key])
		}
		out.WriteByte('}')
	case json.Number:
		if f, err := strconv.ParseFloat(value.String(), 64); err == nil &&
			!math.IsInf(f, 0) && !math.IsNaN(f) {
			out.WriteString(strconv.FormatFloat(f, 'g', -1, 64))
		} else {
			out.WriteString(value.String())
		}
	case string:
		out.WriteString(strconv.Quote(value))
	case bool:
		out.WriteString(strconv.FormatBool(value))
	default:
		out.WriteString("null")
	}
}

// childResults returns a result's child results.
func childResults(result map[string]any) []map[string]any {
	var out []map[string]any
	list, ok := result["results"].([]any)
	if !ok {
		return out
	}
	for _, item := range list {
		if object, ok := item.(map[string]any); ok {
			out = append(out, object)
		}
	}
	return out
}

// descendants returns a result's strict descendants in pre-order.
func descendants(result map[string]any) []map[string]any {
	var out []map[string]any
	for _, child := range childResults(result) {
		out = append(out, child)
		out = append(out, descendants(child)...)
	}
	return out
}

// subtreeSize returns the number of results in a result's subtree, itself
// included.
func subtreeSize(result map[string]any) int {
	size := 1
	for _, child := range childResults(result) {
		size += subtreeSize(child)
	}
	return size
}

// v1Kept reports which top-level results are real. A live v1 body repeats each
// child result at the top level with its subtree; a sandbox one doesn't, so
// copies are removed only when present, by multiset subtraction. The top-level
// results are taken from the largest subtree down, and among equal sizes from
// the last listed back: one whose whole subtree equals a strict descendant
// that a kept root still owes is a copy, which pays that one occurrence; any
// other is a root, which owes each of its strict descendants once.
func v1Kept(results []any) []bool {
	type entry struct {
		index       int
		size        int
		key         string
		descendants []string
	}
	order := make([]entry, len(results))
	for i, item := range results {
		result, ok := item.(map[string]any)
		if !ok {
			return make([]bool, len(results))
		}
		order[i] = entry{index: i, size: subtreeSize(result), key: canonical(result)}
		for _, descendant := range descendants(result) {
			order[i].descendants = append(order[i].descendants, canonical(descendant))
		}
	}
	slices.SortFunc(order, func(a, b entry) int {
		return cmp.Or(cmp.Compare(b.size, a.size), cmp.Compare(b.index, a.index))
	})
	owed := make(map[string]int)
	kept := make([]bool, len(results))
	for i := range kept {
		kept[i] = true
	}
	for _, e := range order {
		if owed[e.key] > 0 {
			owed[e.key]--
			kept[e.index] = false
			continue
		}
		for _, descendant := range e.descendants {
			owed[descendant]++
		}
	}
	return kept
}

// v1KeptForQueries reads the raw v1 body's queries and computes the top-level
// result flags for each query.
func v1KeptForQueries(raw []byte, wireQueries []wireQuery) ([][]bool, error) {
	kepts := make([][]bool, len(wireQueries))
	needed := false
	for i := range wireQueries {
		if len(wireQueries[i].Results.items) > 0 {
			needed = true
		}
	}
	if !needed {
		return kepts, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var body map[string]any
	if err := decoder.Decode(&body); err != nil {
		return nil, errWebhookBody
	}
	queries, ok := body["queries"].([]any)
	if !ok || len(queries) != len(wireQueries) {
		return nil, errWebhookBody
	}
	for i, item := range queries {
		query, ok := item.(map[string]any)
		if !ok {
			return nil, errWebhookBody
		}
		results, ok := query["results"].([]any)
		if !ok {
			results = nil
		}
		if results == nil && len(wireQueries[i].Results.items) != 0 {
			return nil, errWebhookBody
		}
		if len(results) != len(wireQueries[i].Results.items) {
			return nil, errWebhookBody
		}
		kepts[i] = v1Kept(results)
	}
	return kepts, nil
}

// mapRebuilt maps results with positions rebuilt from the tree: the kept
// results of the top level, numbered from 1, and every result below them. kept
// is nil for a level where all are kept.
func mapRebuilt(wire []wireResult, kept []bool, parent []int) []Result {
	out := make([]Result, 0, len(wire))
	for i := range wire {
		if len(kept) != 0 && !kept[i] {
			continue
		}
		position := append(append(make([]int, 0, len(parent)+1), parent...), len(out)+1)
		out = append(out, mapResult(&wire[i], position, mapRebuilt(wire[i].Results.items, nil, position)))
	}
	return out
}

// v1Queries maps the queries of a v1 body: each query's status comes from its
// results (v1 can't tell error from no_results, so a query without results
// has no status), and positions are rebuilt.
func v1Queries(wire []wireQuery, kepts [][]bool) []Query {
	out := make([]Query, len(wire))
	for i := range wire {
		w := &wire[i]
		var kept []bool
		if i < len(kepts) {
			kept = kepts[i]
		}
		results := mapRebuilt(w.Results.items, kept, nil)
		out[i] = Query{
			Term:             w.Term.s,
			LanguageFallback: w.LanguageFallback.ptr(),
			RegionFallback:   w.RegionFallback.ptr(),
			Results:          results,
		}
		if len(results) > 0 {
			out[i].Status = "success"
		}
	}
	return out
}

// v1Normalised returns the queries of a v1 body, which has no event_id, and
// whether the body sent them. The queries are kept whenever the search's
// status is success, the one status the server lists v1 queries for; for any
// other status they are null when the wire's are null and empty otherwise, so
// IsComplete reads the same as for the v1.1 body. A body whose queries or
// results aren't lists of objects can't be normalised.
func v1Normalised(wire *wireWebhook, raw []byte) (queries []Query, sent bool, err error) {
	switch {
	case wire.Queries.bad:
		return nil, false, errWebhookBody
	case wire.Status.ok && wire.Status.s == "success":
		kepts, keptErr := v1KeptForQueries(raw, wire.Queries.items)
		if keptErr != nil {
			return nil, false, keptErr
		}
		return v1Queries(wire.Queries.items, kepts), true, nil
	case wire.Queries.sent:
		return []Query{}, true, nil
	}
	return []Query{}, false, nil
}
