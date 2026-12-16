package alsoasked_test

import (
	"context"
	"errors"
	"reflect"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// The central checker reads raw observations: each outcome carries the SDK's
// normalised value or error dump, and only the optional forms an expectation
// asks for. The comparisons themselves live in
// conformance/tools/check_observations.py.

// runtimeTypeName is the SDK's runtime type name of a value or error.
func runtimeTypeName(value any) string {
	if value == nil {
		return "nil"
	}
	kind := reflect.TypeOf(value)
	for kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}
	if name := kind.Name(); name != "" {
		return name
	}
	return kind.String()
}

// valueFormsWanted reports which optional value forms an expectation asks for.
func valueFormsWanted(expected jsonObject) (stringsForm, displayForms bool) {
	return asBool(expected["secretsAbsent"]), has(expected, "stringFormsOmit")
}

// errorFormsWanted reports which optional error forms an expectation asks for.
func errorFormsWanted(expected jsonObject) (stringsForm, serialisedForm bool) {
	errorExpected := asObject(expected["error"])
	return asBool(errorExpected["secretsAbsent"]),
		has(errorExpected, "serialisedKeeps") || has(errorExpected, "serialisedDrops")
}

// observeError records an SDK error as the central checker reads it.
func observeError(err error, expected jsonObject) jsonObject {
	observation := jsonObject{
		"kind":  "error",
		"type":  runtimeTypeName(err),
		"error": dumpError(err),
		"cause": nil,
	}
	if causeOf(err) != nil {
		observation["cause"] = true
	}
	stringsForm, serialisedForm := errorFormsWanted(expected)
	if stringsForm {
		observation["strings"] = errorForms(err)
	}
	if serialisedForm {
		observation["serialised"] = serialisedFields(err)
	}
	return observation
}

// serialisedFields lists the concept fields that remain non-null after the
// language's serialisation round trip. Go has no serialisation round trip, so
// every concept field stays; the transport cause isn't a serialised field.
func serialisedFields(err error) []string {
	dump := dumpError(err)
	fields := make([]string, 0, len(dump))
	for _, field := range sortedKeys(dump) {
		if dump[field] != nil {
			fields = append(fields, field)
		}
	}
	return fields
}

// observeValue records an SDK value as the central checker reads it.
func observeValue(value any, expected jsonObject) jsonObject {
	observation := jsonObject{
		"kind":  "value",
		"type":  runtimeTypeName(value),
		"value": dumpValue(value),
	}
	stringsForm, displayForms := valueFormsWanted(expected)
	if stringsForm {
		observation["strings"] = valueForms(value)
	}
	if displayForms {
		observation["displayStrings"] = printForms(value)
	}
	switch value.(type) {
	case *alsoasked.ResponseMeta, *alsoasked.Search, *alsoasked.SearchPage, *alsoasked.Account:
		observation["hasMeta"] = true
		observation["meta"] = dumpMeta(metaOf(value))
	default:
		observation["hasMeta"] = false
		observation["meta"] = nil
	}
	return observation
}

// observeOutcome records one SDK call outcome as the central checker reads it.
func observeOutcome(out *stepOutcome, expected jsonObject) jsonObject {
	if out.bindingErr != nil {
		return jsonObject{"kind": "binding-error", "type": "BindingError", "message": out.bindingErr.Error()}
	}
	if out.cancelled && out.err != nil && errors.Is(out.err, context.Canceled) {
		return jsonObject{"kind": "cancelled", "type": "Cancelled"}
	}
	if out.err != nil {
		return observeError(out.err, expected)
	}
	return observeValue(out.value, expected)
}

// observeConstruct records a construction check as the central checker reads
// it: the client's construction dump, or the error the constructor returned.
func observeConstruct(expected jsonObject, client *alsoasked.Client, buildErr error) jsonObject {
	var errorExpected bool
	if wanted, ok := expected["error"]; ok && wanted != nil {
		errorExpected = true
	}
	if buildErr != nil {
		return observeError(buildErr, expected)
	}
	if errorExpected {
		return jsonObject{"kind": "value", "type": runtimeTypeName(client)}
	}
	var environment any
	if value := string(client.Environment()); value != "" {
		environment = value
	}
	value := jsonObject{
		"environment": environment,
		"baseUrl":     alsoasked.ClientBaseURL(client),
		"defaults":    alsoasked.ResolvedDefaults(client),
	}
	observation := jsonObject{
		"kind":  "value",
		"type":  runtimeTypeName(client),
		"value": value,
	}
	stringsForm, displayForms := valueFormsWanted(expected)
	if stringsForm {
		observation["strings"] = valueForms(client)
	}
	if displayForms {
		observation["displayStrings"] = printForms(client)
	}
	return observation
}
