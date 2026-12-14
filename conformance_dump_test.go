package alsoasked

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
)

// cfSortedKeys lists an object's keys in order, so failures read the same
// every run.
func cfSortedKeys(object cfJSONObject) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// cfRfc3339 writes a time as the contract's normalised form: UTC with Z, cut
// to milliseconds, with no fraction when it is zero and no trailing zeros.
func cfRfc3339(moment time.Time) string {
	return moment.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.999Z07:00")
}

// cfOptionalTime dumps a nullable time.
func cfOptionalTime(moment *time.Time) any {
	if moment == nil {
		return nil
	}
	return cfRfc3339(*moment)
}

// cfOptionalString dumps a nullable string.
func cfOptionalString(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}

// cfOptionalText dumps an enum or other string type, null when it is empty.
func cfOptionalText(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// cfEnumDump dumps a pointer to a string-kinded type as its raw string, or
// null.
func cfEnumDump[T ~string](value *T) any {
	if value == nil {
		return nil
	}
	return string(*value)
}

// cfPointerDump dumps a nullable value.
func cfPointerDump[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

// cfDumpCoordinates dumps a nullable pair of coordinates.
func cfDumpCoordinates(coordinates *Coordinates) any {
	if coordinates == nil {
		return nil
	}
	return cfJSONObject{"latitude": coordinates.Latitude, "longitude": coordinates.Longitude}
}

// cfDumpRateLimit dumps a nullable rate limit.
func cfDumpRateLimit(limit *RateLimit) any {
	if limit == nil {
		return nil
	}
	return cfJSONObject{"limit": limit.Limit, "remaining": limit.Remaining, "resetAt": cfRfc3339(limit.ResetAt)}
}

// cfDumpMeta dumps response metadata; nil when the value has none.
func cfDumpMeta(meta *ResponseMeta) cfJSONObject {
	if meta == nil {
		return nil
	}
	return cfJSONObject{
		"requestId":      cfOptionalText(meta.RequestID),
		"rayId":          cfOptionalText(meta.RayID),
		"credits":        cfPointerDump(meta.Credits),
		"rateLimit":      cfDumpRateLimit(meta.RateLimit),
		"idempotencyKey": cfOptionalText(meta.IdempotencyKey),
		"replayed":       meta.Replayed,
	}
}

// cfPositionsOf lists the positions of results in the order an iterator
// yields them.
func cfPositionsOf(results func(yield func(*Result) bool)) []any {
	positions := []any{}
	for result := range results {
		positions = append(positions, cfIntsDump(result.Position))
	}
	return positions
}

// cfIntsDump dumps an int slice as a list, never null.
func cfIntsDump(values []int) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

// cfStringsDump dumps a string slice as a list, never null.
func cfStringsDump(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func cfDumpResult(result *Result) cfJSONObject {
	children := make([]any, 0, len(result.Results))
	for index := range result.Results {
		children = append(children, cfDumpResult(&result.Results[index]))
	}
	return cfJSONObject{
		"question":             result.Question,
		"position":             cfIntsDump(result.Position),
		"answerExcerpt":        cfOptionalString(result.AnswerExcerpt),
		"answerHref":           cfOptionalString(result.AnswerHref),
		"answerPageTitle":      cfOptionalString(result.AnswerPageTitle),
		"aiOverview":           result.AiOverview,
		"aiOverviewHrefs":      cfStringsDump(result.AiOverviewHrefs),
		"aiOverviewPageTitles": cfStringsDump(result.AiOverviewPageTitles),
		"results":              children,
		"resultsDepthFirst":    cfPositionsOf(result.ResultsDepthFirst()),
	}
}

func cfDumpQuery(query *Query) cfJSONObject {
	results := make([]any, 0, len(query.Results))
	for index := range query.Results {
		results = append(results, cfDumpResult(&query.Results[index]))
	}
	return cfJSONObject{
		"term":              query.Term,
		"status":            string(query.Status),
		"languageFallback":  cfPointerDump(query.LanguageFallback),
		"regionFallback":    cfPointerDump(query.RegionFallback),
		"results":           results,
		"isSuccess":         query.IsSuccess(),
		"resultsDepthFirst": cfPositionsOf(query.ResultsDepthFirst()),
	}
}

// cfSearchFields are the fields a Search and a SearchSummary have in common.
type cfSearchFields struct {
	id          string
	language    any
	region      any
	coordinates *Coordinates
	status      any
	deleted     bool
	depth       *int
	cached      *bool
	createdAt   time.Time
	updatedAt   time.Time
	cachedAt    *time.Time
}

func (f cfSearchFields) dump() cfJSONObject {
	return cfJSONObject{
		"id": f.id, "language": f.language, "region": f.region, "coordinates": cfDumpCoordinates(f.coordinates),
		"status": f.status, "deleted": f.deleted, "depth": cfPointerDump(f.depth), "cached": cfPointerDump(f.cached),
		"createdAt": cfRfc3339(f.createdAt), "updatedAt": cfRfc3339(f.updatedAt), "cachedAt": cfOptionalTime(f.cachedAt),
	}
}

func cfDumpSearch(search *Search) cfJSONObject {
	if search == nil {
		return nil
	}
	out := cfSearchFields{
		id: search.ID, language: cfEnumDump(search.Language), region: cfEnumDump(search.Region),
		coordinates: search.Coordinates, status: cfEnumDump(search.Status), deleted: search.Deleted,
		depth: search.Depth, cached: search.Cached, createdAt: search.CreatedAt, updatedAt: search.UpdatedAt,
		cachedAt: search.CachedAt,
	}.dump()
	queries := make([]any, 0, len(search.Queries))
	for index := range search.Queries {
		queries = append(queries, cfDumpQuery(&search.Queries[index]))
	}
	out["queries"] = queries
	out["isComplete"] = search.IsComplete()
	out["isDeleted"] = search.IsDeleted()
	out["resultsDepthFirst"] = cfPositionsOf(search.ResultsDepthFirst())
	return out
}

func cfDumpSummary(summary *SearchSummary) cfJSONObject {
	out := cfSearchFields{
		id: summary.ID, language: cfEnumDump(summary.Language), region: cfEnumDump(summary.Region),
		coordinates: summary.Coordinates, status: cfEnumDump(summary.Status), deleted: summary.Deleted,
		depth: summary.Depth, cached: summary.Cached, createdAt: summary.CreatedAt, updatedAt: summary.UpdatedAt,
		cachedAt: summary.CachedAt,
	}.dump()
	out["terms"] = cfStringsDump(summary.Terms)
	out["isDeleted"] = summary.IsDeleted()
	return out
}

func cfDumpPage(page *SearchPage) cfJSONObject {
	results := make([]any, 0, len(page.Results))
	for index := range page.Results {
		results = append(results, cfDumpSummary(&page.Results[index]))
	}
	return cfJSONObject{"results": results, "total": page.Total, "page": page.Page}
}

func cfDumpAccount(account *Account) cfJSONObject {
	return cfJSONObject{
		"id": account.ID, "name": account.Name, "email": account.Email, "planType": string(account.PlanType),
		"credits": account.Credits, "planCredits": account.PlanCredits, "payAsYouGoCredits": account.PayAsYouGoCredits,
		"creditsResetAt": cfRfc3339(account.CreditsResetAt), "registeredAt": cfRfc3339(account.RegisteredAt),
	}
}

func cfDumpEvent(event *WebhookEvent) cfJSONObject {
	return cfJSONObject{
		"eventId": cfOptionalString(event.EventID), "format": string(event.Format), "type": cfEnumDump(event.Type),
		"environment": cfEnumDump(event.Environment), "search": cfDumpSearch(&event.Search),
	}
}

// cfDumpHeader dumps headers as an object of lowercase names, the form of
// signWebhookForTesting.
func cfDumpHeader(header http.Header) cfJSONObject {
	out := cfJSONObject{}
	for name, values := range header {
		if len(values) > 0 {
			out[strings.ToLower(name)] = values[0]
		}
	}
	return out
}

// cfDumpValue dumps what a call returned into the contract's normalised
// shape.
func cfDumpValue(value any) any {
	switch typed := value.(type) {
	case nil:
		return nil
	case *Search:
		return cfDumpSearch(typed)
	case *SearchPage:
		return cfDumpPage(typed)
	case *Account:
		return cfDumpAccount(typed)
	case *WebhookEvent:
		return cfDumpEvent(typed)
	case *ResponseMeta:
		return cfDumpMeta(typed)
	case []*SearchSummary:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			out = append(out, cfDumpSummary(item))
		}
		return out
	case http.Header:
		return cfDumpHeader(typed)
	default:
		return value
	}
}

// cfMetaOf reads the response metadata of a call's value.
func cfMetaOf(value any) *ResponseMeta {
	switch typed := value.(type) {
	case *Search:
		return typed.Meta
	case *SearchPage:
		return typed.Meta
	case *Account:
		return typed.Meta
	case *ResponseMeta:
		return typed
	default:
		return nil
	}
}

// cfSentinelClasses map the sentinel errors an *APIError matches to the
// contract's class names.
var cfSentinelClasses = []struct {
	class    string
	sentinel error
}{
	{"AuthenticationError", ErrAuthentication},
	{"InsufficientPlanError", ErrInsufficientPlan},
	{"InsufficientCreditsError", ErrInsufficientCredits},
	{"BadRequestError", ErrBadRequest},
	{"NotFoundError", ErrNotFound},
	{"UnknownEndpointError", ErrUnknownEndpoint},
	{"MethodNotAllowedError", ErrMethodNotAllowed},
	{"ValidationError", ErrValidation},
	{"IdempotencyKeyMismatchError", ErrIdempotencyKeyMismatch},
	{"RateLimitError", ErrRateLimit},
	{"ServerError", ErrServer},
	{"IdempotencyKeyMismatchError", ErrIdempotencyKeyMismatch},
}

// cfErrorClass names the most specific class of the returned error itself,
// not is-a, and never a cause [errors.As] would find: a *APIError is the class
// of the sentinel it matches, or ApiError when it matches none.
func cfErrorClass(err error) string {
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
		for _, entry := range cfSentinelClasses {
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

// cfErrorFields maps each concept field of an error dump to the Go field it
// reads.
var cfErrorFields = [][2]string{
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

// cfDumpError dumps an error's fields into the normalised shape; a field the
// error's class doesn't have is null.
func cfDumpError(err error) cfJSONObject {
	out := cfJSONObject{"class": cfErrorClass(err), "message": err.Error()}
	holder := reflect.ValueOf(err)
	for holder.Kind() == reflect.Pointer && !holder.IsNil() {
		holder = holder.Elem()
	}
	for _, field := range cfErrorFields {
		out[field[0]] = nil
		if holder.Kind() != reflect.Struct {
			continue
		}
		if value := holder.FieldByName(field[1]); value.IsValid() && value.CanInterface() {
			out[field[0]] = cfDumpErrorField(field[0], value.Interface())
		}
	}
	if out["class"] == "IdempotencyKeyMismatchError" && out["fieldErrors"] == nil {
		out["fieldErrors"] = []any{}
	}
	return out
}

// cfDumpErrorField dumps one field of an error.
func cfDumpErrorField(name string, value any) any {
	switch typed := value.(type) {
	case string:
		return cfOptionalText(typed)
	case []string:
		return cfStringsDump(typed)
	case *int64:
		return cfPointerDump(typed)
	case *RateLimit:
		return cfDumpRateLimit(typed)
	case *time.Duration:
		if typed == nil {
			return nil
		}
		return typed.Seconds()
	case time.Time:
		return cfRfc3339(typed)
	case *Search:
		if typed == nil {
			return nil
		}
		return cfDumpSearch(typed)
	case []FieldError:
		return cfDumpFieldErrors(typed)
	case SearchInputs:
		return cfDumpSearchInputs(typed)
	case WebhookVerificationReason:
		return string(typed)
	default:
		if name == "searchId" {
			return cfOptionalText(fmt.Sprint(value))
		}
		return value
	}
}

func cfDumpFieldErrors(fieldErrors []FieldError) []any {
	out := make([]any, 0, len(fieldErrors))
	for _, item := range fieldErrors {
		out = append(out, cfJSONObject{"field": cfOptionalString(item.Field), "message": item.Message})
	}
	return out
}

// cfDumpSearchInputs is the flat dump of an error's search inputs: the
// terms, then each option as the call set it. The idempotency key is never
// in it.
func cfDumpSearchInputs(inputs SearchInputs) cfJSONObject {
	options := inputs.Options
	return cfJSONObject{
		"terms":          cfStringsDump(inputs.Terms),
		"language":       cfOptionalText(string(options.Language)),
		"region":         cfOptionalText(string(options.Region)),
		"depth":          cfPointerDump(options.Depth),
		"fresh":          cfPointerDump(options.Fresh),
		"notifyWebhooks": cfPointerDump(options.NotifyWebhooks),
		"coordinates":    cfDumpCoordinates(options.Coordinates),
	}
}

// cfCauseOf is the error's cause as the contract means it: the Cause field
// of an outcome-unknown error, whose Unwrap returns only a context error,
// else Unwrap.
func cfCauseOf(err error) error {
	var unknown *SearchOutcomeUnknownError
	if errors.As(err, &unknown) && unknown.Cause != nil {
		return unknown.Cause
	}
	return errors.Unwrap(err)
}

// cfErrorForms are the string, debug and JSON forms of an error and of every
// error in its cause chain.
func cfErrorForms(err error) []string {
	var forms []string
	for depth := 0; err != nil && depth < 8; depth++ {
		forms = append(forms, cfValueForms(err)...)
		forms = append(forms, cfSafeError(err))
		err = cfCauseOf(err)
	}
	return forms
}

// cfSafeError calls Error and survives a panic, which counts as the text of
// the panic.
func cfSafeError(err error) (text string) {
	defer func() {
		if recovered := recover(); recovered != nil {
			text = fmt.Sprint("Error panicked: ", recovered)
		}
	}()
	return err.Error()
}

// cfPrintForms are the %v, %+v and %#v forms of a value.
func cfPrintForms(value any) []string {
	return []string{fmt.Sprintf("%v", value), fmt.Sprintf("%+v", value), fmt.Sprintf("%#v", value)}
}

// cfValueForms are the print forms of a value, and its JSON.
func cfValueForms(value any) []string {
	forms := cfPrintForms(value)
	if encoded, err := json.Marshal(value); err == nil {
		forms = append(forms, string(encoded))
	}
	return forms
}
