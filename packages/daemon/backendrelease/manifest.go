// Package backendrelease stages the CLI paired with a desktop release offered by NSGo.
package backendrelease

import (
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

// Version accepts canonical desktop release tags, never arbitrary download paths.
func Version(tag string) string {
	v := tag
	if !semver.IsValid(v) || semver.Canonical(v) != v {
		return ""
	}
	if pre := semver.Prerelease(v); pre != "" && pre != "-beta" && !strings.HasPrefix(pre, "-beta.") {
		return ""
	}
	return v
}
