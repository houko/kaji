//go:build !js && !ios && !android

package sshtunnel

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeSSH runs the remote command locally with sh, as sshd would run it through the login shell; `-W` answers like a daemon's /health. A host named locked-box fails authentication.
const fakeSSH = `#!/bin/sh
w=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o|-p) shift 2 ;;
    -W) w=1; shift 2 ;;
    -*) shift ;;
    *) break ;;
  esac
done
host=$1; shift
if [ "$host" = "locked-box" ]; then
  echo "$host: Permission denied (publickey)." >&2
  exit 255
fi
if [ -n "$w" ]; then
  IFS= read -r request || exit 1
  case "$request" in
    'GET /health HTTP/'*) ;;
    *) exit 1 ;;
  esac
  printf 'HTTP/1.0 200 OK\r\n\r\n'
  exit 0
fi
exec /bin/sh -c "$*"
`

// fakeKaji answers the commands the bootstrap script runs and logs its daemon commands.
const fakeKaji = `#!/bin/sh
case "$1" in
  version) echo '{"version":"0.9.0","os":"x","arch":"y"}' ;;
  daemon) echo "$*" >> "$HOME/kaji-daemon.log" ;;
esac
`

func setupFakeSSH(t *testing.T) (home, kaji string) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(fakeSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	home = t.TempDir()
	t.Setenv("HOME", home)
	kaji = filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(kaji, []byte(fakeKaji), 0o755); err != nil {
		t.Fatal(err)
	}
	return home, kaji
}

func TestBootstrapStreamsLocalBinaryAndStartsDaemon(t *testing.T) {
	home, kaji := setupFakeSSH(t)
	local, err := LocalCLI(kaji, "0.9.0")
	if err != nil {
		t.Fatal(err)
	}
	if local.Platform != (Platform{runtime.GOOS, runtime.GOARCH}) {
		t.Fatalf("local platform %+v", local.Platform)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var events []BootstrapEvent
	probe, err := Bootstrap(ctx, BootstrapOptions{Target: Target{Host: "build-box", DaemonPort: 7000}, Version: "0.9.0", Local: local}, func(ev BootstrapEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("bootstrap: %v (events %+v)", err, events)
	}
	if probe.Installed {
		t.Fatalf("fresh host probed as installed: %+v", probe)
	}
	if last := events[len(events)-1]; last.Kind != "ready" || last.Message != "0.9.0" {
		t.Fatalf("last event %+v", last)
	}
	installed := filepath.Join(home, ".kaji", "server", "0.9.0", "kaji")
	want, _ := os.ReadFile(kaji)
	if got, err := os.ReadFile(installed); err != nil || string(got) != string(want) {
		t.Fatalf("streamed binary differs: %v", err)
	}
	if target, err := os.Readlink(filepath.Join(home, ".kaji", "bin", "kaji")); err != nil || target != installed {
		t.Fatalf("link %q, %v", target, err)
	}
	log, _ := os.ReadFile(filepath.Join(home, "kaji-daemon.log"))
	if !strings.Contains(string(log), "daemon start --listen 127.0.0.1:7000") {
		t.Fatalf("daemon commands %q", log)
	}

	// The fake daemon reports no status, so a second run finds the binary in place and only starts the daemon again.
	events = nil
	probe, err = Bootstrap(ctx, BootstrapOptions{Target: Target{Host: "build-box", DaemonPort: 7000}, Version: "0.9.0", Local: local}, func(ev BootstrapEvent) {
		events = append(events, ev)
	})
	if err != nil || !probe.Installed || probe.Version != "0.9.0" || probe.SHA256 != local.SHA256 {
		t.Fatalf("second run: %+v, %v", probe, err)
	}
	for _, ev := range events {
		if strings.HasPrefix(ev.Message, "Receiving") {
			t.Fatalf("an installed binary must not be streamed again: %+v", events)
		}
	}
}

func TestBootstrapStreamsReleaseToAnotherPlatform(t *testing.T) {
	home, kaji := setupFakeSSH(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	opts := BootstrapOptions{Target: Target{Host: "build-box", DaemonPort: 7000}, Version: "0.9.0", Local: &LocalBinary{Path: "/nonexistent", Platform: Platform{"plan9", "386"}}}
	opts.Release = func(context.Context, Platform) (*LocalBinary, error) { return nil, errors.New("offline") }
	_, err := Bootstrap(ctx, opts, func(BootstrapEvent) {})
	var be *BootstrapError
	if !errors.As(err, &be) || be.Code != ErrReleaseUnavailable || be.Detail != "offline" {
		t.Fatalf("release failure: %v", err)
	}
	var asked Platform
	opts.Release = func(_ context.Context, p Platform) (*LocalBinary, error) {
		asked = p
		return LocalCLI(kaji, "0.9.0")
	}
	if _, err := Bootstrap(ctx, opts, func(BootstrapEvent) {}); err != nil {
		t.Fatal(err)
	}
	if asked != (Platform{runtime.GOOS, runtime.GOARCH}) {
		t.Fatalf("asked for %+v", asked)
	}
	want, _ := os.ReadFile(kaji)
	if got, err := os.ReadFile(filepath.Join(home, ".kaji", "server", "0.9.0", "kaji")); err != nil || string(got) != string(want) {
		t.Fatalf("streamed release differs: %v", err)
	}
}

func TestBootstrapScriptRejectsBadChecksum(t *testing.T) {
	_, kaji := setupFakeSSH(t)
	local, err := LocalCLI(kaji, "0.9.0")
	if err != nil {
		t.Fatal(err)
	}
	local.SHA256 = strings.Repeat("0", 64)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, err = Bootstrap(ctx, BootstrapOptions{Target: Target{Host: "build-box"}, Version: "0.9.0", Local: local}, func(BootstrapEvent) {})
	var be *BootstrapError
	if !errors.As(err, &be) || be.Code != ErrChecksumMismatch {
		t.Fatalf("want checksum_mismatch, got %v", err)
	}
}

func TestBootstrapReportsAuthFailure(t *testing.T) {
	setupFakeSSH(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, err := Bootstrap(ctx, BootstrapOptions{Target: Target{Host: "locked-box"}, Version: "0.9.0"}, func(BootstrapEvent) {})
	var be *BootstrapError
	if !errors.As(err, &be) || be.Code != ErrAuthFailed {
		t.Fatalf("want auth_failed, got %v", err)
	}
}
