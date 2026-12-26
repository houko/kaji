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
	t.Setenv("KAJI_HOME", t.TempDir())
	for _, tc := range []struct {
		name        string
		cli, daemon Build
		online      bool
		host        string
		home        any
		want        string
	}{
		{"same", updated, updated, true, "", nil, "Version:  0.2.0.164 (release, 7f60f0fa)\n"},
		{"unreachable", old, Build{}, false, "", nil, "CLI:      0.2.0.128 (release, 50722d5e)\n"},
		{"different", old, updated, true, "", nil, "Version:  daemon 0.2.0.164 (release, 7f60f0fa), but this CLI is 0.2.0.128 (release, 50722d5e); `kaji daemon link-cli` makes them one\n"},
		{"daemon of another home", old, updated, true, "", "/srv/kaji", "Version:  daemon 0.2.0.164 (release, 7f60f0fa), but this CLI is 0.2.0.128 (release, 50722d5e); `kaji daemon link-cli --home \"/srv/kaji\"` makes them one\n"},
		{"newer host", old, updated, true, "mini:6767", nil, "Version:  daemon 0.2.0.164 (release, 7f60f0fa), but this CLI is 0.2.0.128 (release, 50722d5e); update this computer with `kaji cluster roll`\n"},
		{"older host", updated, old, true, "mini:6767", nil, "Version:  daemon 0.2.0.128 (release, 50722d5e), but this CLI is 0.2.0.164 (release, 7f60f0fa); update that host with `kaji cluster roll --host mini:6767`\n"},
	} {
		if got := buildLines(tc.cli, tc.daemon, tc.online, versionFix(tc.cli, tc.daemon, tc.host, tc.home)); got != tc.want {
			t.Errorf("%s:\n%swant:\n%s", tc.name, got, tc.want)
		}
	}
}
