package alsoasked_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// observationsFormat is the raw-observations document format of
// conformance/scenarios/schema/observations.schema.json.
const observationsFormat = "also-asked-observations/1"

// observationsPath is where the raw observations of one pass and lane go.
func observationsPath(suffix string) string {
	return filepath.Join(filepath.Dir(resultsPath()), "conformance-observations-"+suffix+".json")
}

// observationDocument builds the raw observations document of one pass.
func observationDocument(pass string, observations map[string]jsonObject) (jsonObject, error) {
	contract, err := contractVersion()
	if err != nil {
		return nil, err
	}
	document := jsonObject{
		"format":       observationsFormat,
		"sdk":          languageName,
		"sdkVersion":   alsoasked.SDKVersion,
		"contract":     contract,
		"runtime":      goRuntime(),
		"mode":         pass,
		"client":       "sync",
		"observations": observations,
	}
	if commit := contractCommit(); commit != "" {
		document["contractCommit"] = commit
	}
	return document, nil
}

// writeObservationDocument writes one raw observations document.
func writeObservationDocument(path string, document jsonObject) error {
	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the observations: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create the observations directory: %w", err)
	}
	if err := os.WriteFile(path, append(encoded, '\n'), 0o600); err != nil {
		return fmt.Errorf("write the observations: %w", err)
	}
	return nil
}

// checkerRequest sends one JSON-line request to the conformance repository's
// central checker in its --serve mode and returns the decoded answer. Each
// request starts a short-lived checker process and closes it with quit.
func checkerRequest(request jsonObject) (any, error) {
	command := exec.CommandContext(context.Background(), pythonBinary(), "-I", "-S", //nolint:gosec // The conformance repository's checker with this test's own arguments.
		filepath.Join(conformanceDir, "tools", "check_observations.py"), "--serve", "--language", languageName)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open check_observations.py stdin: %w", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open check_observations.py stdout: %w", err)
	}
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start check_observations.py: %w", err)
	}
	encoded, encodeErr := json.Marshal(request)
	if encodeErr != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, fmt.Errorf("encode the checker request: %w", encodeErr)
	}
	if _, writeErr := stdin.Write(append(encoded, '\n')); writeErr != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, fmt.Errorf("write the checker request: %w: %s", writeErr, strings.TrimSpace(stderr.String()))
	}
	reader := bufio.NewReader(stdout)
	line, readErr := reader.ReadBytes('\n')
	_, _ = io.WriteString(stdin, "{\"op\":\"quit\"}\n")
	_ = stdin.Close()
	if readErr == nil {
		_, _ = reader.ReadBytes('\n')
	}
	waitErr := command.Wait()
	if readErr != nil {
		return nil, fmt.Errorf("read the checker answer: %w: %s", readErr, strings.TrimSpace(stderr.String()))
	}
	decoded, decodeErr := decodeJSON(line)
	if decodeErr != nil {
		return nil, fmt.Errorf("decode the checker answer: %w: %s", decodeErr, strings.TrimSpace(stderr.String()))
	}
	if answer := asObject(decoded); answer != nil {
		if message := asString(answer["error"]); message != "" {
			return nil, fmt.Errorf("check_observations.py: %s", message)
		}
	}
	if waitErr != nil {
		return nil, fmt.Errorf("check_observations.py: %w: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	return decoded, nil
}

// checkObservationDocument checks observations with the central checker,
// writing the raw observations to dumpPath when it isn't empty.
func checkObservationDocument(
	observations map[string]jsonObject, pass, dumpPath string,
) (jsonObject, error) {
	document, err := observationDocument(pass, observations)
	if err != nil {
		return nil, err
	}
	if dumpPath != "" {
		if writeErr := writeObservationDocument(dumpPath, document); writeErr != nil {
			return nil, writeErr
		}
	}
	answer, err := checkerRequest(jsonObject{"op": "document", "document": document})
	if err != nil {
		return nil, err
	}
	results := asObject(answer)
	if results == nil {
		return nil, errors.New("check_observations.py gave no results document")
	}
	return results, nil
}

// resultFromChecker turns one central-checker result entry into a runResult.
func resultFromChecker(entry jsonObject) runResult {
	return runResult{
		status: asString(entry["status"]),
		passes: asStrings(entry["pass"]),
		reason: asString(entry["reason"]),
		note:   asString(entry["note"]),
		trace:  asObject(entry["trace"]),
	}
}

// addObservation records one raw observation under its pass and key.
func (s *conformanceState) addObservation(pass, key string, observation jsonObject) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.observations == nil {
		s.observations = map[string]map[string]jsonObject{}
	}
	if s.observations[pass] == nil {
		s.observations[pass] = map[string]jsonObject{}
	}
	s.observations[pass][key] = observation
}

// observationsSnapshot copies the observations of one pass.
func (s *conformanceState) observationsSnapshot(pass string) map[string]jsonObject {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := map[string]jsonObject{}
	maps.Copy(copied, s.observations[pass])
	return copied
}

// checkPass checks every observation of one pass with the central checker and
// merges its results.
func (s *conformanceState) checkPass(t *testing.T, pass string) {
	t.Helper()
	observations := s.observationsSnapshot(pass)
	if len(observations) == 0 {
		return
	}
	document, err := checkObservationDocument(observations, pass, observationsPath(pass))
	if err != nil {
		t.Errorf("check observations (%s): %v", pass, err)
		return
	}
	s.mergeResults(observations, asObject(document["results"]))
}

// checkExtra checks a separate lane's observations (for example the request
// form of the webhook vectors) and merges their results.
func (s *conformanceState) checkExtra(
	t *testing.T, suffix, pass string, observations map[string]jsonObject,
) {
	t.Helper()
	if len(observations) == 0 {
		return
	}
	document, err := checkObservationDocument(observations, pass, observationsPath(suffix))
	if err != nil {
		t.Errorf("check observations (%s): %v", suffix, err)
		return
	}
	s.mergeResults(observations, asObject(document["results"]))
}

// mergeResults records a central checker results map for the observed keys.
func (s *conformanceState) mergeResults(
	observations map[string]jsonObject, results jsonObject,
) {
	for key := range observations {
		entry := asObject(results[key])
		if entry == nil {
			continue
		}
		s.record(key, resultFromChecker(entry))
	}
}

// resultSnapshot copies one result entry.
func (s *conformanceState) resultSnapshot(key string) (resultEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.results[key]
	if entry == nil {
		return resultEntry{}, false
	}
	copied := *entry
	copied.passes = append([]string(nil), entry.passes...)
	if entry.notApplicable != nil {
		copied.notApplicable = map[string]string{}
		maps.Copy(copied.notApplicable, entry.notApplicable)
	}
	return copied, true
}
