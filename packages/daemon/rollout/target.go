//go:build !js && !ios && !android

package rollout

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	uploadTimeout = 30 * time.Minute
	// linkLifetime is how long a node may take until it starts its download.
	linkLifetime = 15 * time.Minute
	// targetName marks what a rollout uploaded, which is all it ever removes.
	targetName = "kaji-rollout"
)

// Target is where builds are uploaded for the nodes to download. The nodes learn the SHA-256 of a build over SSH, so whoever can write to the target cannot make them run anything else.
type Target interface {
	fmt.Stringer
	// Upload makes the build available for all platforms. What is there already is not sent again.
	Upload(ctx context.Context, b Build) error
	// Link returns an address that gives a node the build for platform. It needs no credentials and expires.
	Link(ctx context.Context, b Build, platform string) (string, error)
	// Prune removes older builds but keeps b and as many as stay on this computer.
	Prune(ctx context.Context, b Build) error
}

// Promoter is a Target that offers a build to everybody after it worked on the nodes.
type Promoter interface {
	Promote(ctx context.Context, b Build) error
}

// NewTarget returns the target c names and checks that it is set up and that there are credentials for it. It is nil when the nodes receive builds over SSH. source is the URL of the repository that is followed.
func NewTarget(ctx context.Context, c protocol.RolloutConfig, source string) (Target, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	switch c.Target {
	case protocol.RolloutR2:
		return newR2(ctx, c.R2)
	case protocol.RolloutGitHub:
		gh, err := newGitHub(c.GitHub, source)
		if err != nil {
			return nil, err
		}
		if gh.tagCommit && isOfficial(source) {
			return newRelease(source, false)
		}
		return gh, nil
	case protocol.RolloutRelease:
		return newRelease(source, true)
	}
	return nil, nil
}

var uploadIDPattern = regexp.MustCompile(`^[0-9a-f]{12}-[0-9a-f]{12}$`)

// uploadID names the build at a target. Two builds of a commit with different bytes, from two computers for example, have different names, so an upload never changes under a node.
func (b Build) uploadID() string {
	h := sha256.New()
	for _, platform := range slices.Sorted(maps.Keys(b.Binaries)) {
		fmt.Fprintln(h, platform, b.Binaries[platform].SHA256)
	}
	return b.Commit[:12] + "-" + hex.EncodeToString(h.Sum(nil))[:12]
}

// fileName is the name of the build for platform at a target, the same as in a release.
func fileName(platform string) string { return "kaji-cli-" + strings.ReplaceAll(platform, "/", "-") }

// upload is a build at a target.
type upload struct {
	id string
	at time.Time
}

// outdated returns the uploads to remove: all but current and the newest others.
func outdated(all []upload, current string) []upload {
	others := slices.DeleteFunc(slices.Clone(all), func(u upload) bool { return u.id == current })
	slices.SortFunc(others, func(a, b upload) int { return b.at.Compare(a.at) })
	return others[min(len(others), keepBuilds-1):]
}
