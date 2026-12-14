// Command coverfloor checks the coverage floors of plan section 4.1 against a
// Go coverage profile: 90 % of statements over the shipped code, and 100 % of
// the webhook, retry and error files. The generated locale constants are the
// only exclusion. COVERAGE_FLOOR and COVERAGE_CRITICAL_FLOOR, which the CI
// workflow's coverage-floor block sets, override the two numbers.
//
// Usage: go run ./internal/cmd/coverfloor [cover.out]
package main

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

const modulePrefix = "github.com/AlsoAsked/also-asked-go/"

// excluded files are not shipped code: the generated locale constants.
var excluded = map[string]string{
	"locales_gen.go": "generated locale constants (plan section 4.1)",
}

// critical files need the critical floor: the webhook, retry and error files.
var critical = []string{
	"webhooks.go", "webhookdecode.go", "retry.go", "policy.go", "errors.go", "errbuild.go", "messages.go",
}

// block is one statement block of the profile, summed over the test binaries
// that report it.
type block struct {
	file       string
	span       string
	statements int
	count      int
}

func main() {
	profile := "cover.out"
	if len(os.Args) > 1 {
		profile = os.Args[1]
	}
	blocks, err := read(profile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "coverfloor:", err)
		os.Exit(1)
	}
	overall := floorFromEnv("COVERAGE_FLOOR", 90)
	strict := floorFromEnv("COVERAGE_CRITICAL_FLOOR", 100)
	if problems := check(blocks, overall, strict); len(problems) > 0 {
		for _, problem := range problems {
			fmt.Fprintln(os.Stderr, "coverfloor:", problem)
		}
		os.Exit(1)
	}
}

func floorFromEnv(name string, fallback float64) float64 {
	if value, err := strconv.ParseFloat(os.Getenv(name), 64); err == nil { //nolint:forbidigo // The CI workflow's coverage-floor settings, not the SDK's.
		return value
	}
	return fallback
}

// read parses a profile and merges identical blocks of several test binaries.
func read(path string) (map[string]*block, error) {
	file, err := os.Open(path) //nolint:gosec // The profile the coverage task wrote.
	if err != nil {
		return nil, fmt.Errorf("open the profile: %w", err)
	}
	defer file.Close()
	blocks := map[string]*block{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "mode:") || line == "" {
			continue
		}
		location, rest, found := strings.Cut(line, " ")
		name, span, hasSpan := strings.Cut(location, ":")
		fields := strings.Fields(rest)
		if !found || !hasSpan || len(fields) != 2 {
			return nil, fmt.Errorf("unreadable profile line %q", line)
		}
		statements, err1 := strconv.Atoi(fields[0])
		count, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("unreadable profile line %q", line)
		}
		name = strings.TrimPrefix(name, modulePrefix)
		if blocks[location] == nil {
			blocks[location] = &block{file: name, span: span, statements: statements}
		}
		blocks[location].count += count
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read the profile: %w", err)
	}
	return blocks, nil
}

// tally is the statements of a file and how many ran.
type tally struct {
	total, covered int
	missed         []string
}

func (t tally) percent() float64 {
	if t.total == 0 {
		return 100
	}
	return 100 * float64(t.covered) / float64(t.total)
}

// check prints the table and returns the floors that are missed.
func check(blocks map[string]*block, overall, strict float64) []string {
	files := map[string]*tally{}
	var sum tally
	for _, item := range blocks {
		if _, skip := excluded[item.file]; skip {
			continue
		}
		entry := files[item.file]
		if entry == nil {
			entry = &tally{}
			files[item.file] = entry
		}
		entry.total += item.statements
		sum.total += item.statements
		if item.count > 0 {
			entry.covered += item.statements
			sum.covered += item.statements
		} else {
			entry.missed = append(entry.missed, item.span)
		}
	}
	var problems []string
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(os.Stdout, "%6.1f%%  %s\n", files[name].percent(), name)
	}
	fmt.Fprintf(os.Stdout, "%6.1f%%  total (floor %g%%)\n", sum.percent(), overall)
	if sum.percent() < overall {
		problems = append(problems, fmt.Sprintf("total coverage %.1f%% is below %g%%", sum.percent(), overall))
	}
	for _, name := range critical {
		entry := files[name]
		if entry == nil {
			problems = append(problems, name+" is missing from the profile")
			continue
		}
		if entry.percent() < strict {
			sort.Strings(entry.missed)
			problems = append(problems, fmt.Sprintf("%s: %.1f%% is below %g%%; uncovered: %s",
				name, entry.percent(), strict, strings.Join(entry.missed, " ")))
		}
	}
	return problems
}
