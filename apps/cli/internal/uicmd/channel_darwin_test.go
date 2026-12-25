//go:build darwin && !ios

package uicmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

func TestBundleBuild(t *testing.T) {
	for output, want := range map[string]string{
		`echo '{"version":"1","channel":"release"}'`: "release",
		`echo '{"version":"1","channel":"dev"}'`:     "dev",
		// A build that predates the channel falls back to its signature, and this bundle has none.
		`echo '{"version":"0.1.0"}'`: "dev",
		`exit 1`:                     "dev",
	} {
		bundle := filepath.Join(t.TempDir(), "Kaji.app")
		dir := filepath.Join(bundle, "Contents", "MacOS")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "kaji-cli"), []byte("#!/bin/sh\n"+output+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := bundleBuild(bundle).Channel; got != want {
			t.Errorf("%s: channel %q, want %q", output, got, want)
		}
	}
}

func TestSignatureChannel(t *testing.T) {
	for details, want := range map[string]string{
		"Signature size=9000\nAuthority=Developer ID Application: Example (ABCDE12345)\nAuthority=Apple Root CA\n": "release",
		"Authority=Apple Development: Example (ABCDE12345)\n":                                                      "dev",
		"Signature=adhoc\nTeamIdentifier=not set\n":                                                                "dev",
		"": "dev",
	} {
		if got := signatureChannel(details); got != want {
			t.Errorf("signatureChannel(%q) = %q, want %q", details, got, want)
		}
	}
}

func TestWithBuild(t *testing.T) {
	wins := []window{{PID: 1, Window: 11}, {PID: 2, Window: 21}, {PID: 2, Window: 22}}
	reads := 0
	read := func(w window) daemoncmd.Build {
		reads++
		return map[int]daemoncmd.Build{1: {Version: "0.1.0.4", Channel: "release"}, 2: {Channel: "dev"}}[w.PID]
	}
	if got := withBuild(wins, "", read); len(got) != 3 || got[0].Channel != "release" || got[0].Build.Version != "0.1.0.4" || got[2].Channel != "dev" || reads != 2 {
		t.Fatalf("all windows = %+v after %d reads", got, reads)
	}
	if got := withBuild(wins, "dev", read); len(got) != 2 || got[0].Window != 21 || got[1].Window != 22 {
		t.Fatalf("dev windows = %+v", got)
	}
}

func TestWithDaemon(t *testing.T) {
	app := daemoncmd.Build{Version: "0.1.0.4", Channel: "release"}
	wins := []window{{PID: 1, Build: app}, {PID: 1, Build: app}, {PID: 2, Build: app}, {PID: 3, Build: app}}
	daemons := map[int]*daemoncmd.Build{1: {Version: "0.1.0"}, 2: &app}
	reads := 0
	withDaemon(wins, func(w window) *daemoncmd.Build {
		reads++
		return daemons[w.PID]
	})
	if reads != 3 {
		t.Errorf("asked %d daemons, want one for each app", reads)
	}
	for i, want := range []struct {
		mismatch bool
		line     string
	}{
		{true, "daemon 0.1.0 (unknown build) differs from app 0.1.0.4 (release)"},
		{true, "daemon 0.1.0 (unknown build) differs from app 0.1.0.4 (release)"},
		{false, "daemon 0.1.0.4 (release)"},
		{false, "daemon not reachable"},
	} {
		if got := wins[i].String(); wins[i].DaemonMismatch != want.mismatch || !strings.HasSuffix(got, " "+want.line) {
			t.Errorf("window %d: mismatch %v, %q; want %v, %q", i, wins[i].DaemonMismatch, got, want.mismatch, want.line)
		}
	}
}

func TestEnvDaemon(t *testing.T) {
	for _, tc := range []struct {
		env       []string
		home, url string
	}{
		{env: []string{"HOME=/Users/ann", "PATH=/bin"}},
		{env: []string{"HOME=/Users/ann", "KAJI_HOME=/studio"}, home: "/studio"},
		{env: []string{"HOME=/lab"}, home: "/lab/.kaji"},
		{env: []string{"HOME=/lab", "KAJI_HOME=/lab", "KAJI_DAEMON_URL=ws://127.0.0.1:18946/ws"}, home: "/lab", url: "ws://127.0.0.1:18946/ws"},
	} {
		if home, url := envDaemon(tc.env, "/Users/ann"); home != tc.home || url != tc.url {
			t.Errorf("%v: home %q, daemon %q", tc.env, home, url)
		}
	}
}

func TestAppStartedWithItsOwnDaemon(t *testing.T) {
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	idle := t.TempDir()
	if b := (App{Home: idle}).daemonBuild(); b != nil {
		t.Fatalf("an idle home has the daemon %v", b)
	}
	app := App{Home: idle, Daemon: d.WSURL()}
	if b := app.daemonBuild(); b == nil || b.Version != server.Version {
		t.Fatalf("daemon = %v, want %s", b, server.Version)
	}
	for _, a := range []App{app, {Home: home}} {
		if got := a.serverID(t.Context()); got != d.ServerID() {
			t.Errorf("server ID of %+v = %q, want %q", a, got, d.ServerID())
		}
	}
}
