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
	t.Setenv("KAJI_HOME", "")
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

// versionedKaji is a kaji of version whose daemon commands keep the running version in $HOME/running. A daemon with $HOME/busy does not stop when idle is asked for, and version 0.9.1 does not start. Unless told not to, it forwards as if the daemon had updated itself to 9.9.9.
func versionedKaji(version string) string {
	return `#!/bin/sh
version=` + version + `
case "$*" in "version --json" | "daemon start"*) [ "${KAJI_NO_FORWARD:-}" = 1 ] || version=9.9.9 ;; esac
case "$*" in
  "version --json") echo "{\"version\":\"$version\"}" ;;
  "daemon status --json")
    [ -f "$HOME/running" ] || exit 1
    echo "{\"process\":{\"running\":true,\"healthy\":true},\"rpc\":{\"version\":\"$(cat "$HOME/running")\",\"runningSessions\":1}}" ;;
  "daemon busy --json") echo '{"busy":false,"detachedTurns":1}' ;;
  "daemon stop"*)
    case "$*" in *--when-idle*) [ ! -f "$HOME/busy" ] || { echo "Error: the daemon is busy: script dev" >&2; exit 1; } ;; esac
    rm -f "$HOME/running" ;;
  "daemon start"*)
    [ "$version" != 0.9.1 ] || { echo "Error: no start" >&2; exit 1; }
    echo "$version" > "$HOME/running" ;;
esac
`
}

func TestBootstrapUpdatesADaemonWithDetachedTurns(t *testing.T) {
	home, _ := setupFakeSSH(t)
	update := func(version, from string) error {
		t.Helper()
		path := filepath.Join(t.TempDir(), "kaji")
		if err := os.WriteFile(path, []byte(versionedKaji(version)), 0o755); err != nil {
			t.Fatal(err)
		}
		local, err := LocalCLI(path, version)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, err = Bootstrap(ctx, BootstrapOptions{Target: Target{Host: "build-box"}, Version: version, UpdateFrom: from, Local: local}, func(BootstrapEvent) {})
		return err
	}
	check := func(what string, err error, code BootstrapErrorCode, running, linked string) {
		t.Helper()
		var be *BootstrapError
		if (code == "") != (err == nil) || (code != "" && (!errors.As(err, &be) || be.Code != code)) {
			t.Fatalf("%s: %v, want %q", what, err, code)
		}
		got, _ := os.ReadFile(filepath.Join(home, "running"))
		link, _ := os.Readlink(filepath.Join(home, ".kaji", "bin", "kaji"))
		if strings.TrimSpace(string(got)) != running || filepath.Base(filepath.Dir(link)) != linked {
			t.Fatalf("%s: running %q, linked %q", what, got, link)
		}
	}
	check("install", update("0.9.0", ""), "", "0.9.0", "0.9.0")
	check("a daemon that does not start is rolled back", update("0.9.1", "0.9.0"), ErrStartFailed, "0.9.0", "0.9.0")

	busy := filepath.Join(home, "busy")
	if err := os.WriteFile(busy, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	check("work found at the last moment", update("0.9.2", "0.9.0"), ErrSessionsBlockUpdate, "0.9.0", "0.9.2")
	if err := os.Remove(busy); err != nil {
		t.Fatal(err)
	}
	check("update once it ended", update("0.9.2", "0.9.0"), "", "0.9.2", "0.9.2")
	check("another version meanwhile", update("0.9.3", "0.9.0"), ErrNotManaged, "0.9.2", "0.9.2")
}

// TestCheckTunnelReadsWhatAnExitedSSHLeft dials an ssh client that answered and exited before the request was written.
func TestCheckTunnelReadsWhatAnExitedSSHLeft(t *testing.T) {
	for _, c := range []struct {
		name, script string
		want         BootstrapErrorCode
	}{
		{"answered", `printf 'HTTP/1.0 200 OK\r\n\r\n'`, ""},
		{"refused", `echo 'dev@box: Permission denied (publickey).' >&2; exit 255`, ErrAuthFailed},
		{"silent", `exit 1`, ErrSSHFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\n"+c.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			conn, err := DialContext(context.Background(), Target{Host: "box", DaemonPort: 17686})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			<-conn.(*stdioConn).done
			err = checkHealth(conn)
			if c.want == "" {
				if err != nil {
					t.Fatalf("the answer is lost: %v", err)
				}
				return
			}
			var be *BootstrapError
			if !errors.As(err, &be) || be.Code != c.want {
				t.Fatalf("got %v, want %s", err, c.want)
			}
		})
	}
}

func TestRunSeparatesAFailedScriptFromAnUnreachableHost(t *testing.T) {
	setupFakeSSH(t)
	out, err := Run(t.Context(), Target{Host: "box"}, "echo hello\necho oops >&2\n")
	if err != nil || !strings.Contains(out, "hello") || !strings.Contains(out, "oops") {
		t.Fatalf("Run = %q, %v", out, err)
	}
	_, err = Run(t.Context(), Target{Host: "box"}, "echo broken\nexit 3\n")
	var failed *ScriptError
	if !errors.As(err, &failed) || failed.ExitCode != 3 || !strings.Contains(failed.Output, "broken") {
		t.Fatalf("failed script: %v", err)
	}
	_, err = Run(t.Context(), Target{Host: "locked-box"}, "true")
	var ssh *BootstrapError
	if !errors.As(err, &ssh) || ssh.Code != ErrAuthFailed {
		t.Fatalf("locked host: %v", err)
	}
}
