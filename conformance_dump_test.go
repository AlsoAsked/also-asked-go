package alsoasked_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// sortedKeys lists an object's keys in order, so failures read the same
// every run.
func sortedKeys(object jsonObject) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// rfc3339 writes a time as the contract's normalised form: UTC with Z, cut
// to milliseconds, with no fraction when it is zero and no trailing zeros.
func rfc3339(moment time.Time) string {
	return moment.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.999Z07:00")
}

// optionalTime dumps a nullable time.
func optionalTime(moment *time.Time) any {
	if moment == nil {
		return nil
	}
	return rfc3339(*moment)
}

// optionalString dumps a nullable string.
func optionalString(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}

// optionalText dumps an enum or other string type, null when it is empty.
func optionalText(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// enumDump dumps a pointer to a string-kinded type as its raw string, or
// null.
func enumDump[T ~string](value *T) any {
	if value == nil {
		return nil
	}
	return string(*value)
}

// pointerDump dumps a nullable value.
func pointerDump[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

// dumpCoordinates dumps a nullable pair of coordinates.
func dumpCoordinates(coordinates *alsoasked.Coordinates) any {
	if coordinates == nil {
		return nil
	}
	return jsonObject{"latitude": coordinates.Latitude, "longitude": coordinates.Longitude}
}

// dumpRateLimit dumps a nullable rate limit.
func dumpRateLimit(limit *alsoasked.RateLimit) any {
	if limit == nil {
		return nil
	}
	return jsonObject{"limit": limit.Limit, "remaining": limit.Remaining, "resetAt": rfc3339(limit.ResetAt)}
}

// dumpMeta dumps response metadata; nil when the value has none.
func dumpMeta(meta *alsoasked.ResponseMeta) jsonObject {
	if meta == nil {
		return nil
	}
	return jsonObject{
		"requestId":      optionalText(meta.RequestID),
		"rayId":          optionalText(meta.RayID),
		"credits":        pointerDump(meta.Credits),
		"rateLimit":      dumpRateLimit(meta.RateLimit),
		"idempotencyKey": optionalText(meta.IdempotencyKey),
		"replayed":       meta.Replayed,
	}
}

// resultPositions lists the positions of results in the order an iterator
// yields them.
func resultPositions(results func(yield func(*alsoasked.Result) bool)) []any {
	positions := []any{}
	for result := range results {
		positions = append(positions, intsDump(result.Position))
	}
	return positions
}

// intsDump dumps an int slice as a list, never null.
func intsDump(values []int) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

// stringsDump dumps a string slice as a list, never null.
func stringsDump(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func dumpResult(result *alsoasked.Result) jsonObject {
	children := make([]any, 0, len(result.Results))
	for index := range result.Results {
		children = append(children, dumpResult(&result.Results[index]))
	}
	return jsonObject{
		"question":             result.Question,
		"position":             intsDump(result.Position),
		"answerExcerpt":        optionalString(result.AnswerExcerpt),
		"answerHref":           optionalString(result.AnswerHref),
		"answerPageTitle":      optionalString(result.AnswerPageTitle),
		"aiOverview":           result.AiOverview,
		"aiOverviewHrefs":      stringsDump(result.AiOverviewHrefs),
		"aiOverviewPageTitles": stringsDump(result.AiOverviewPageTitles),
		"results":              children,
		"resultsDepthFirst":    resultPositions(result.ResultsDepthFirst()),
	}
}

func dumpQuery(query *alsoasked.Query) jsonObject {
	results := make([]any, 0, len(query.Results))
	for index := range query.Results {
		results = append(results, dumpResult(&query.Results[index]))
	}
	return jsonObject{
		"term":              query.Term,
		"status":            string(query.Status),
		"languageFallback":  pointerDump(query.LanguageFallback),
		"regionFallback":    pointerDump(query.RegionFallback),
		"results":           results,
		"isSuccess":         query.IsSuccess(),
		"resultsDepthFirst": resultPositions(query.ResultsDepthFirst()),
	}
}

// searchFields are the fields a Search and a SearchSummary have in common.
type searchFields struct {
	id          string
	language    any
	region      any
	coordinates *alsoasked.Coordinates
	status      any
	deleted     bool
	depth       *int
	cached      *bool
	createdAt   time.Time
	updatedAt   time.Time
	cachedAt    *time.Time
}

func (f searchFields) dump() jsonObject {
	return jsonObject{
		"id": f.id, "language": f.language, "region": f.region, "coordinates": dumpCoordinates(f.coordinates),
		"status": f.status, "deleted": f.deleted, "depth": pointerDump(f.depth), "cached": pointerDump(f.cached),
		"createdAt": rfc3339(f.createdAt), "updatedAt": rfc3339(f.updatedAt), "cachedAt": optionalTime(f.cachedAt),
	}
}

func dumpSearch(search *alsoasked.Search) jsonObject {
	if search == nil {
		return nil
	}
	out := searchFields{
		id: search.ID, language: enumDump(search.Language), region: enumDump(search.Region),
		coordinates: search.Coordinates, status: enumDump(search.Status), deleted: search.Deleted,
		depth: search.Depth, cached: search.Cached, createdAt: search.CreatedAt, updatedAt: search.UpdatedAt,
		cachedAt: search.CachedAt,
	}.dump()
	queries := make([]any, 0, len(search.Queries))
	for index := range search.Queries {
		queries = append(queries, dumpQuery(&search.Queries[index]))
	}
	out["queries"] = queries
	out["isComplete"] = search.IsComplete()
	out["isDeleted"] = search.IsDeleted()
	out["resultsDepthFirst"] = resultPositions(search.ResultsDepthFirst())
	return out
}

func dumpSummary(summary *alsoasked.SearchSummary) jsonObject {
	out := searchFields{
		id: summary.ID, language: enumDump(summary.Language), region: enumDump(summary.Region),
		coordinates: summary.Coordinates, status: enumDump(summary.Status), deleted: summary.Deleted,
		depth: summary.Depth, cached: summary.Cached, createdAt: summary.CreatedAt, updatedAt: summary.UpdatedAt,
		cachedAt: summary.CachedAt,
	}.dump()
	out["terms"] = stringsDump(summary.Terms)
	out["isDeleted"] = summary.IsDeleted()
	return out
}

func dumpPage(page *alsoasked.SearchPage) jsonObject {
	results := make([]any, 0, len(page.Results))
	for index := range page.Results {
		results = append(results, dumpSummary(&page.Results[index]))
	}
	return jsonObject{"results": results, "total": page.Total, "page": page.Page}
}

func dumpAccount(account *alsoasked.Account) jsonObject {
	return jsonObject{
		"id": account.ID, "name": account.Name, "email": account.Email, "planType": string(account.PlanType),
		"credits": account.Credits, "planCredits": account.PlanCredits, "payAsYouGoCredits": account.PayAsYouGoCredits,
		"creditsResetAt": rfc3339(account.CreditsResetAt), "registeredAt": rfc3339(account.RegisteredAt),
	}
}

func dumpEvent(event *alsoasked.WebhookEvent) jsonObject {
	return jsonObject{
		"eventId": optionalString(event.EventID), "format": string(event.Format), "type": enumDump(event.Type),
		"environment": enumDump(event.Environment), "search": dumpSearch(&event.Search),
	}
}

// dumpHeader dumps headers as an object of lowercase names, the form of
// signWebhookForTesting.
func dumpHeader(header http.Header) jsonObject {
	out := jsonObject{}
	for name, values := range header {
		if len(values) > 0 {
			out[strings.ToLower(name)] = values[0]
		}
	}
	return out
}

// dumpValue dumps what a call returned into the contract's normalised
// shape.
func dumpValue(value any) any {
	switch typed := value.(type) {
	case nil:
		return nil
	case *alsoasked.Search:
		if typed == nil {
			return nil
		}
		return dumpSearch(typed)
	case *alsoasked.SearchPage:
		if typed == nil {
			return nil
		}
		return dumpPage(typed)
	case *alsoasked.Account:
		if typed == nil {
			return nil
		}
		return dumpAccount(typed)
	case *alsoasked.WebhookEvent:
		if typed == nil {
			return nil
		}
		return dumpEvent(typed)
	case *alsoasked.ResponseMeta:
		if typed == nil {
			return nil
		}
		return dumpMeta(typed)
	case []*alsoasked.SearchSummary:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			out = append(out, dumpSummary(item))
		}
		return out
	case http.Header:
		return dumpHeader(typed)
	default:
		return value
	}
}

// metaOf reads the response metadata of a call's value.
func metaOf(value any) *alsoasked.ResponseMeta {
	switch typed := value.(type) {
	case *alsoasked.Search:
		return typed.Meta
	case *alsoasked.SearchPage:
		return typed.Meta
	case *alsoasked.Account:
		return typed.Meta
	case *alsoasked.ResponseMeta:
		return typed
	default:
		return nil
	}
}

// sentinelClasses map the sentinel errors an *APIError matches to the
// contract's class names.
var sentinelClasses = []struct {
	class    string
	sentinel error
}{
	{"AuthenticationError", alsoasked.ErrAuthentication},
	{"InsufficientPlanError", alsoasked.ErrInsufficientPlan},
	{"InsufficientCreditsError", alsoasked.ErrInsufficientCredits},
	{"BadRequestError", alsoasked.ErrBadRequest},
	{"NotFoundError", alsoasked.ErrNotFound},
	{"UnknownEndpointError", alsoasked.ErrUnknownEndpoint},
	{"MethodNotAllowedError", alsoasked.ErrMethodNotAllowed},
	{"ValidationError", alsoasked.ErrValidation},
	{"IdempotencyKeyMismatchError", alsoasked.ErrIdempotencyKeyMismatch},
	{"RateLimitError", alsoasked.ErrRateLimit},
	{"ServerError", alsoasked.ErrServer},
	{"IdempotencyKeyMismatchError", alsoasked.ErrIdempotencyKeyMismatch},
}

// errorClass names the most specific class of the returned error itself,
// not is-a, and never a cause [errors.As] would find: a *APIError is the class
// of the sentinel it matches, or ApiError when it matches none.
func errorClass(err error) string {
	if err == nil {
		return "nil"
	}
	kind := reflect.TypeOf(err)
	name := kind.String()
	if kind.Kind() == reflect.Pointer {
		name = kind.Elem().Name()
	}
	switch name {
	case "APIError":
		var matched []string
		for _, entry := range sentinelClasses {
			if errors.Is(err, entry.sentinel) && !slices.Contains(matched, entry.class) {
				matched = append(matched, entry.class)
			}
		}
		if len(matched) == 0 {
			return "ApiError"
		}
		return strings.Join(matched, "+")
	case "APIConnectionError":
		return "ApiConnectionError"
	case "APITimeoutError":
		return "ApiTimeoutError"
	default:
		return name
	}
}

// errorFields maps each concept field of an error dump to the Go field it
// reads.
var errorFields = [][2]string{
	{"retryable", "Retryable"},
	{"requestId", "RequestID"},
	{"rayId", "RayID"},
	{"credits", "Credits"},
	{"rateLimit", "RateLimit"},
	{"retryAfter", "RetryAfter"},
	{"searchId", "SearchID"},
	{"type", "Type"},
	{"statusCode", "StatusCode"},
	{"requestIds", "RequestIDs"},
	{"rayIds", "RayIDs"},
	{"attempts", "Attempts"},
	{"idempotencyKey", "IdempotencyKey"},
	{"contentType", "ContentType"},
	{"bodyExcerpt", "BodyExcerpt"},
	{"fieldErrors", "FieldErrors"},
	{"page", "Page"},
	{"searchInputs", "SearchInputs"},
	{"firstSentAt", "FirstSentAt"},
	{"retryBefore", "RetryBefore"},
	{"lastSearch", "LastSearch"},
	{"reason", "Reason"},
	{"allow", "Allow"},
	{"location", "Location"},
	{"argument", "Argument"},
	{"maxBodyBytes", "MaxBodyBytes"},
}

// dumpError dumps an error's fields into the normalised shape; a field the
// error's class doesn't have is null.
func dumpError(err error) jsonObject {
	out := jsonObject{"class": errorClass(err), "message": err.Error()}
	holder := reflect.ValueOf(err)
	for holder.Kind() == reflect.Pointer && !holder.IsNil() {
		holder = holder.Elem()
	}
	for _, field := range errorFields {
		out[field[0]] = nil
		if holder.Kind() != reflect.Struct {
			continue
		}
		if value := holder.FieldByName(field[1]); value.IsValid() && value.CanInterface() {
			out[field[0]] = dumpErrorField(field[0], value.Interface())
		}
	}
	if out["class"] == "IdempotencyKeyMismatchError" && out["fieldErrors"] == nil {
		out["fieldErrors"] = []any{}
	}
	return out
}

// dumpErrorField dumps one field of an error.
func dumpErrorField(name string, value any) any {
	switch typed := value.(type) {
	case string:
		return optionalText(typed)
	case []string:
		return stringsDump(typed)
	case *int64:
		return pointerDump(typed)
	case *alsoasked.RateLimit:
		return dumpRateLimit(typed)
	case *time.Duration:
		if typed == nil {
			return nil
		}
		return typed.Seconds()
	case time.Time:
		return rfc3339(typed)
	case *alsoasked.Search:
		if typed == nil {
			return nil
		}
		return dumpSearch(typed)
	case []alsoasked.FieldError:
		return dumpFieldErrors(typed)
	case alsoasked.SearchInputs:
		return dumpSearchInputs(typed)
	case alsoasked.WebhookVerificationReason:
		return string(typed)
	default:
		if name == "searchId" {
			return optionalText(fmt.Sprint(value))
		}
		return value
	}
}

func dumpFieldErrors(fieldErrors []alsoasked.FieldError) []any {
	out := make([]any, 0, len(fieldErrors))
	for _, item := range fieldErrors {
		out = append(out, jsonObject{"field": optionalString(item.Field), "message": item.Message})
	}
	return out
}

// dumpSearchInputs is the flat dump of an error's search inputs: the
// terms, then each option as the call set it. A correct error never holds
// the idempotency key here; one that does still has it dumped, so
// searchInputsOmit can catch it.
func dumpSearchInputs(inputs alsoasked.SearchInputs) jsonObject {
	options := inputs.Options
	out := jsonObject{
		"terms":          stringsDump(inputs.Terms),
		"language":       optionalText(string(options.Language)),
		"region":         optionalText(string(options.Region)),
		"depth":          pointerDump(options.Depth),
		"fresh":          pointerDump(options.Fresh),
		"notifyWebhooks": pointerDump(options.NotifyWebhooks),
		"coordinates":    dumpCoordinates(options.Coordinates),
	}
	if options.IdempotencyKey != "" {
		out["idempotencyKey"] = options.IdempotencyKey
	}
	return out
}

// causeOf is the error's cause as the contract means it: the explicit Cause
// field of an outcome-unknown error (nil when unset, never the context error
// its Unwrap returns), else Unwrap.
func causeOf(err error) error {
	if unknown, ok := errors.AsType[*alsoasked.SearchOutcomeUnknownError](err); ok {
		return unknown.Cause
	}
	return errors.Unwrap(err)
}

// errorForms are the string, debug and JSON forms of an error and of every
// error in its cause chain.
func errorForms(err error) []string {
	var forms []string
	for depth := 0; err != nil && depth < 8; depth++ {
		forms = append(forms, valueForms(err)...)
		forms = append(forms, safeError(err))
		err = causeOf(err)
	}
	return forms
}

// safeError calls Error and survives a panic, which counts as the text of
// the panic.
func safeError(err error) (text string) {
	defer func() {
		if recovered := recover(); recovered != nil {
			text = fmt.Sprint("Error panicked: ", recovered)
		}
	}()
	return err.Error()
}

// describeError names an error's class and message.
func describeError(err error) string {
	return errorClass(err) + ": " + safeError(err)
}

// printForms are the %v, %+v and %#v forms of a value.
func printForms(value any) []string {
	return []string{fmt.Sprintf("%v", value), fmt.Sprintf("%+v", value), fmt.Sprintf("%#v", value)}
}

// valueForms are the print forms of a value, and its JSON.
func valueForms(value any) []string {
	forms := printForms(value)
	if encoded, err := json.Marshal(value); err == nil {
		forms = append(forms, string(encoded))
	}
	return forms
}
