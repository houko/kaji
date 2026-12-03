//go:build !js && !ios && !android

package service

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var testSpec = Spec{
	Binary:  "/Users/dev/Applications/Kaji.app/Contents/MacOS/dev.yldm.kaji.kaji-cli",
	Home:    "/Users/dev/.kaji",
	Listen:  "127.0.0.1:6767",
	LogPath: "/Users/dev/.kaji/daemon & app.log",
	PathEnv: "/opt/homebrew/bin:/usr/bin:/bin",
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("%s differs:\n%s", name, got)
	}
}

func TestRenderPlistGolden(t *testing.T) {
	golden(t, "daemon.plist", RenderPlist(testSpec))
}

func TestRenderUnitGolden(t *testing.T) {
	spec := testSpec
	spec.Binary = "/home/dev/.kaji/bin/kaji"
	spec.Home = "/home/dev/.kaji"
	spec.LogPath = "/home/dev/.kaji/daemon.log"
	spec.PathEnv = "/home/dev/.local/bin:/usr/bin:/bin"
	spec.Listen = ""
	golden(t, "kaji.service", RenderUnit(spec))
}

func TestFilePaths(t *testing.T) {
	if got := FilePath("darwin", "/Users/dev"); got != "/Users/dev/Library/LaunchAgents/dev.yldm.kaji.daemon.plist" {
		t.Fatalf("darwin %q", got)
	}
	if got := FilePath("linux", "/home/dev"); got != "/home/dev/.config/systemd/user/kaji.service" {
		t.Fatalf("linux %q", got)
	}
	if FilePath("windows", "C:\\Users\\dev") != "" || Manager("windows") != "" {
		t.Fatal("windows has no user service")
	}
}

func TestSystemdQuote(t *testing.T) {
	cases := map[string]string{
		"/usr/bin/kaji":     "/usr/bin/kaji",
		"/home/my dir/kaji": `"/home/my dir/kaji"`,
		`PATH=/a:$HOME/b`:   `"PATH=/a:$$HOME/b"`,
		"100%":              `"100%%"`,
		"":                  `""`,
	}
	for in, want := range cases {
		if got := systemdQuote(in); got != want {
			t.Fatalf("%q: got %s want %s", in, got, want)
		}
	}
}
