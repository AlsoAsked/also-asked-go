package alsoasked

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

// cfTaggedNumber reads a {"$number": "NaN"} style tag.
func cfTaggedNumber(value any) (float64, bool) {
	switch cfAsString(cfAsObject(value)["$number"]) {
	case "NaN":
		return math.NaN(), true
	case "Infinity":
		return math.Inf(1), true
	case "-Infinity":
		return math.Inf(-1), true
	default:
		return 0, false
	}
}

// cfNumberArg reads a number or a tagged number.
func cfNumberArg(value any) (float64, bool) {
	if number, ok := cfTaggedNumber(value); ok {
		return number, true
	}
	return cfAsFloat(value)
}

// cfDurationArg reads a {"seconds": n} duration with the runner's own
// arithmetic.
func cfDurationArg(value any) (time.Duration, bool) {
	object := cfAsObject(value)
	if object == nil || !cfHas(object, "seconds") {
		return 0, false
	}
	seconds, ok := cfNumberArg(object["seconds"])
	if !ok {
		return 0, false
	}
	return cfSecondsOf(seconds), true
}

// cfBindingResolver resolves a $ref to the value an earlier step produced.
type cfBindingResolver func(ref string) (any, bool)

// cfResolveBindings replaces every {"$ref": ...} in a value with what it
// names.
func cfResolveBindings(value any, resolve cfBindingResolver) (any, error) {
	switch typed := value.(type) {
	case cfJSONObject:
		if ref, ok := typed["$ref"]; ok && len(typed) == 1 {
			resolved, found := resolve(cfAsString(ref))
			if !found {
				return nil, fmt.Errorf("a binding to a value no step produced: %s", cfAsString(ref))
			}
			return resolved, nil
		}
		out := cfJSONObject{}
		for key, item := range typed {
			resolved, err := cfResolveBindings(item, resolve)
			if err != nil {
				return nil, err
			}
			out[key] = resolved
		}
		return out, nil
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			resolved, err := cfResolveBindings(item, resolve)
			if err != nil {
				return nil, err
			}
			out = append(out, resolved)
		}
		return out, nil
	default:
		return value, nil
	}
}

// cfTermsArg reads the terms argument: a list, or a bare string, which is
// one term.
func cfTermsArg(value any) []string {
	if text, ok := value.(string); ok {
		return []string{text}
	}
	return cfAsStrings(value)
}

// cfSearchOptionsArg builds SearchOptions from the arguments, nil when the
// call sets none of them.
func cfSearchOptionsArg(args cfJSONObject) (*SearchOptions, error) {
	var options SearchOptions
	set := false
	if value, ok := args["language"]; ok {
		options.Language, set = Language(cfAsString(value)), true
	}
	if value, ok := args["region"]; ok {
		options.Region, set = Region(cfAsString(value)), true
	}
	if value, ok := args["depth"]; ok {
		depth, isInt := cfAsInt(value)
		if !isInt {
			return nil, fmt.Errorf("depth %s isn't an integer", cfShow(value))
		}
		options.Depth, set = &depth, true
	}
	if value, ok := args["fresh"]; ok {
		flag := cfAsBool(value)
		options.Fresh, set = &flag, true
	}
	if value, ok := args["notifyWebhooks"]; ok {
		flag := cfAsBool(value)
		options.NotifyWebhooks, set = &flag, true
	}
	if value, ok := args["idempotencyKey"]; ok {
		options.IdempotencyKey, set = cfAsString(value), true
	}
	if value, ok := args["coordinates"]; ok {
		pair := cfAsObject(value)
		latitude, latOK := cfNumberArg(pair["latitude"])
		longitude, lonOK := cfNumberArg(pair["longitude"])
		if !latOK || !lonOK {
			return nil, fmt.Errorf("coordinates %s aren't numbers", cfShow(value))
		}
		options.Coordinates, set = &Coordinates{Latitude: latitude, Longitude: longitude}, true
	}
	if !set {
		return nil, nil //nolint:nilnil // No option is set: the call takes a nil *SearchOptions.
	}
	return &options, nil
}

