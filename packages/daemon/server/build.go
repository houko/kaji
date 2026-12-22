package server

import (
	"runtime/debug"
	"sync"
)

// Build channels reported by BuildChannel.
const (
	ChannelRelease = "release"
	ChannelDev     = "dev"
)

// Channel and Commit are stamped with -ldflags -X. Only the release workflow sets Channel, so any other build counts as a development build.
var Channel, Commit string

// BuildChannel returns ChannelRelease for a published release and ChannelDev for every other build.
func BuildChannel() string {
	if Channel == ChannelRelease {
		return ChannelRelease
	}
	return ChannelDev
}

var vcsCommit = sync.OnceValue(func() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return commitFromSettings(info.Settings)
})

func commitFromSettings(settings []debug.BuildSetting) string {
	var revision, suffix string
	for _, s := range settings {
		switch {
		case s.Key == "vcs.revision":
			revision = shortCommit(s.Value)
		case s.Key == "vcs.modified" && s.Value == "true":
			suffix = "-dirty"
		}
	}
	if revision == "" {
		return ""
	}
	return revision + suffix
}

// BuildCommit returns the short commit of this build, with -dirty for uncommitted changes, or "" when the build does not record it.
func BuildCommit() string {
	if Commit != "" {
		return shortCommit(Commit)
	}
	return vcsCommit()
}

func shortCommit(s string) string { return s[:min(len(s), 8)] }
