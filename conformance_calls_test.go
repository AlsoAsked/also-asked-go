package alsoasked_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"

	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

// taggedNumber reads a {"$number": "NaN"} style tag.
func taggedNumber(value any) (float64, bool) {
	switch asString(asObject(value)["$number"]) {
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

// numberArg reads a number or a tagged number.
func numberArg(value any) (float64, bool) {
	if number, ok := taggedNumber(value); ok {
		return number, true
	}
	return asFloat(value)
}

// durationArg reads a {"seconds": n} duration with the runner's own
// arithmetic.
func durationArg(value any) (time.Duration, bool) {
	object := asObject(value)
	if object == nil || !has(object, "seconds") {
		return 0, false
	}
	seconds, ok := numberArg(object["seconds"])
	if !ok {
		return 0, false
	}
	return secondsOf(seconds), true
}

// bindingResolver resolves a $ref to the value an earlier step produced.
type bindingResolver func(ref string) (any, bool)

// resolveBindings replaces every {"$ref": ...} in a value with what it
// names.
func resolveBindings(value any, resolve bindingResolver) (any, error) {
	switch typed := value.(type) {
	case jsonObject:
		if ref, ok := typed["$ref"]; ok && len(typed) == 1 {
			resolved, found := resolve(asString(ref))
			if !found {
				return nil, fmt.Errorf("a binding to a value no step produced: %s", asString(ref))
			}
			return resolved, nil
		}
		out := jsonObject{}
		for key, item := range typed {
			resolved, err := resolveBindings(item, resolve)
			if err != nil {
				return nil, err
			}
			out[key] = resolved
		}
		return out, nil
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			resolved, err := resolveBindings(item, resolve)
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

// termsArg reads the terms argument: a list, or a bare string, which is
// one term.
func termsArg(value any) []string {
	if text, ok := value.(string); ok {
		return []string{text}
	}
	return asStrings(value)
}

// searchOptionsArg builds SearchOptions from the arguments, nil when the
// call sets none of them.
func searchOptionsArg(args jsonObject) (*alsoasked.SearchOptions, error) {
	var options alsoasked.SearchOptions
	set := false
	if value, ok := args["language"]; ok {
		options.Language, set = alsoasked.Language(asString(value)), true
	}
	if value, ok := args["region"]; ok {
		options.Region, set = alsoasked.Region(asString(value)), true
	}
	if value, ok := args["depth"]; ok {
		depth, isInt := asInt(value)
		if !isInt {
			return nil, fmt.Errorf("depth %s isn't an integer", show(value))
		}
		options.Depth, set = &depth, true
	}
	if value, ok := args["fresh"]; ok {
		flag := asBool(value)
		options.Fresh, set = &flag, true
	}
	if value, ok := args["notifyWebhooks"]; ok {
		flag := asBool(value)
		options.NotifyWebhooks, set = &flag, true
	}
	if value, ok := args["idempotencyKey"]; ok {
		options.IdempotencyKey, set = asString(value), true
	}
	if value, ok := args["coordinates"]; ok {
		pair := asObject(value)
		latitude, latOK := numberArg(pair["latitude"])
		longitude, lonOK := numberArg(pair["longitude"])
		if !latOK || !lonOK {
			return nil, fmt.Errorf("coordinates %s aren't numbers", show(value))
		}
		options.Coordinates, set = &alsoasked.Coordinates{Latitude: latitude, Longitude: longitude}, true
	}
	if !set {
		return nil, nil //nolint:nilnil // No option is set: the call takes a nil *SearchOptions.
	}
	return &options, nil
}

// callOptionsArg builds the call options of a call. The wait calls receive the
// wait options, which include every request option.
func callOptionsArg(args jsonObject) (request []alsoasked.RequestOption, wait []alsoasked.WaitOption, err error) {
	if value, ok := args["waitTimeout"]; ok {
		timeout, isDuration := durationArg(value)
		if !isDuration {
			return nil, nil, fmt.Errorf("waitTimeout %s isn't a duration", show(value))
		}
		wait = append(wait, alsoasked.WithWaitTimeout(timeout))
	}
	if value, ok := args["requestTimeout"]; ok {
		timeout, isDuration := durationArg(value)
		if !isDuration {
			return nil, nil, fmt.Errorf("requestTimeout %s isn't a duration", show(value))
		}
		option := alsoasked.WithCallRequestTimeout(timeout)
		request, wait = append(request, option), append(wait, option)
	}
	if value, ok := args["maxRetries"]; ok {
		count, isInt := asInt(value)
		if !isInt {
			return nil, nil, fmt.Errorf("maxRetries %s isn't an integer", show(value))
		}
		option := alsoasked.WithCallMaxRetries(count)
		request, wait = append(request, option), append(wait, option)
	}
	if value, ok := args["maxRetryWait"]; ok {
		timeout, isDuration := durationArg(value)
		if !isDuration {
			return nil, nil, fmt.Errorf("maxRetryWait %s isn't a duration", show(value))
		}
		option := alsoasked.WithCallMaxRetryWait(timeout)
		request, wait = append(request, option), append(wait, option)
	}
	return request, wait, nil
}

// knownArgs lists the arguments each call accepts, so an unknown one fails
// the run.
var knownArgs = map[string][]string{
	"op.performSearch": {
		"terms", "waitTimeout", "idempotencyKey", "deadline", "language", "region", "depth", "fresh",
		"notifyWebhooks", "coordinates", "requestTimeout", "maxRetries", "maxRetryWait",
	},
	"op.startSearch": {
		"terms", "idempotencyKey", "deadline", "language", "region", "depth", "fresh", "notifyWebhooks",
		"coordinates", "requestTimeout", "maxRetries", "maxRetryWait",
	},
	"op.getAccount":        {"deadline", "requestTimeout", "maxRetries", "maxRetryWait"},
	"op.getSearch":         {"searchId", "deadline", "requestTimeout", "maxRetries", "maxRetryWait"},
	"op.deleteSearch":      {"searchId", "deadline", "requestTimeout", "maxRetries", "maxRetryWait"},
	"op.listSearches":      {"page", "count", "deadline", "requestTimeout", "maxRetries", "maxRetryWait"},
	"helper.waitForSearch": {"searchId", "waitTimeout", "deadline", "requestTimeout", "maxRetries", "maxRetryWait"},
	"helper.iterateSearches": {
		"page", "count", "deadline", "requestTimeout", "maxRetries", "maxRetryWait",
	},
	"helper.newIdempotencyKey":     nil,
	"helper.sampleWebhookBody":     nil,
	"helper.signWebhookForTesting": {"vector"},
	"helper.verifyWebhook":         {"vector"},
	"helper.verifyWebhook.request": {"vector"},
}

// checkArgs fails on a call or an argument the runner doesn't know.
func checkArgs(call string, args jsonObject) error {
	known, ok := knownArgs[call]
	if !ok {
		return fmt.Errorf("unknown call %s", call)
	}
	for _, name := range sortedKeys(args) {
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

// intArg reads a page or count argument; a missing one is 0, which the SDK
// leaves out.
func intArg(args jsonObject, name string) (int, error) {
	value, ok := args[name]
	if !ok {
		return 0, nil
	}
	number, isInt := asInt(value)
	if !isInt {
		return 0, fmt.Errorf("%s %s isn't an integer", name, show(value))
	}
	return number, nil
}

// invoke runs one call of a step against the client and returns what the
// SDK returned.
func invoke(ctx context.Context, client *alsoasked.Client, call string, args jsonObject) (any, error) {
	if err := checkArgs(call, args); err != nil {
		return nil, err
	}
	requestOptions, waitOptions, err := callOptionsArg(args)
	if err != nil {
		return nil, err
	}
	switch call {
	case "op.performSearch", "op.startSearch":
		return invokeSearch(ctx, client, call, args, requestOptions, waitOptions)
	case "op.getAccount":
		return client.GetAccount(ctx, requestOptions...)
	case "op.getSearch":
		return client.GetSearch(ctx, asString(args["searchId"]), requestOptions...)
	case "op.deleteSearch":
		return client.DeleteSearch(ctx, asString(args["searchId"]), requestOptions...)
	case "op.listSearches":
		page, pageErr := intArg(args, "page")
		count, countErr := intArg(args, "count")
		if err := errors.Join(pageErr, countErr); err != nil {
			return nil, err
		}
		return client.ListSearches(ctx, page, count, requestOptions...)
	case "helper.waitForSearch":
		return client.WaitForSearch(ctx, asString(args["searchId"]), waitOptions...)
	case "helper.iterateSearches":
		return invokeIterate(ctx, client, args, requestOptions)
	case "helper.newIdempotencyKey":
		return client.NewIdempotencyKey(), nil
	default:
		return invokeHelper(call, args)
	}
}

func invokeSearch(
	ctx context.Context, client *alsoasked.Client, call string, args jsonObject,
	requestOptions []alsoasked.RequestOption, waitOptions []alsoasked.WaitOption,
) (any, error) {
	options, err := searchOptionsArg(args)
	if err != nil {
		return nil, err
	}
	terms := termsArg(args["terms"])
	if call == "op.startSearch" {
		return client.StartSearch(ctx, terms, options, requestOptions...)
	}
	return client.PerformSearch(ctx, terms, options, waitOptions...)
}

func invokeIterate(
	ctx context.Context, client *alsoasked.Client, args jsonObject, options []alsoasked.RequestOption,
) (any, error) {
	page, pageErr := intArg(args, "page")
	count, countErr := intArg(args, "count")
	if err := errors.Join(pageErr, countErr); err != nil {
		return nil, err
	}
	var items []*alsoasked.SearchSummary
	for item, err := range client.IterateSearches(ctx, page, count, options...) {
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// invokeHelper runs the helpers that need no client: the webhook helpers.
func invokeHelper(call string, args jsonObject) (any, error) {
	switch call {
	case "helper.sampleWebhookBody":
		sum := sha256.Sum256(alsoaskedtest.SampleWebhookBody())
		return jsonObject{"sha256": hex.EncodeToString(sum[:])}, nil
	case "helper.signWebhookForTesting":
		vector, err := loadVector(asString(args["vector"]))
		if err != nil {
			return nil, err
		}
		return signedHeaders(vector)
	default:
		vector, err := loadVector(asString(args["vector"]))
		if err != nil {
			return nil, err
		}
		form := "raw"
		if call == "helper.verifyWebhook.request" || !hasForm(vector, "raw") {
			form = "request"
		}
		outcome := playVector(vector, form)
		return outcome.event, outcome.err
	}
}

// signedHeaders signs a vector's body as the test helper does.
func signedHeaders(vector jsonObject) (http.Header, error) {
	body, err := vectorBody(vector)
	if err != nil {
		return nil, err
	}
	timestamp, ok := asFloat(asObject(vector["signedWith"])["signedTimestamp"])
	if !ok {
		if text := asString(asObject(vector["signedWith"])["signedTimestamp"]); text != "" {
			var parsed float64
			if _, scanErr := fmt.Sscan(text, &parsed); scanErr == nil {
				timestamp, ok = parsed, true
			}
		}
	}
	if !ok {
		timestamp, _ = asFloat(vector["now"])
	}
	return alsoaskedtest.SignWebhookForTesting(body, asString(vector["signingKey"]), time.Unix(int64(timestamp), 0)), nil
}

// panicError is what a call that panicked returns to the runner.
type panicError struct {
	value any
}

// Error describes the panic.
func (e *panicError) Error() string {
	return fmt.Sprintf("panic: %v", e.value)
}

// safeInvoke runs a call and turns a panic into an error: a stub's
// "not implemented" or an SDK bug fails its scenario, never the test binary.
func safeInvoke(ctx context.Context, client *alsoasked.Client, call string, args jsonObject) (value any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			value, err = nil, &panicError{value: recovered}
		}
	}()
	return invoke(ctx, client, call, args)
}

// virtualDeadlineContext reports a deadline on the virtual clock.
// Cancelling the context it wraps reports [context.Canceled], never
// DeadlineExceeded, which is why the SDK compares its own clock with
// Deadline() (CONTRACT.md, "Scenario sources").
type virtualDeadlineContext struct {
	context.Context //nolint:containedctx // A context wrapper that only overrides Deadline.

	deadline time.Time
}

// Deadline returns the virtual deadline.
func (c virtualDeadlineContext) Deadline() (time.Time, bool) {
	return c.deadline, true
}
