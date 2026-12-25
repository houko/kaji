//go:build !js && !ios && !android

package service

import (
	"bytes"
	"encoding/xml"
	"flag"
	"os"
	"path/filepath"
	"strings"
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

func TestRenderUnitEdgeCases(t *testing.T) {
	spec := Spec{
		Binary:  "/usr/bin/kaji",
		Home:    "/home/user/.kaji",
		Listen:  "127.0.0.1:6767",
		LogPath: "/home/user/.kaji/daemon.log",
		PathEnv: "",
	}
	got := RenderUnit(spec)
	if !containsLine(got, "Environment=PATH=") {
		t.Fatalf("empty PathEnv should not be quoted:\n%s", got)
	}
	if !containsLine(got, "ExecStart=/usr/bin/kaji daemon run --home /home/user/.kaji --listen 127.0.0.1:6767 --service-managed") {
		t.Fatalf("unexpected ExecStart:\n%s", got)
	}
	spec.PathEnv = `/usr/bin:/my dir/$HOME/100%`
	got = RenderUnit(spec)
	if !containsLine(got, `Environment="PATH=/usr/bin:/my dir/$$HOME/100%%"`) {
		t.Fatalf("special PathEnv quoting mismatch:\n%s", got)
	}
}

func containsLine(doc, line string) bool {
	for start := 0; start < len(doc); {
		end := start
		for end < len(doc) && doc[end] != '\n' {
			end++
		}
		if doc[start:end] == line {
			return true
		}
		start = end + 1
	}
	return false
}

func TestWriteXMLTextParity(t *testing.T) {
	inputs := []string{
		"",
		"/usr/bin/kaji",
		`a & b < c > d "e" 'f'`,
		"tab\tnewline\ncr\r",
		"prefix & 日本語 <tag> \x01 end",
	}
	for _, in := range inputs {
		var want bytes.Buffer
		_ = xml.EscapeText(&want, []byte(in))
		var got strings.Builder
		writeXMLText(&got, in)
		if got.String() != want.String() {
			t.Errorf("writeXMLText(%q) = %q, want %q", in, got.String(), want.String())
		}
	}
}
