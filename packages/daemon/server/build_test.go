package server

import (
	"runtime/debug"
	"testing"
)

func TestBuildChannel(t *testing.T) {
	old := Channel
	t.Cleanup(func() { Channel = old })
	for channel, want := range map[string]string{"": "dev", "dev": "dev", "Release": "dev", "beta": "dev", "release": "release"} {
		Channel = channel
		if got := BuildChannel(); got != want {
			t.Errorf("Channel %q reports %q, want %q", channel, got, want)
		}
	}
}

func TestBuildCommit(t *testing.T) {
	old := Commit
	t.Cleanup(func() { Commit = old })
	Commit = "50722d5e0123456789"
	if got := BuildCommit(); got != "50722d5e" {
		t.Errorf("stamped commit = %q", got)
	}
	for _, tc := range []struct {
		settings []debug.BuildSetting
		want     string
	}{
		{nil, ""},
		{[]debug.BuildSetting{{Key: "vcs.modified", Value: "true"}}, ""},
		{[]debug.BuildSetting{{Key: "vcs.revision", Value: "50722d5e0123"}, {Key: "vcs.modified", Value: "false"}}, "50722d5e"},
		{[]debug.BuildSetting{{Key: "vcs.revision", Value: "50722d5e0123"}, {Key: "vcs.modified", Value: "true"}}, "50722d5e-dirty"},
	} {
		if got := commitFromSettings(tc.settings); got != tc.want {
			t.Errorf("commitFromSettings(%v) = %q, want %q", tc.settings, got, tc.want)
		}
	}
}
