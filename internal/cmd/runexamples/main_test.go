package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSelectProgramsAndSplitHandlers(t *testing.T) {
	t.Parallel()
	examples, handlers := selectPrograms(nil)
	if len(examples) != len(examplesTable()) || len(handlers) != len(handlersTable()) {
		t.Errorf("all programs = %d examples, %d handlers", len(examples), len(handlers))
	}
	chosen, none := selectPrograms([]string{"quickstart", "nethttp"})
	if len(chosen) != 1 || chosen[0].name != "quickstart" || len(none) != 1 || none[0].name != "nethttp" {
		t.Errorf("selected = %v, %v", chosen, none)
	}
	if chosen, none := selectPrograms([]string{"missing"}); len(chosen) != 0 || len(none) != 0 {
		t.Errorf("unknown program selected %v, %v", chosen, none)
	}
	all := []handler{{"nethttp", "a"}, {"chi", "b"}, {"gin", "c"}}
	gated, advised := splitHandlers(all, []string{"chi", "gin"})
	if len(gated) != 1 || gated[0].name != "nethttp" || len(advised) != 2 {
		t.Errorf("split = %v, %v", gated, advised)
	}
}

func examplesTable() []example { return examples }
func handlersTable() []handler { return handlers }

func TestSelectProgramsNamesAreUnique(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, item := range examples {
		if seen[item.name] {
			t.Errorf("duplicate example %s", item.name)
		}
		seen[item.name] = true
	}
	for _, item := range handlers {
		if seen[item.name] {
			t.Errorf("duplicate program name %s", item.name)
		}
		seen[item.name] = true
	}
}

func TestProgramEnvironmentAndHelpers(t *testing.T) {
	t.Setenv("ALSOASKED_TEST_SETTING", "1")
	env := environment()
	for _, entry := range env {
		if strings.HasPrefix(entry, "ALSOASKED_TEST_SETTING=") {
			t.Error("an inherited ALSOASKED setting survived")
		}
	}
	if !slicesContains(env, "ALSOASKED_API_KEY="+sandboxKey) || !slicesContains(env, "ALSOASKED_WEBHOOK_SIGNING_KEY="+signingKey) {
		t.Errorf("environment = %v", env)
	}
	if got := program("bin", "core/quickstart"); got != filepath.Join("bin", "quickstart") {
		t.Errorf("program = %q", got)
	}
	if !is2xx(200) || !is2xx(299) || is2xx(300) || !isUnauthorized(401) || isUnauthorized(403) {
		t.Error("status helpers disagree")
	}
}

func slicesContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestTallyCountsFailuresAndAdvisoryFailures(t *testing.T) {
	// The warnings go to stdout/stderr; only the counts are checked here.
	var counts tally
	counts.advisory = []string{"chi"}
	counts.record(errors.New("gated failed"), "nethttp")
	counts.record(errors.New("advisory failed"), "chi")
	counts.record(nil, "gin")
	if counts.failures != 1 || counts.advisoryFailures != 1 {
		t.Errorf("tally = %+v", counts)
	}
}

func TestCollectQueuedReadsOnlyQueuedLines(t *testing.T) {
	t.Parallel()
	queue := collectQueued(strings.NewReader("starting\nQueued search abc123\nignored\nQueued search def456\n"))
	deadline := time.Now().Add(2 * time.Second)
	for queue.count() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := queue.count(); got != 2 {
		t.Fatalf("collected %d searches", got)
	}
}

func TestInNestedModule(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "go.mod"), []byte("module nested\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "root.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if !inNestedModule("nested/main.go") {
		t.Error("a file under a nested go.mod wasn't excluded")
	}
	if inNestedModule("root.go") {
		t.Error("a root file was called nested")
	}
}
