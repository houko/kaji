//go:build unix && !ios && !android

package daemoncmd

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// buildProgram builds a program that does nothing, with pkg as its main package.
func buildProgram(t *testing.T, pkg string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"go.mod": "module " + pkg + "\n\ngo 1.24\n", "main.go": "package main\n\nfunc main() {}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "kaji-cli")
	cmd := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-ldflags", "-s -w", "-o", bin, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v: %s", pkg, err, out)
	}
	return bin
}

func TestLinkCLIReplacesOnlyKaji(t *testing.T) {
	kaji, other := buildProgram(t, cliPackage), buildProgram(t, "example.com/other")
	next := filepath.Join(t.TempDir(), "next", "kaji-cli")
	symlink := func(target string) func(string) error {
		return func(link string) error { return os.Symlink(target, link) }
	}
	file := func(source string) func(string) error {
		return func(link string) error {
			data, err := os.ReadFile(source)
			if err != nil {
				return err
			}
			return os.WriteFile(link, data, 0o755)
		}
	}
	for _, tt := range []struct {
		name    string
		before  func(link string) error
		create  bool
		changed bool
		refused bool
	}{
		{name: "link to an older build", before: symlink(kaji), changed: true},
		{name: "link to a build that was removed", before: symlink("/gone/versions/0.2.0.170/kaji-cli"), changed: true},
		{name: "installed file", before: file(kaji), changed: true},
		{name: "link to this build", before: symlink(next)},
		{name: "no command"},
		{name: "no command, asked for", create: true, changed: true},
		{name: "link to another program", before: symlink(other), refused: true},
		{name: "dangling link to another program", before: symlink("/gone/bin/other"), refused: true},
		{name: "script of the user", before: func(link string) error { return os.WriteFile(link, []byte("#!/bin/sh\n"), 0o755) }, create: true, refused: true},
		{name: "directory", before: func(link string) error { return os.Mkdir(link, 0o755) }, refused: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			link := filepath.Join(t.TempDir(), "bin", "kaji")
			if tt.before != nil {
				if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := tt.before(link); err != nil {
					t.Fatal(err)
				}
			}
			was, _ := os.Lstat(link)
			changed, err := linkCLI(link, next, tt.create)
			if changed != tt.changed || errors.Is(err, errNotKaji) != tt.refused || !tt.refused && err != nil {
				t.Fatalf("changed %v, %v", changed, err)
			}
			if tt.changed {
				if target, err := os.Readlink(link); err != nil || target != next {
					t.Errorf("the command is %q, %v", target, err)
				}
			} else if is, _ := os.Lstat(link); (was == nil) != (is == nil) || was != nil && !os.SameFile(was, is) {
				t.Error("the command was touched")
			}
			if left, _ := filepath.Glob(link + ".new-*"); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

func TestWhichDaemonDecidesAboutTheCommand(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	home, other := filepath.Join(user, "dogfood"), filepath.Join(user, "trial")
	link, err := devrelease.CLILink()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "daemon-builds", "versions", "0.2.0.170", "kaji-cli"), link); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, home string
		service    bool
		want       bool
	}{
		{"user service", other, true, true},
		{"default home", filepath.Join(user, ".kaji"), false, true},
		{"home of the linked build", home, false, true},
		{"trial daemon", other, false, false},
	} {
		if got := ownsCLI(tt.home, link, tt.service); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
	// This test binary is no kaji CLI, so it never becomes the command, whatever daemon it plays.
	before, _ := os.Readlink(link)
	followDaemon(home, "/some/test.binary", true)
	if after, _ := os.Readlink(link); after != before {
		t.Errorf("a test binary became the kaji command: %s", after)
	}
}

func TestVersionNamesTheDaemonsOnlyWhenItDiffers(t *testing.T) {
	version := server.Version
	t.Cleanup(func() { server.Version = version })
	server.Version = "0.2.0.170"
	home := t.TempDir()
	if note := versionNote(home); note != "" {
		t.Errorf("without a daemon: %q", note)
	}
	runningDaemon(t, home, "0123")
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for daemon, want := range map[string]string{
		"0.2.0.170": "",
		"0.2.0.178": "The daemon is version 0.2.0.178; `kaji daemon link-cli` makes this command the same.",
	} {
		if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), Version: daemon}); err != nil {
			t.Fatal(err)
		}
		if note := versionNote(home); note != want || strings.Contains(note, "\n") {
			t.Errorf("daemon %s: %q, want %q", daemon, note, want)
		}
	}
}
