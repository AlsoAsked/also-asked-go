package alsoasked

import (
	"runtime"
	"strings"
)

// version is the SDK's version, sent in the User-Agent. The release task checks
// that it matches the tag.
const version = "1.0.2"

// userAgent returns the User-Agent every request sends: also-asked-go/<version>
// (go/<Go version>), then a space and suffix when there is one.
func userAgent(suffix string) string {
	goVersion := strings.TrimPrefix(runtime.Version(), "go")
	if strings.ContainsAny(goVersion, " ()/") {
		// A development toolchain's version holds spaces and a date.
		goVersion = "devel"
	}
	agent := "also-asked-go/" + version + " (go/" + goVersion + ")"
	if suffix != "" {
		agent += " " + suffix
	}
	return agent
}
