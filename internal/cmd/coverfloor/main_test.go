package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadMergesBlocksAndRefusesMalformedLines(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "cover.out")
	content := strings.Join([]string{
		"mode: atomic",
		modulePrefix + "client.go:1.1,2.2 3 1",
		modulePrefix + "client.go:1.1,2.2 3 2",
		modulePrefix + "client.go:3.1,4.2 4 0",
		modulePrefix + "locales_gen.go:1.1,2.2 9 0",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	blocks, err := read(path)
	if err != nil {
		t.Fatal(err)
	}
	first := blocks[modulePrefix+"client.go:1.1,2.2"]
	if first == nil || first.file != "client.go" || first.span != "1.1,2.2" || first.statements != 3 ||
		first.count != 3 {
		t.Errorf("merged block = %+v", first)
	}
	if _, err := read(path + ".missing"); err == nil {
		t.Error("a missing profile was read")
	}
	bad := filepath.Join(dir, "bad.out")
	if err := os.WriteFile(bad, []byte("not a profile line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := read(bad); err == nil {
		t.Error("a malformed profile line was accepted")
	}
}

func TestCheckEnforcesFloorsAndExclusions(t *testing.T) {
	t.Parallel()
	blocks := map[string]*block{
		"a.go:1.1,2.2":           {file: "a.go", span: "1.1,2.2", statements: 9, count: 1},
		"a.go:3.1,4.2":           {file: "a.go", span: "3.1,4.2", statements: 1, count: 0},
		"locales_gen.go:1.1,2.2": {file: "locales_gen.go", span: "1.1,2.2", statements: 100, count: 0},
	}
	for _, name := range critical {
		blocks[name+":1.1,2.2"] = &block{file: name, span: "1.1,2.2", statements: 10, count: 10}
	}
	// 9 of 10 statements in a.go plus 70 of 70 critical statements: 79 of 80, 98.75 %.
	if problems := check(blocks, 98.75, 100); len(problems) != 0 {
		t.Errorf("at the floor: %v", problems)
	}
	if problems := check(blocks, 98.8, 100); len(problems) != 1 || !strings.Contains(problems[0], "below 98.8") {
		t.Errorf("over the floor: %v", problems)
	}
	blocks["webhooks.go:1.1,2.2"] = &block{file: "webhooks.go", span: "1.1,2.2", statements: 1, count: 0}
	if problems := check(blocks, 90, 100); len(problems) == 0 || !strings.Contains(problems[0], "webhooks.go") ||
		!strings.Contains(problems[0], "1.1,2.2") {
		t.Errorf("critical floor: %v", problems)
	}
	delete(blocks, "errors.go:1.1,2.2")
	if problems := check(blocks, 90, 100); !strings.Contains(strings.Join(problems, ";"), "errors.go is missing") {
		t.Errorf("missing critical file: %v", problems)
	}
}

func TestFloorFromEnv(t *testing.T) {
	t.Setenv("COVERAGE_FLOOR", "85.5")
	if got := floorFromEnv("COVERAGE_FLOOR", 90); got != 85.5 {
		t.Errorf("floorFromEnv = %v", got)
	}
	t.Setenv("COVERAGE_FLOOR", "not a number")
	if got := floorFromEnv("COVERAGE_FLOOR", 90); got != 90 {
		t.Errorf("fallback floorFromEnv = %v", got)
	}
}
