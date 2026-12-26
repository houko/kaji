// Package backendrelease stages the CLI paired with a desktop release offered by NSGo.
package backendrelease

import (
	"cmp"
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"go.yaml.in/yaml/v3"
)

const (
	Repository = "yldm-ai/kaji"
	Index      = "kaji-backend.yaml"
	MaxSize    = 256 << 20
)

// PublicKey is updates.key of apps/kaji/nsgo.yaml, for the standalone CLI, which does not embed that file.
const PublicKey = "SUvqPpqpvhbNxiAKmYWZdGJYH9K/3a7UjOMj7kJYuSw="

// Key reads the same trust root used by the desktop updater.
func Key(project []byte) (updatekey.PublicKey, error) {
	var p struct{ Updates struct{ Key string } }
	if err := yaml.Unmarshal(project, &p); err != nil {
		return updatekey.PublicKey{}, err
	}
	return updatekey.ParsePublic(p.Updates.Key)
}

type Release struct {
	Tag      string
	SHA256   string
	Size     int64
	download func(context.Context, string) (string, error)
}

func (r Release) Version() string { return strings.TrimPrefix(Version(r.Tag), "v") }

// parsedVersion is a zero-allocation view into a 4-part version string vMAJOR.MINOR.PATCH.BUILD[-PRE][+META].
type parsedVersion struct {
	nums [4]string
	pre  string // prerelease without leading '-', excluding '+build' metadata
	meta bool   // true if '+build' metadata was present
}

// parseFourPart parses vA.B.C.D[-PRE][+META] (or vA.B.C[-PRE][+META] when allowThree is true, filling D="0").
// It matches semver.IsValid on both vA.B.C and vD.0.0[-PRE][+META] without allocating.
func parseFourPart(s string, requireV, allowThree, normalizeDevCommit bool) (parsedVersion, bool) {
	var out parsedVersion
	if len(s) == 0 {
		return out, false
	}
	if s[0] == 'v' {
		s = s[1:]
	} else if requireV {
		return out, false
	}

	// Single-pass parse of 3 or 4 dot-separated canonical non-negative integers up to '-' or end.
	count := 0
	start := 0
	hasPre := false
	tailIdx := len(s)
	for i := 0; i <= len(s); i++ {
		if i < len(s) {
			c := s[i]
			if c >= '0' && c <= '9' {
				continue
			}
			if c == '.' {
				if count >= 4 || i == start || (i-start > 1 && s[start] == '0') {
					return out, false
				}
				out.nums[count] = s[start:i]
				count++
				start = i + 1
				continue
			}
			if c == '-' {
				hasPre = true
				tailIdx = i + 1
			} else {
				return out, false
			}
		}
		if count >= 4 || i == start || (i-start > 1 && s[start] == '0') {
			return out, false
		}
		out.nums[count] = s[start:i]
		count++
		break
	}
	if count == 3 && allowThree {
		out.nums[3] = "0"
	} else if count != 4 {
		return out, false
	}

	if hasPre {
		tail := s[tailIdx:]
		pre, build, hasMeta := strings.Cut(tail, "+")
		if normalizeDevCommit && !hasMeta && len(pre) == 44 && strings.HasPrefix(pre, "dev.") {
			pre = "dev"
		}
		if !isValidPrerelease(pre) {
			return out, false
		}
		if hasMeta {
			if !isValidBuildMeta(build) {
				return out, false
			}
			out.meta = true
		}
		out.pre = pre
	}
	return out, true
}

func isIdentChar(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-'
}

func isValidPrerelease(s string) bool {
	if len(s) == 0 {
		return false
	}
	start := 0
	allDigits := true
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != '.' {
			c := s[i]
			if c < '0' || c > '9' {
				allDigits = false
				if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-') {
					return false
				}
			}
			continue
		}
		segLen := i - start
		if segLen == 0 || (segLen > 1 && s[start] == '0' && allDigits) {
			return false
		}
		start = i + 1
		allDigits = true
	}
	return true
}

