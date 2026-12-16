package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestExtractListsTheExportedSurface(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	source := `package sample

// Base is the embedded base.
type Base struct{}

// Record is an exported struct.
type Record struct {
	// Base is embedded.
	Base
	// Exported is visible.
	Exported int
	hidden   int
}

// ErrBad is a sentinel.
var ErrBad = error(nil)

// Max is a constant.
const Max = 1

// NewRecord builds one.
func NewRecord(count int) *Record { return &Record{} }

// Method does something.
func (r *Record) Method(arg string) {}

func hidden() {}
`
	if err := os.WriteFile(filepath.Join(dir, "sample.go"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := extract([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	has := func(owner []string, symbol, kind string) bool {
		return slices.ContainsFunc(out.Entries, func(entry entry) bool {
			return slices.Equal(entry.Owner, owner) && entry.Symbol == symbol && entry.Kind == kind
		})
	}
	for _, want := range []struct {
		owner  []string
		symbol string
		kind   string
	}{
		{nil, "sample.Base", "struct"},
		{nil, "sample.Record", "struct"},
		{[]string{"sample.Record"}, "Exported", "field"},
		{nil, "sample.ErrBad", "sentinel error"},
		{nil, "sample.Max", "constant"},
		{nil, "sample.NewRecord", "function"},
		{[]string{"sample.NewRecord"}, "count", "parameter"},
		{[]string{"sample.Record"}, "Method", "method"},
		{[]string{"sample.Record", "Method"}, "arg", "parameter"},
	} {
		if !has(want.owner, want.symbol, want.kind) {
			t.Errorf("missing entry %v %s %s", want.owner, want.symbol, want.kind)
		}
	}
	if has(nil, "sample.hidden", "function") || has([]string{"sample.Record"}, "hidden", "field") {
		t.Error("unexported names appeared in the surface")
	}
	if out.Parents["sample.Record"] != "sample.Base" {
		t.Errorf("parents = %v", out.Parents)
	}
	if out.Language != "go" {
		t.Errorf("language = %q", out.Language)
	}
}

func TestExtractRefusesAFailedParse(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.go"), []byte("package bad\nfunc ("), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := extract([]string{dir}); err == nil {
		t.Error("a package that doesn't parse was extracted")
	}
}

func TestEmbeddedName(t *testing.T) {
	t.Parallel()
	// A non-identifier embed is not a package parent.
	if _, ok := embeddedName(nil); ok {
		t.Error("a nil embed was named")
	}
}
