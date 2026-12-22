//go:build !js

package daemoncmd

import (
	"fmt"

	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// build identifies the build of a kaji binary. Channel is empty for a daemon that predates it.
type build struct {
	Version string `json:"version"`
	Channel string `json:"channel,omitempty"`
	Commit  string `json:"commit,omitempty"`
}

func cliBuild() build {
	return build{server.Version, server.BuildChannel(), server.BuildCommit()}
}

func daemonBuild(status map[string]any) build {
	text := func(key string) string { s, _ := status[key].(string); return s }
	return build{text("version"), text("channel"), text("commit")}
}

func (b build) String() string {
	channel := b.Channel
	if channel == "" {
		channel = "unknown build"
	}
	if b.Commit != "" {
		channel += ", " + b.Commit
	}
	return fmt.Sprintf("%s (%s)", b.Version, channel)
}

// differs reports whether two builds are known to differ. What an older daemon does not report is not a difference.
func (b build) differs(other build) bool {
	known := func(a, b string) bool { return a != "" && b != "" && a != b }
	return known(b.Version, other.Version) || known(b.Channel, other.Channel) || known(b.Commit, other.Commit)
}
