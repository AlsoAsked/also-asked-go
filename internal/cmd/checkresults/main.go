// Command checkresults compares the conformance results file, which the
// scenario tests write, with the scenario manifest, through the conformance
// repository's own check (CONTRACT.md, "Runners"). It takes the SDK version
// from version.go and the contract tag from the contract itself, never from
// the results file under test, and adds --socket-pass when ALSOASKED_PASSES
// lists the socket pass.
//
// Usage: go run ./internal/cmd/checkresults
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "checkresults:", err)
		os.Exit(1)
	}
}

func run() error {
	version, err := match("version.go", `(?m)^const version = "([^"]+)"$`)
	if err != nil {
		return err
	}
	contract, err := match("conformance/CONTRACT.md", "Contract version: `(contract-v\\d[^`]*)`")
	if err != nil {
		return err
	}
	results := env("ALSOASKED_RESULTS")
	if results == "" {
		results = ".cache/conformance-results.json"
	}
	args := arguments(version, contract, results, env("ALSOASKED_PASSES"))
	command := exec.CommandContext(context.Background(), "python3", args...) //nolint:gosec // The conformance repository's checker, with this tool's own arguments.
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("check_results.py: %w", err)
	}
	return nil
}

// arguments builds the checker's arguments; the socket flag is added when the
// pass list includes the socket pass.
func arguments(version, contract, results, passes string) []string {
	args := []string{
		"conformance/tools/check_results.py", results, "--language", "go",
		"--skips", "conformance-skips.json", "--sdk-version", version, "--contract", contract,
	}
	for pass := range strings.SplitSeq(passes, ",") {
		if pass == "socket" {
			args = append(args, "--socket-pass")
			break
		}
	}
	return args
}

// env reads a setting of the mise task that runs this tool.
func env(name string) string {
	return os.Getenv(name) //nolint:forbidigo // The tool's own settings; the SDK reads ALSOASKED_API_KEY only in env.go.
}

// match returns the first group of a pattern in a file.
func match(path, pattern string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // The tool reads fixed paths of the repository.
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	found := regexp.MustCompile(pattern).FindSubmatch(data)
	if found == nil {
		return "", fmt.Errorf("%s has no match for %s", path, pattern)
	}
	return string(found[1]), nil
}
