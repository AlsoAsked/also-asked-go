package alsoasked

import "strings"

// redactedSecret replaces an API key that server-controlled error text echoes.
const redactedSecret = "[redacted]"

// redactSecret replaces every copy of secret in text.
func redactSecret(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, redactedSecret)
}

// redactStrings returns a redacted copy of a list, preserving nil.
func redactStrings(values []string, secret string) []string {
	if len(values) == 0 {
		return values
	}
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = redactSecret(value, secret)
	}
	return out
}

// redactFieldErrors returns a redacted copy of field errors.
func redactFieldErrors(fields []FieldError, secret string) []FieldError {
	if len(fields) == 0 {
		return fields
	}
	out := make([]FieldError, len(fields))
	for i, field := range fields {
		out[i].Message = redactSecret(field.Message, secret)
		if field.Field != nil {
			value := redactSecret(*field.Field, secret)
			out[i].Field = &value
		}
	}
	return out
}

// apiKeySecret returns the client's API key, or "" for a requestErrors built
// outside a client.
func (e *requestErrors) apiKeySecret() string {
	if e.apiKey == nil {
		return ""
	}
	return e.apiKey()
}

// redact replaces the API key in server-controlled error text.
func (e *requestErrors) redact(text string) string {
	return redactSecret(text, e.apiKeySecret())
}

// redactValues replaces the API key in a list of server-controlled strings.
func (e *requestErrors) redactValues(values []string) []string {
	return redactStrings(values, e.apiKeySecret())
}

// redactFieldErrors replaces the API key in validation field errors.
func (e *requestErrors) redactFieldErrors(fields []FieldError) []FieldError {
	return redactFieldErrors(fields, e.apiKeySecret())
}

// redactSearchError returns a redacted copy of a search carried by an error, so
// server text in a last search can't leak the key.
func (e *requestErrors) redactSearchError(search *Search) *Search {
	return redactSearch(search, e.apiKeySecret())
}

func redactStringPointer(value *string, secret string) *string {
	if value == nil {
		return nil
	}
	redacted := redactSecret(*value, secret)
	return &redacted
}

func redactQuery(query *Query, secret string) Query {
	out := *query
	out.Term = redactSecret(query.Term, secret)
	out.Status = QueryStatus(redactSecret(string(query.Status), secret))
	out.Results = make([]Result, len(query.Results))
	for i := range query.Results {
		out.Results[i] = redactResult(&query.Results[i], secret)
	}
	return out
}

func redactResult(result *Result, secret string) Result {
	out := *result
	out.Question = redactSecret(result.Question, secret)
	out.AnswerExcerpt = redactStringPointer(result.AnswerExcerpt, secret)
	out.AnswerHref = redactStringPointer(result.AnswerHref, secret)
	out.AnswerPageTitle = redactStringPointer(result.AnswerPageTitle, secret)
	out.AiOverviewHrefs = redactStrings(result.AiOverviewHrefs, secret)
	out.AiOverviewPageTitles = redactStrings(result.AiOverviewPageTitles, secret)
	out.Results = make([]Result, len(result.Results))
	for i := range result.Results {
		out.Results[i] = redactResult(&result.Results[i], secret)
	}
	return out
}

func redactSearch(search *Search, secret string) *Search {
	if search == nil {
		return nil
	}
	out := *search
	out.ID = redactSecret(search.ID, secret)
	if search.Language != nil {
		language := Language(redactSecret(string(*search.Language), secret))
		out.Language = &language
	}
	if search.Region != nil {
		region := Region(redactSecret(string(*search.Region), secret))
		out.Region = &region
	}
	if search.Status != nil {
		status := SearchStatus(redactSecret(string(*search.Status), secret))
		out.Status = &status
	}
	out.Queries = make([]Query, len(search.Queries))
	for i := range search.Queries {
		out.Queries[i] = redactQuery(&search.Queries[i], secret)
	}
	if search.Meta != nil {
		meta := *search.Meta
		meta.RequestID = redactSecret(meta.RequestID, secret)
		meta.RayID = redactSecret(meta.RayID, secret)
		out.Meta = &meta
	}
	return &out
}