// cfWaitOptionsArg builds the wait options of a call.
func cfWaitOptionsArg(args cfJSONObject) ([]WaitOption, error) {
	value, ok := args["waitTimeout"]
	if !ok {
		return nil, nil
	}
	timeout, isDuration := cfDurationArg(value)
	if !isDuration {
		return nil, fmt.Errorf("waitTimeout %s isn't a duration", cfShow(value))
	}
	return []WaitOption{WithWaitTimeout(timeout)}, nil
}

// cfKnownArgs lists the arguments each call accepts, so an unknown one fails
// the run.
var cfKnownArgs = map[string][]string{
	"op.performSearch": {
		"terms", "waitTimeout", "idempotencyKey", "deadline", "language", "region", "depth", "fresh",
		"notifyWebhooks", "coordinates",
	},
	"op.startSearch":       {"terms", "idempotencyKey", "deadline", "language", "region", "depth", "fresh", "notifyWebhooks", "coordinates"},
	"op.getAccount":        {"deadline"},
	"op.getSearch":         {"searchId", "deadline"},
	"op.deleteSearch":      {"searchId", "deadline"},
	"op.listSearches":      {"page", "count", "deadline"},
	"helper.waitForSearch": {"searchId", "waitTimeout", "deadline"},
	"helper.iterateSearches": {
		"page", "count", "deadline",
	},
	"helper.newIdempotencyKey":     nil,
	"helper.sampleWebhookBody":     nil,
	"helper.signWebhookForTesting": {"vector"},
	"helper.verifyWebhook":         {"vector"},
	"helper.verifyWebhook.request": {"vector"},
	"method.close":                 nil,
}

// cfCheckArgs fails on a call or an argument the runner doesn't know.
func cfCheckArgs(call string, args cfJSONObject) error {
	known, ok := cfKnownArgs[call]
	if !ok {
		return fmt.Errorf("unknown call %s", call)
	}
	for _, name := range cfSortedKeys(args) {
		found := false
		for _, candidate := range known {
			found = found || candidate == name
		}
		if !found {
			return fmt.Errorf("call %s has an unknown argument %s", call, name)
		}
	}
	return nil
}

// cfIntArg reads a page or count argument; a missing one is 0, which the SDK
// leaves out.
func cfIntArg(args cfJSONObject, name string) (int, error) {
	value, ok := args[name]
	if !ok {
		return 0, nil
	}
	number, isInt := cfAsInt(value)
	if !isInt {
		return 0, fmt.Errorf("%s %s isn't an integer", name, cfShow(value))
	}
	return number, nil
}

// cfInvoke runs one call of a step against the client and returns what the
// SDK returned.
func cfInvoke(ctx context.Context, client *Client, call string, args cfJSONObject) (any, error) {
	if err := cfCheckArgs(call, args); err != nil {
		return nil, err
	}
	switch call {
	case "op.performSearch", "op.startSearch":
		return cfInvokeSearch(ctx, client, call, args)
	case "op.getAccount":
		return client.GetAccount(ctx)
	case "op.getSearch":
		return client.GetSearch(ctx, cfAsString(args["searchId"]))
	case "op.deleteSearch":
		return client.DeleteSearch(ctx, cfAsString(args["searchId"]))
	case "op.listSearches":
		page, pageErr := cfIntArg(args, "page")
		count, countErr := cfIntArg(args, "count")
		if err := errors.Join(pageErr, countErr); err != nil {
			return nil, err
		}
		return client.ListSearches(ctx, page, count)
	case "helper.waitForSearch":
		options, err := cfWaitOptionsArg(args)
		if err != nil {
			return nil, err
		}
		return client.WaitForSearch(ctx, cfAsString(args["searchId"]), options...)
	case "helper.iterateSearches":
		return cfInvokeIterate(ctx, client, args)
	case "helper.newIdempotencyKey":
		return client.NewIdempotencyKey(), nil
	case "method.close":
		return nil, client.Close()
	default:
		return cfInvokeHelper(call, args)
	}
}

