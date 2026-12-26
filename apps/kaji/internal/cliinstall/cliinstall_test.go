//go:build unix && !ios && !android

package cliinstall

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEnv(t *testing.T, shell string) Env {
	t.Helper()
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "dev.example.kaji-cli")
	if err := os.WriteFile(src, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return Env{Home: home, Source: src, GOOS: "darwin", Shell: shell, PathEnv: "/usr/bin:/bin"}
}

func TestInstallLinksCLIAndUpdatesRC(t *testing.T) {
	e := testEnv(t, "/bin/zsh")
	if st := GetStatus(e); !st.Available || st.Installed {
		t.Fatalf("initial status %+v", st)
	}
	st, err := Install(e)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Installed || !st.Owned || !st.ShellUpdated {
		t.Fatalf("status after install %+v", st)
	}
	if link, _ := os.Readlink(filepath.Join(e.Home, ".local", "bin", "kaji")); link != e.Source {
		t.Fatalf("link points to %q", link)
	}
	rc, _ := os.ReadFile(filepath.Join(e.Home, ".zshenv"))
	if !strings.Contains(string(rc), `export PATH="$HOME/.local/bin:$PATH"`) {
		t.Fatalf("rc not updated: %q", rc)
	}

	// A second install is idempotent and does not append the PATH line again.
	st, err = Install(e)
	if err != nil || st.ShellUpdated {
		t.Fatalf("reinstall = %+v %v", st, err)
	}
	rc2, _ := os.ReadFile(filepath.Join(e.Home, ".zshenv"))
	if string(rc2) != string(rc) {
		t.Fatal("rc file changed on reinstall")
	}

	st, err = Uninstall(e)
	if err != nil || st.Installed {
		t.Fatalf("uninstall = %+v %v", st, err)
	}
}

func TestUninstallKeepsForeignCLI(t *testing.T) {
	e := testEnv(t, "/bin/bash")
	bin := filepath.Join(e.Home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "kaji"), []byte("other"), 0o755); err != nil {
		t.Fatal(err)
	}
	st := GetStatus(e)
	if !st.Installed || st.Owned {
		t.Fatalf("foreign kaji status %+v", st)
	}
	if _, err := Uninstall(e); err == nil {
		t.Fatal("uninstall must refuse a kaji this app did not install")
	}
	if _, err := os.Stat(filepath.Join(bin, "kaji")); err != nil {
		t.Fatal("foreign kaji was removed")
	}
}

func TestInstallSkipsRCWhenPathHasLocalBin(t *testing.T) {
	e := testEnv(t, "/bin/zsh")
	e.PathEnv = filepath.Join(e.Home, ".local", "bin") + ":/usr/bin"
	st, err := Install(e)
	if err != nil || st.ShellUpdated {
		t.Fatalf("install = %+v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(e.Home, ".zshenv")); !os.IsNotExist(err) {
		t.Fatal("rc file should not be created when PATH already has ~/.local/bin")
	}
}

func TestInstallUnavailableWithoutBundledCLI(t *testing.T) {
	e := testEnv(t, "/bin/zsh")
	e.Source = ""
	if _, err := Install(e); err == nil {
		t.Fatal("expected an error without a bundled CLI")
	}
}
