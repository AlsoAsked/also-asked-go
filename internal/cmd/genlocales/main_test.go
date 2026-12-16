package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunWritesAndChecksTheGeneratedFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	in := filepath.Join(dir, "locales.json")
	out := filepath.Join(dir, "locales_gen.go")
	if err := os.WriteFile(in, []byte(`{"language":{"codes":[{"code":"en","name":"English"}]},`+
		`"region":{"codes":[{"code":"gb","name":"United Kingdom"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(in, out, false); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, part := range []string{"LanguageEn Language = \"en\"", "RegionGB Region = \"gb\"", "DO NOT EDIT"} {
		if !strings.Contains(text, part) {
			t.Errorf("generated file lacks %q:\n%s", part, text)
		}
	}
	if err := run(in, out, true); err != nil {
		t.Errorf("a fresh generated file drifted: %v", err)
	}
	if err := os.WriteFile(out, []byte("stale\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(in, out, true); err == nil {
		t.Error("a stale generated file passed -check")
	}
}

func TestRunRefusesBadLocales(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	in := filepath.Join(dir, "locales.json")
	out := filepath.Join(dir, "locales_gen.go")
	for name, content := range map[string]string{
		"invalid JSON": "{", "no codes": `{"language":{"codes":[]},"region":{"codes":[]}}`,
	} {
		if err := os.WriteFile(in, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := run(in, out, false); err == nil {
			t.Errorf("%s: run succeeded", name)
		}
	}
	if err := run(filepath.Join(dir, "absent.json"), out, false); err == nil {
		t.Error("a missing input succeeded")
	}
}

func TestPascalNamesLanguageCodes(t *testing.T) {
	t.Parallel()
	for code, want := range map[string]string{
		"en": "En", "zh-CN": "ZhCN", "pt-BR": "PtBR", "sr_Latn": "SrLatn", "foo.bar": "FooBar",
	} {
		if got := pascal(code); got != want {
			t.Errorf("pascal(%q) = %q, want %q", code, got, want)
		}
	}
}
