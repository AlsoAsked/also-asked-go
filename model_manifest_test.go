package alsoasked

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type manifestField struct {
	Wire    any    `json:"wire"`
	Concept string `json:"concept"`
	Missing any    `json:"missing"`
}

type manifestModel struct {
	Fields []manifestField `json:"fields"`
}

type modelManifest struct {
	Models map[string]manifestModel `json:"models"`
}

func loadModelManifest(t *testing.T) modelManifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("conformance", "spec", "models.json"))
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("the conformance directory is absent")
	}
	if err != nil {
		t.Fatal(err)
	}
	var manifest modelManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	return manifest
}

// TestPublicModelsMatchTheModelManifest checks that every model in
// spec/models.json has the matching public struct fields, and that the six
// core models serialize with the manifest's wire names.
func TestPublicModelsMatchTheModelManifest(t *testing.T) {
	t.Parallel()
	manifest := loadModelManifest(t)
	types := map[string]reflect.Type{
		"Search":        reflect.TypeFor[Search](),
		"SearchSummary": reflect.TypeFor[SearchSummary](),
		"SearchPage":    reflect.TypeFor[SearchPage](),
		"Query":         reflect.TypeFor[Query](),
		"Result":        reflect.TypeFor[Result](),
		"Account":       reflect.TypeFor[Account](),
		"FieldError":    reflect.TypeFor[FieldError](),
		"WebhookEvent":  reflect.TypeFor[WebhookEvent](),
		"Coordinates":   reflect.TypeFor[Coordinates](),
		"RateLimit":     reflect.TypeFor[RateLimit](),
		"ResponseMeta":  reflect.TypeFor[ResponseMeta](),
	}
	if len(types) != len(manifest.Models) {
		t.Fatalf("the test covers %d models; the manifest lists %d", len(types), len(manifest.Models))
	}
	core := map[string]bool{
		"Search": true, "SearchSummary": true, "SearchPage": true,
		"Query": true, "Result": true, "Account": true,
	}
	for name, model := range manifest.Models {
		typ, ok := types[name]
		if !ok {
			t.Fatalf("no model type for manifest model %s", name)
		}
		checkModelFields(t, name, typ, model, core[name])
	}
}

func checkModelFields(t *testing.T, name string, typ reflect.Type, model manifestModel, core bool) {
	t.Helper()
	actual := publicModelFields(typ)
	expectedNames, expectedTags := manifestFields(model)
	actualNames := make([]string, 0, len(actual))
	for field := range actual {
		actualNames = append(actualNames, field)
	}
	slices.Sort(actualNames)
	if !slices.Equal(actualNames, expectedNames) {
		t.Errorf("%s fields = %v; manifest gives %v", name, actualNames, expectedNames)
	}
	if !core {
		return
	}
	for field, want := range expectedTags {
		if got := actual[field]; got != want {
			t.Errorf("%s.%s json tag = %q; manifest wire is %q", name, field, got, want)
		}
	}
}

func manifestFields(model manifestModel) (names []string, tags map[string]string) {
	names = make([]string, 0, len(model.Fields))
	tags = make(map[string]string, len(model.Fields))
	for _, field := range model.Fields {
		goField := exportedGoName(field.Concept)
		names = append(names, goField)
		if wire, ok := field.Wire.(string); ok {
			tags[goField] = wire
		} else if field.Concept == "coordinates" {
			tags[goField] = "coordinates"
		}
	}
	slices.Sort(names)
	return names, tags
}

// TestModelDecodersMatchManifestDefaults checks that a missing field
// decodes to the manifest's default.
func TestModelDecodersMatchManifestDefaults(t *testing.T) {
	t.Parallel()
	manifest := loadModelManifest(t)
	search, err := readSearch([]byte(`{"id":"id"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	querySearch, err := readSearch([]byte(`{"id":"id","queries":[{}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	resultSearch, err := readSearch([]byte(`{"id":"id","queries":[{"results":[{}]}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	page, err := readPage([]byte(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	pageWithResult, err := readPage([]byte(`{"results":[{"id":"id"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	account, err := readAccount([]byte(`{"id":"id"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	event, err := readWebhook([]byte(`{"id":"id"}`))
	if err != nil {
		t.Fatal(err)
	}
	fieldErrors := decodeFieldErrors([]any{map[string]any{}})
	defaults := map[string]any{
		"Search":        search,
		"SearchSummary": &pageWithResult.Results[0],
		"SearchPage":    page,
		"Query":         &querySearch.Queries[0],
		"Result":        &resultSearch.Queries[0].Results[0],
		"Account":       account,
		"FieldError":    &fieldErrors[0],
		"WebhookEvent":  event,
	}
	for name, instance := range defaults {
		value := reflect.ValueOf(instance).Elem()
		for _, field := range manifest.Models[name].Fields {
			if field.Missing == "error" || (name == "WebhookEvent" && field.Concept == "search") {
				continue
			}
			goField := value.FieldByName(exportedGoName(field.Concept))
			want := manifestDefault(goField.Type(), field.Missing)
			if !reflect.DeepEqual(goField.Interface(), want) {
				t.Errorf("%s.%s = %#v; manifest default is %#v",
					name, exportedGoName(field.Concept), goField.Interface(), want)
			}
		}
	}
}

func manifestDefault(typ reflect.Type, missing any) any {
	switch missing {
	case nil:
		return reflect.Zero(typ).Interface()
	case "1970-01-01T00:00:00Z":
		return epoch()
	case "derived":
		return reflect.ValueOf("v1").Convert(typ).Interface()
	}
	value := reflect.ValueOf(missing)
	switch typ.Kind() {
	case reflect.Slice:
		return reflect.MakeSlice(typ, 0, 0).Interface()
	case reflect.Int, reflect.Int64:
		return reflect.ValueOf(int64(value.Float())).Convert(typ).Interface()
	default:
		return value.Convert(typ).Interface()
	}
}

// TestModelDecodersRejectMissingRequiredIDs checks that a missing
// required id fails to decode.
func TestModelDecodersRejectMissingRequiredIDs(t *testing.T) {
	t.Parallel()
	if _, err := readSearch([]byte(`{}`), nil); err == nil {
		t.Error("readSearch accepted a body without an id")
	}
	if _, err := readPage([]byte(`{"results":[{}]}`), nil); err == nil {
		t.Error("readPage accepted a search summary without an id")
	}
	if _, err := readAccount([]byte(`{}`), nil); err == nil {
		t.Error("readAccount accepted a body without an id")
	}
	if _, err := readWebhook([]byte(`{}`)); err == nil {
		t.Error("readWebhook accepted a body without an id")
	}
}

func publicModelFields(typ reflect.Type) map[string]string {
	fields := make(map[string]string, typ.NumField())
	for field := range typ.Fields() {
		if !field.IsExported() || field.Name == "Meta" {
			continue
		}
		tag, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		fields[field.Name] = tag
	}
	return fields
}

func exportedGoName(concept string) string {
	switch {
	case concept == "id":
		return "ID"
	case strings.HasSuffix(concept, "Id"):
		base := strings.TrimSuffix(concept, "Id")
		return strings.ToUpper(base[:1]) + base[1:] + "ID"
	default:
		return strings.ToUpper(concept[:1]) + concept[1:]
	}
}
