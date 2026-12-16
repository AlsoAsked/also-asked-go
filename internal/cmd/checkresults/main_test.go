package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMatchExtractsAGroupAndRefusesWhatDoesNotMatch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(path, []byte("version: 1.2.3\ncontract: contract-v1.4.5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := match(path, `version: ([0-9.]+)`)
	if err != nil || got != "1.2.3" {
		t.Errorf("match = %q, %v", got, err)
	}
	if _, err := match(path, `missing: ([0-9.]+)`); err == nil {
		t.Error("a pattern with no match succeeded")
	}
	if _, err := match(filepath.Join(dir, "absent"), `(x)`); err == nil {
		t.Error("a missing file succeeded")
	}
}

func TestArgumentsUseTheVersionContractAndSocketPass(t *testing.T) {
	t.Parallel()
	args := arguments("1.2.3", "contract-v9.9.9", ".cache/results.json", "in-process,socket")
	want := []string{
		"conformance/tools/check_results.py", ".cache/results.json", "--language", "go",
		"--skips", "conformance-skips.json", "--sdk-version", "1.2.3", "--contract", "contract-v9.9.9",
		"--socket-pass",
	}
	if !slices.Equal(args, want) {
		t.Errorf("args = %v, want %v", args, want)
	}
	if got := arguments("1.2.3", "contract-v9.9.9", "r.json", "in-process,wire"); slices.Contains(got, "--socket-pass") {
		t.Errorf("non-socket passes got --socket-pass: %v", got)
	}
}
