//go:build !js

package autoreview

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestGrantMatchersParity(t *testing.T) {
	refTargetOpt := regexp.MustCompile(`^(-[jkl]\d*|-[qsB]|--(jobs|keep-going|silent|quiet|offline|no-daemon|always-make)(=\d+)?|\d+)$`)
	refSubcmd := regexp.MustCompile(`^[A-Za-z][A-Za-z0-9:_-]*$`)
	for _, s := range []string{
		"", "4", "0", "12", "-j", "-j4", "-k", "-l8", "-q", "-s", "-B", "-qs", "-j4a",
		"--jobs", "--jobs=8", "--jobs=", "--jobs=abc", "--keep-going", "--silent", "--quiet",
		"--offline", "--no-daemon", "--always-make=1", "--file=x", "-f", "test", "test:unit",
		"build_all", "lint-fix", "1test", "-test", "test.a", "test/a", "CC=./evil",
	} {
		if got, want := isTargetOption(s), refTargetOpt.MatchString(s); got != want {
			t.Errorf("isTargetOption(%q) = %v, want %v", s, got, want)
		}
		if got, want := isSubcommandWord(s), refSubcmd.MatchString(s); got != want {
			t.Errorf("isSubcommandWord(%q) = %v, want %v", s, got, want)
		}
	}
	for _, p := range []string{"", ".", "..", "../a", "a/../b", "a/..", "a/..b", "a/b..", "a/b/c", "/abs/path"} {
		if got, want := hasDotDotSegment(p), slices.Contains(strings.Split(p, "/"), ".."); got != want {
			t.Errorf("hasDotDotSegment(%q) = %v, want %v", p, got, want)
		}
	}
}
