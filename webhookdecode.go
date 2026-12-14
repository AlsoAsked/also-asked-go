package alsoasked

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// errWebhookBody is an authentic webhook body that can't be decoded.
var errWebhookBody = errors.New("alsoasked: the webhook body can't be decoded")

// canonical returns a value as JSON text with sorted keys, so equal values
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
	case jsonObject:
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
		if f, ok := asFloat(value); ok {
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

// childObjects returns a result's child results that are objects.
func childObjects(result jsonObject) []jsonObject {
	var out []jsonObject
	for _, item := range asList(result["results"]) {
		if object, ok := item.(jsonObject); ok {
			out = append(out, object)
		}
	}
	return out
}

// descendantObjects returns a result's descendants in pre-order.
func descendantObjects(result jsonObject) []jsonObject {
	var out []jsonObject
	for _, child := range childObjects(result) {
		out = append(out, child)
		out = append(out, descendantObjects(child)...)
	}
	return out
}

// withPositions rebuilds the positions of results from the tree.
func withPositions(results []jsonObject, parent []int) []any {
	out := make([]any, len(results))
	for i, result := range results {
		position := append(append([]int(nil), parent...), i+1)
		copied := maps.Clone(result)
		numbers := make([]any, len(position))
		for j, n := range position {
			numbers[j] = json.Number(strconv.Itoa(n))
		}
		copied["position"] = numbers
		copied["results"] = withPositions(childObjects(result), position)
		out[i] = copied
	}
	return out
}

// checkedResults returns a list of results, null and absent as empty, and
// refuses anything that isn't a list of objects, at any depth.
func checkedResults(value any) ([]jsonObject, error) {
	if value == nil {
		return nil, nil
	}
	list, ok := value.([]any)
	if !ok {
		return nil, errWebhookBody
	}
	out := make([]jsonObject, len(list))
	for i, item := range list {
		object, isObject := item.(jsonObject)
		if !isObject {
			return nil, errWebhookBody
		}
		if _, err := checkedResults(object["results"]); err != nil {
			return nil, err
		}
		out[i] = object
	}
	return out, nil
}

// subtreeSize returns the number of results in a result's subtree, itself
// included.
func subtreeSize(result jsonObject) int {
	size := 1
	for _, child := range childObjects(result) {
		size += subtreeSize(child)
	}
	return size
}

// v1Roots keeps the real top-level results of a v1 body. A live v1 body lists
// every child result again at the top level, with its own subtree; a sandbox
// one doesn't, so copies are removed only when present, by multiset
// subtraction. The top-level results are taken from the largest subtree down,
// and among equal sizes from the last listed back: one whose whole subtree
// equals a strict descendant that a kept root still owes is a copy, which pays
// that one occurrence; any other is a root, which owes each of its strict
// descendants once. The roots keep v1's order, and positions are rebuilt from
// the tree.
func v1Roots(results []jsonObject) []any {
	type entry struct {
		index int
		size  int
		key   string
	}
	order := make([]entry, len(results))
	for i, result := range results {
		order[i] = entry{index: i, size: subtreeSize(result), key: canonical(result)}
	}
	slices.SortFunc(order, func(a, b entry) int {
		return cmp.Or(cmp.Compare(b.size, a.size), cmp.Compare(b.index, a.index))
	})
	owed := make(map[string]int)
	copies := make(map[int]bool)
	for _, e := range order {
		if owed[e.key] > 0 {
			owed[e.key]--
			copies[e.index] = true
			continue
		}
		for _, descendant := range descendantObjects(results[e.index]) {
			owed[canonical(descendant)]++
		}
	}
	kept := make([]jsonObject, 0, len(results))
	for i, result := range results {
		if !copies[i] {
			kept = append(kept, result)
		}
	}
	return withPositions(kept, nil)
}

// normaliseV1 rewrites a v1 body into the v1.1 shape the decoder reads: each
// query's status comes from its results (v1 can't tell error from no_results,
// so a query without results has a null status). queries keeps every query
// when the search's status is success, the one status the server lists v1
// queries for; for any other status it is null when the wire's is null and
// empty otherwise, so IsComplete reads the same as for the v1.1 body.
func normaliseV1(body jsonObject) (jsonObject, error) {
	queries := body["queries"]
	var list []any
	if queries != nil {
		var ok bool
		if list, ok = queries.([]any); !ok {
			return nil, errWebhookBody
		}
	}
	normalised := make([]any, len(list))
	for i, item := range list {
		query, ok := item.(jsonObject)
		if !ok {
			return nil, errWebhookBody
		}
		results, err := checkedResults(query["results"])
		if err != nil {
			return nil, err
		}
		roots := v1Roots(results)
		copied := maps.Clone(query)
		copied["status"] = nil
		if len(roots) > 0 {
			copied["status"] = "success"
		}
		copied["results"] = roots
		normalised[i] = copied
	}
	out := maps.Clone(body)
	switch {
	case body["status"] == "success":
		out["queries"] = normalised
	case queries == nil:
		out["queries"] = nil
	default:
		out["queries"] = []any{}
	}
	return out, nil
}

// decodeWebhook decodes an authentic webhook body into its event envelope.
func decodeWebhook(raw []byte) (*WebhookEvent, error) {
	wire, err := parseJSON(raw)
	if err != nil {
		return nil, err
	}
	body, err := requireObject(wire)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"event_id", "id"} {
		if value, present := body[name]; present {
			if _, isString := value.(string); !isString {
				return nil, errWebhookBody
			}
		}
	}
	_, hasEventID := body["event_id"]
	if !hasEventID {
		if body, err = normaliseV1(body); err != nil {
			return nil, err
		}
	}
	search, err := decodeSearch(body, nil)
	if err != nil {
		return nil, err
	}
	event := &WebhookEvent{Format: WebhookFormatV1, Search: *search}
	if hasEventID {
		event.Format = WebhookFormatV11
		event.EventID = asOptionalText(body["event_id"])
		if s := asOptionalText(body["event_type"]); s != nil {
			eventType := WebhookEventType(*s)
			event.Type = &eventType
		}
		if s := asOptionalText(body["environment"]); s != nil {
			environment := Environment(*s)
			event.Environment = &environment
		}
	}
	return event, nil
}
