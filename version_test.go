package alsoasked

import (
	"regexp"
	"strings"
	"testing"
)

// userAgentPattern is the conformance suite's User-Agent pattern
// (conformance/tools/expand.py), narrowed to Go.
var userAgentPattern = regexp.MustCompile(`^also-asked-go/[^ ]+ \([^ /()]+/[^ ()]+\)( .+)?$`)

// TestUserAgentHasTheContractForm checks the User-Agent with and without a
// suffix against the contract's form.
func TestUserAgentHasTheContractForm(t *testing.T) {
	t.Parallel()
	for suffix, want := range map[string]string{"": "", "my-app/1.2": " my-app/1.2"} {
		agent := userAgent(suffix)
		if !userAgentPattern.MatchString(agent) {
			t.Errorf("userAgent(%q) = %q doesn't match %v", suffix, agent, userAgentPattern)
		}
		if prefix := "also-asked-go/" + version + " (go/"; !strings.HasPrefix(agent, prefix) {
			t.Errorf("userAgent(%q) = %q doesn't start with %q", suffix, agent, prefix)
		}
		if !strings.HasSuffix(agent, ")"+want) {
			t.Errorf("userAgent(%q) = %q doesn't end with %q", suffix, agent, want)
		}
	}
}
