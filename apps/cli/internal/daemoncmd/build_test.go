//go:build !js

package daemoncmd

import "testing"

func TestBuildLabel(t *testing.T) {
	for want, b := range map[string]Build{
		"0.1.0.1 (dev, 50722d5e)": {"0.1.0.1", "dev", "50722d5e"},
		"0.1.0.1 (release)":       {"0.1.0.1", "release", ""},
		"0.1.0 (unknown build)":   DaemonBuild(map[string]any{"version": "0.1.0"}),
	} {
		if got := b.String(); got != want {
			t.Errorf("label = %q, want %q", got, want)
		}
	}
}

func TestBuildDiffers(t *testing.T) {
	cli := Build{"0.1.0.1", "dev", "50722d5e"}
	for _, tc := range []struct {
		daemon Build
		want   bool
	}{
		{cli, false},
		{Build{Version: "0.1.0.1"}, false},
		{Build{"0.1.0.1", "dev", ""}, false},
		{Build{Version: "0.1.0"}, true},
		{Build{"0.1.0.1", "release", "50722d5e"}, true},
		{Build{"0.1.0.1", "dev", "7f60f0fa"}, true},
	} {
		if got := cli.Differs(tc.daemon); got != tc.want {
			t.Errorf("differs(%v) = %v, want %v", tc.daemon, got, tc.want)
		}
	}
}
