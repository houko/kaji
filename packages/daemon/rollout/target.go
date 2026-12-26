//go:build !js && !ios && !android

package rollout

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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

// Promoter is a Target for everybody else. The nodes receive the build from this computer over SSH, and it is only uploaded and offered after it worked on them.
type Promoter interface {
	// Complete adds to b what everybody else needs and no node does. It leaves b as it is.
	Complete(ctx context.Context, b Build) (Build, error)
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

func isLowerHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
}

// isUploadID matches ^[0-9a-f]{12}-[0-9a-f]{12}$ without regex overhead.
func isUploadID(s string) bool {
	if len(s) != 25 || s[12] != '-' {
		return false
	}
	for i := 0; i < 12; i++ {
		if !isLowerHex(s[i]) {
			return false
		}
	}
	for i := 13; i < 25; i++ {
		if !isLowerHex(s[i]) {
			return false
		}
	}
	return true
}

// uploadID names the build at a target. Two builds of a commit with different bytes, from two computers for example, have different names, so an upload never changes under a node.
func (b Build) uploadID() string {
	var keyStack [8]string
	platforms := keyStack[:0]
	if len(b.Binaries) > len(keyStack) {
		platforms = make([]string, 0, len(b.Binaries))
	}
	for p := range b.Binaries {
		platforms = append(platforms, p)
	}
	slices.Sort(platforms)

	var bufStack [512]byte
	buf := bufStack[:0]
	for _, platform := range platforms {
		buf = append(buf, platform...)
		buf = append(buf, ' ')
		buf = append(buf, b.Binaries[platform].SHA256...)
		buf = append(buf, '\n')
	}
	sum := sha256.Sum256(buf)
	var out [25]byte
	copy(out[:12], b.Commit[:12])
	out[12] = '-'
	hex.Encode(out[13:], sum[:6])
	return string(out[:])
}

// fileName is the name of the build for platform at a target, the same as in a release.
func fileName(platform string) string {
	switch platform {
	case "darwin/arm64":
		return "kaji-cli-darwin-arm64"
	case "darwin/amd64":
		return "kaji-cli-darwin-amd64"
	case "linux/amd64":
		return "kaji-cli-linux-amd64"
	case "linux/arm64":
		return "kaji-cli-linux-arm64"
	case "windows/amd64":
		return "kaji-cli-windows-amd64"
	default:
		return "kaji-cli-" + strings.ReplaceAll(platform, "/", "-")
	}
}

// upload is a build at a target.
type upload struct {
	id string
	at time.Time
}

// outdated returns the uploads to remove: all but current and the newest others.
func outdated(all []upload, current string) []upload {
	const keepOthers = keepBuilds - 1
	// Track indices of the newest keepOthers non-current uploads in one O(n) pass.
	var topIdx [keepOthers]int
	topLen := 0
	nonCurrent := 0
	for i, u := range all {
		if u.id == current {
			continue
		}
		nonCurrent++
		if topLen < keepOthers {
			pos := topLen
			for pos > 0 && u.at.After(all[topIdx[pos-1]].at) {
				topIdx[pos] = topIdx[pos-1]
				pos--
			}
			topIdx[pos] = i
			topLen++
		} else if keepOthers > 0 && u.at.After(all[topIdx[keepOthers-1]].at) {
			pos := keepOthers - 1
			for pos > 0 && u.at.After(all[topIdx[pos-1]].at) {
				topIdx[pos] = topIdx[pos-1]
				pos--
			}
			topIdx[pos] = i
		}
	}
	if nonCurrent <= keepOthers {
		return nil
	}
	out := make([]upload, 0, nonCurrent-keepOthers)
	for i, u := range all {
		if u.id == current {
			continue
		}
		kept := false
		for j := 0; j < topLen; j++ {
			if topIdx[j] == i {
				kept = true
				break
			}
		}
		if !kept {
			out = append(out, u)
		}
	}
	return out
}
