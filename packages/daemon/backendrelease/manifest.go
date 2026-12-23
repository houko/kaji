// Package backendrelease stages the CLI paired with a desktop release offered by NSGo.
package backendrelease

import (
	"cmp"
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/semver"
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

// Version accepts canonical desktop release tags, never arbitrary download paths. A tag has four numbers, vMAJOR.MINOR.PATCH.BUILD.
func Version(tag string) string {
	base, build := split(tag)
	for _, v := range []string{base, build} {
		if !semver.IsValid(v) || semver.Canonical(v) != v {
			return ""
		}
	}
	if pre := semver.Prerelease(build); pre != "" && pre != "-beta" && !strings.HasPrefix(pre, "-beta.") {
		return ""
	}
	return tag
}

// split reads a tag as two semantic versions, which order it when compared in turn: v1.2.3.4-beta is v1.2.3 and v4.0.0-beta.
func split(tag string) (base, build string) {
	core, pre, hasPre := strings.Cut(tag, "-")
	if hasPre {
		pre = "-" + pre
	}
	parts := strings.Split(core, ".")
	if len(parts) != 4 {
		return "", ""
	}
	return strings.Join(parts[:3], "."), "v" + parts[3] + ".0.0" + pre
}

func compare(a, b string) int {
	aBase, aBuild := split(a)
	bBase, bBuild := split(b)
	return cmp.Or(semver.Compare(aBase, bBase), semver.Compare(aBuild, bBuild))
}

// Newer accepts only NSGo's offered version, never a URL from the network or a development build.
func Newer(offered, current string) bool {
	v := Version("v" + offered)
	floor := "v" + strings.TrimPrefix(current, "v")
	return v != "" && Version(floor) != "" && compare(v, floor) > 0
}