func isValidBuildMeta(s string) bool {
	if len(s) == 0 {
		return false
	}
	start := 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != '.' {
			if !isIdentChar(s[i]) {
				return false
			}
			continue
		}
		if i == start {
			return false
		}
		start = i + 1
	}
	return true
}

func isAllDigits(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func compareUintStrings(a, b string) int {
	if len(a) != len(b) {
		return cmp.Compare(len(a), len(b))
	}
	return strings.Compare(a, b)
}

func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	for a != "" && b != "" {
		var ai, bi string
		ai, a, _ = strings.Cut(a, ".")
		bi, b, _ = strings.Cut(b, ".")
		if ai == bi {
			continue
		}
		aNum, bNum := isAllDigits(ai), isAllDigits(bi)
		if aNum && bNum {
			return compareUintStrings(ai, bi)
		}
		if aNum {
			return -1
		}
		if bNum {
			return 1
		}
		return strings.Compare(ai, bi)
	}
	if a == "" {
		return -1
	}
	return 1
}

func compareParsed(a, b parsedVersion) int {
	for i := range 4 {
		if c := compareUintStrings(a.nums[i], b.nums[i]); c != 0 {
			return c
		}
	}
	return comparePrerelease(a.pre, b.pre)
}

func isReleaseTag(p parsedVersion) bool {
	if p.meta {
		return false
	}
	if p.pre != "" && p.pre != "beta" && !strings.HasPrefix(p.pre, "beta.") {
		return false
	}
	return true
}

// Version accepts canonical desktop release tags, never arbitrary download paths. A tag has four numbers, vMAJOR.MINOR.PATCH.BUILD.
func Version(tag string) string {
	p, ok := parseFourPart(tag, true, false, false)
	if !ok || !isReleaseTag(p) {
		return ""
	}
	return tag
}

// older reports whether build version a is known to come before b. It also reads what release tags exclude: the three numbers of the first builds, 0.1.0 being 0.1.0.0, and development versions such as 0.1.0.5-dev.11, which is between 0.1.0.4 and 0.1.0.5. The commit of 0.1.0-dev.<commit> says nothing about age. A version it cannot read has no order.
func older(a, b string) bool {
	pa, okA := parseFourPart(a, false, true, true)
	if !okA {
		return false
	}
	pb, okB := parseFourPart(b, false, true, true)
	if !okB {
		return false
	}
	return compareParsed(pa, pb) < 0
}

// Downgrade reports whether replacing a daemon of version running with one of version next is known to go back to an older build. Unlike in older, two development builds have no order: their numbers count the commits of whatever branch they came from. Neither has a development build without a count, such as 0.1.0-dev.<commit>, nor a version it cannot read.
func Downgrade(running, next string) bool {
	pNext, okNext := parseFourPart(next, false, true, true)
	if !okNext {
		return false
	}
	pRun, okRun := parseFourPart(running, false, true, true)
	if !okRun {
		return false
	}
	if compareParsed(pNext, pRun) >= 0 {
		return false
	}
	runningCount, runningDev := strings.CutPrefix(pRun.pre, "dev")
	nextCount, nextDev := strings.CutPrefix(pNext.pre, "dev")
	return !(runningDev && nextDev) && !(runningDev && runningCount == "") && !(nextDev && nextCount == "")
}

// Newer accepts only NSGo's offered version, never a URL from the network or a development build.
func Newer(offered, current string) bool {
	if strings.HasPrefix(offered, "v") {
		return false
	}
	po, okO := parseFourPart(offered, false, false, false)
	if !okO || !isReleaseTag(po) {
		return false
	}
	pc, okC := parseFourPart(current, false, false, false)
	if !okC || !isReleaseTag(pc) {
		return false
	}
	return compareParsed(po, pc) > 0
}
