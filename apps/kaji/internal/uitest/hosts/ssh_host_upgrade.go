//go:build !js && !ios && !android

package hosts

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// upgradeFakeKaji is the kaji of a version on the fake host. The daemon's version is kept in $HOME/running, and starting it waits for $HOME/go, so the test can look at an update under way.
const upgradeFakeKaji = `#!/bin/sh
version=%s
case "$*" in
  "version --json") echo "{\"version\":\"$version\"}" ;;
  "daemon status --json") echo "{\"process\":{\"running\":true,\"healthy\":true},\"rpc\":{\"version\":\"$(cat "$HOME/running")\",\"runningSessions\":1}}" ;;
  "daemon busy --json") echo '{"busy":false,"detachedTurns":1}' ;;
  "daemon start"*)
    while [ ! -f "$HOME/go" ]; do sleep 0.1; done
    echo "$version" > "$HOME/running" ;;
esac
`

// SSHHostUpgradeVisualAcceptance connects to an SSH host that runs an older daemon with a turn in a worker process, and checks that the app updates it without being asked.
func SSHHostUpgradeVisualAcceptance(t *testing.T) {
	for _, tool := range []string{"bash", "nc"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	const from, to = "0.1.0.4", "0.1.0.5"
	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)
	t.Setenv("KAJI_CLI_PATH", "")
	bin := t.TempDir()
	// Here the tunnel leads to a real daemon, the one the app connects to.
	writeTestFile(t, filepath.Join(bin, "ssh"), strings.NewReplacer("-W) w=1;", `-W) w=${2##*:};`, `printf 'HTTP/1.0 200 OK\r\n\r\n'`, `nc 127.0.0.1 "$w"`).Replace(sshBootstrapFakeSSH))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeTestFile(t, filepath.Join(hostHome, "running"), from)
	installed := filepath.Join(hostHome, ".kaji", "server", from, "kaji")
	writeTestFile(t, installed, fmt.Sprintf(upgradeFakeKaji, from))
	link := filepath.Join(hostHome, ".kaji", "bin", "kaji")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(installed, link); err != nil {
		t.Fatal(err)
	}

	// This machine runs the newer version.
	localHome := t.TempDir()
	cli := filepath.Join(t.TempDir(), "kaji-cli")
	writeTestFile(t, cli, fmt.Sprintf(upgradeFakeKaji, to))
	sum, err := devrelease.Digest(cli)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := devrelease.SelectDaemon(localHome, devrelease.DaemonTarget{Binary: cli, SHA256: sum, Version: to}); err != nil {
		t.Fatal(err)
	}

	prev := server.Version
	server.Version = from
	t.Cleanup(func() { server.Version = prev })
	remote, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { remote.Close() })
	_, port, err := net.SplitHostPort(strings.TrimSuffix(strings.TrimPrefix(remote.WSURL(), "ws://"), "/ws"))
	if err != nil {
		t.Fatal(err)
	}
	local, err := server.Start(server.Options{HomeDir: localHome, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { local.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), LocalHomeDir: localHome, SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Post(func() {
		if err := st.AddSSHHost("build-box", "ssh://build-box?daemonPort="+port, 0, 0, ""); err != nil {
			t.Error(err)
		}
	})
	app.WaitFor("text:Updating Kaji on build-box to "+to, 30*time.Second)
	app.Advance(time.Second) // the notice slides in
	app.Settle()
	app.Screenshot("ssh-host-upgrade/updating")
	writeTestFile(t, filepath.Join(hostHome, "go"), "")
	app.WaitFor("text:Kaji on build-box is now "+to, 30*time.Second)
	app.Advance(time.Second) // the notice slides in
	app.Settle()
	app.Screenshot("ssh-host-upgrade/updated")
	if got, _ := os.ReadFile(filepath.Join(hostHome, "running")); strings.TrimSpace(string(got)) != to {
		t.Fatalf("the host runs %q", got)
	}
}