func cfInvokeSearch(ctx context.Context, client *Client, call string, args cfJSONObject) (any, error) {
	options, err := cfSearchOptionsArg(args)
	if err != nil {
		return nil, err
	}
	terms := cfTermsArg(args["terms"])
	if call == "op.startSearch" {
		return client.StartSearch(ctx, terms, options)
	}
	waits, err := cfWaitOptionsArg(args)
	if err != nil {
		return nil, err
	}
	return client.PerformSearch(ctx, terms, options, waits...)
}

func cfInvokeIterate(ctx context.Context, client *Client, args cfJSONObject) (any, error) {
	page, pageErr := cfIntArg(args, "page")
	count, countErr := cfIntArg(args, "count")
	if err := errors.Join(pageErr, countErr); err != nil {
		return nil, err
	}
	var items []*SearchSummary
	for item, err := range client.IterateSearches(ctx, page, count) {
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// cfInvokeHelper runs the helpers that need no client: the webhook helpers.
func cfInvokeHelper(call string, args cfJSONObject) (any, error) {
	switch call {
	case "helper.sampleWebhookBody":
		sum := sha256.Sum256(alsoaskedtest.SampleWebhookBody())
		return cfJSONObject{"sha256": hex.EncodeToString(sum[:])}, nil
	case "helper.signWebhookForTesting":
		vector, err := cfLoadVector(cfAsString(args["vector"]))
		if err != nil {
			return nil, err
		}
		return cfSignedHeaders(vector)
	default:
		vector, err := cfLoadVector(cfAsString(args["vector"]))
		if err != nil {
			return nil, err
		}
		form := "raw"
		if call == "helper.verifyWebhook.request" || !cfHasForm(vector, "raw") {
			form = "request"
		}
		outcome := cfRunVector(vector, form)
		return outcome.event, outcome.err
	}
}

// cfSignedHeaders signs a vector's body as the test helper does.
func cfSignedHeaders(vector cfJSONObject) (http.Header, error) {
	body, err := cfVectorBody(vector)
	if err != nil {
		return nil, err
	}
	timestamp, ok := cfAsFloat(cfAsObject(vector["signedWith"])["signedTimestamp"])
	if !ok {
		if text := cfAsString(cfAsObject(vector["signedWith"])["signedTimestamp"]); text != "" {
			var parsed float64
			if _, scanErr := fmt.Sscan(text, &parsed); scanErr == nil {
				timestamp, ok = parsed, true
			}
		}
	}
	if !ok {
		timestamp, _ = cfAsFloat(vector["now"])
	}
	return alsoaskedtest.SignWebhookForTesting(body, cfAsString(vector["signingKey"]), time.Unix(int64(timestamp), 0)), nil
}

// cfPanicError is what a call that panicked returns to the runner.
type cfPanicError struct {
	value any
}

// Error describes the panic.
func (e *cfPanicError) Error() string {
	return fmt.Sprintf("panic: %v", e.value)
}

// cfSafeInvoke runs a call and turns a panic into an error: a stub's
// "not implemented" or an SDK bug fails its scenario, never the test binary.
func cfSafeInvoke(ctx context.Context, client *Client, call string, args cfJSONObject) (value any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			value, err = nil, &cfPanicError{value: recovered}
		}
	}()
	return cfInvoke(ctx, client, call, args)
}

// cfVirtualDeadlineContext reports a deadline on the virtual clock.
// Cancelling the context it wraps reports [context.Canceled], never
// DeadlineExceeded, which is why the SDK compares its own clock with
// Deadline() (CONTRACT.md, "Scenario sources").
type cfVirtualDeadlineContext struct {
	context.Context //nolint:containedctx // A context wrapper that only overrides Deadline.

	deadline time.Time
}

// Deadline returns the virtual deadline.
func (c cfVirtualDeadlineContext) Deadline() (time.Time, bool) {
	return c.deadline, true
}
