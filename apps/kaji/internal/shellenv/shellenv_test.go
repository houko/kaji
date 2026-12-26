//go:build !js && !windows && !ios && !android

package shellenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseIgnoresRcNoise(t *testing.T) {
	out := []byte("welcome banner\nMARKA=1\x00PATH=/opt/bin:/usr/bin\x00MULTI=line1\nline2\x00MARKtrailing prompt")
	env, err := parse(out, "MARK")
	if err != nil {
		t.Fatal(err)
	}
	if env["A"] != "1" || env["PATH"] != "/opt/bin:/usr/bin" || env["MULTI"] != "line1\nline2" {
		t.Fatalf("parsed %v", env)
	}
	if _, err := parse([]byte("no marker here"), "MARK"); err == nil {
		t.Fatal("expected a missing-marker error")
	}
	if _, err := parse([]byte("MARKA=1\x00MARK"), "MARK"); err == nil {
		t.Fatal("an environment without PATH must be rejected")
	}
}

func TestApplyMergesLoginShellEnv(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "fakesh")
	// The fake login shell prints rc noise, then runs the probe command with an extra variable and PATH entry, as a profile would add.
	script := "#!/bin/sh\nfor a; do last=$a; done\necho 'rc noise'\nKAJI_SHELLENV_TEST=from-login PATH=/kaji/test/bin:$PATH exec /bin/sh -c \"$last\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", fake)
	t.Setenv("TERM", "")
	t.Setenv("KAJI_SHELLENV_TEST", "")
	t.Setenv("PATH", os.Getenv("PATH"))
	t.Setenv(timeoutEnvKey, "10000")

	res := Apply(nil)
	if !res.Applied || res.Err != nil {
		t.Fatalf("apply failed: %+v", res)
	}
	if res.Attempt != "interactive" {
		t.Fatalf("attempt = %q", res.Attempt)
	}
	if got := os.Getenv("KAJI_SHELLENV_TEST"); got != "from-login" {
		t.Fatalf("variable not merged: %q", got)
	}
	if res.PathAfter == res.PathBefore || filepath.SplitList(res.PathAfter)[0] != "/kaji/test/bin" {
		t.Fatalf("PATH not merged: %q", res.PathAfter)
	}
}

// A profile that leaves a program running in the background, such as a file watcher, hands it the shell's output. The shell has answered all the same.
func TestApplyWithBackgroundProgramOfProfile(t *testing.T) {
	dir := t.TempDir()
	fake, pid := filepath.Join(dir, "fakesh"), filepath.Join(dir, "pid")
	script := "#!/bin/sh\nfor a; do last=$a; done\nsleep 60 &\necho $! >> " + pid + "\nKAJI_SHELLENV_TEST=from-login exec /bin/sh -c \"$last\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pids, _ := os.ReadFile(pid)
		for _, id := range strings.Fields(string(pids)) {
			_ = exec.Command("kill", id).Run()
		}
	})
	t.Setenv("SHELL", fake)
	t.Setenv("TERM", "")
	t.Setenv("KAJI_SHELLENV_TEST", "")
	t.Setenv("PATH", os.Getenv("PATH"))
	t.Setenv(timeoutEnvKey, "20000")

	res := Apply(nil)
	if !res.Applied || res.Attempt != "interactive" {
		t.Fatalf("the shell's environment was not taken: %+v", res)
	}
	if got := os.Getenv("KAJI_SHELLENV_TEST"); got != "from-login" {
		t.Fatalf("variable not merged: %q", got)
	}
}

func TestApplySkipsTerminalLaunch(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	if res := Apply(nil); res.Applied || res.Skipped != "terminal" {
		t.Fatalf("expected a terminal skip, got %+v", res)
	}
}

func TestApplyKeepsEnvOnFailure(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "brokensh")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", fake)
	t.Setenv("TERM", "")
	before := os.Getenv("PATH")
	res := Apply(nil)
	if res.Applied || res.Err == nil {
		t.Fatalf("expected failure, got %+v", res)
	}
	if os.Getenv("PATH") != before {
		t.Fatal("PATH changed after a failed resolve")
	}
}

func TestMatchPasswdLine(t *testing.T) {
	cases := []struct {
		line  string
		user  string
		shell string
		ok    bool
	}{
		{"root:*:0:0:System Administrator:/var/root:/bin/sh", "root", "/bin/sh", true},
		{"rooter:*:501:20:User:/Users/rooter:/bin/zsh", "root", "", false},
		{"alice:*:501:20:Alice:/Users/alice:/opt/homebrew/bin/fish", "alice", "/opt/homebrew/bin/fish", true},
		{"short:x:1:2", "short", "", true},
		{"", "root", "", false},
	}
	for _, tc := range cases {
		got, ok := matchPasswdLine([]byte(tc.line), tc.user)
		if got != tc.shell || ok != tc.ok {
			t.Errorf("matchPasswdLine(%q, %q) = (%q, %v), want (%q, %v)", tc.line, tc.user, got, ok, tc.shell, tc.ok)
		}
	}
}
