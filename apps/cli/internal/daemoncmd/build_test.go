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

func TestStatusNamesOneVersionUnlessBuildsDiffer(t *testing.T) {
	old, updated := Build{"0.2.0.128", "release", "50722d5e"}, Build{"0.2.0.164", "release", "7f60f0fa"}
	dev := Build{"0.2.0.164", "dev", "7f60f0fa"}
	for _, tc := range []struct {
		name           string
		cli, daemon    Build
		online, remote bool
		want           string
	}{
		{"same", updated, updated, true, false, "Version:  0.2.0.164 (release, 7f60f0fa)\n"},
		{"unreachable", old, Build{}, false, false, "CLI:      0.2.0.128 (release, 50722d5e)\n"},
		{"different", old, updated, true, false, "Daemon:   0.2.0.164 (release, 7f60f0fa)\nCLI:      0.2.0.128 (release, 50722d5e)\nWarning:  this CLI and the daemon are different builds\n"},
		{"development CLI", dev, updated, true, false, "Daemon:   0.2.0.164 (release, 7f60f0fa)\nCLI:      0.2.0.164 (dev, 7f60f0fa)\nWarning:  this CLI is a development build, which does not follow the version of the daemon\n"},
		{"other host", old, updated, true, true, "Daemon:   0.2.0.164 (release, 7f60f0fa)\nCLI:      0.2.0.128 (release, 50722d5e)\nWarning:  the CLI of this computer and the daemon of the other host are different builds\n"},
	} {
		if got := buildLines(tc.cli, tc.daemon, tc.online, tc.remote); got != tc.want {
			t.Errorf("%s:\n%swant:\n%s", tc.name, got, tc.want)
		}
	}
}
