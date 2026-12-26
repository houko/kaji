//go:build !js && !ios && !android

package hosts

import (
	"cmp"
	"fmt"
	"net/url"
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
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// AddSSHHostInPlace adds a host that does not run Kaji without leaving the dialog: it says so, offers the setup in place of adding, and closes once the host is connected. Adding the same host again keeps one entry.
func AddSSHHostInPlace(t *testing.T) {
	for _, tool := range []string{"bash", "nc"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	version := server.Version
	// A window has the app's own version, and an older CLI would give way to the one in its bundle.
	server.Version = cmp.Or(core.App().Version, "0.1.0.4")
	t.Cleanup(func() { server.Version = version })
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := t.TempDir()
	// Here the tunnel leads to a real daemon, the one the app connects to.
	writeTestFile(t, filepath.Join(bin, "ssh"), strings.NewReplacer("-W) w=1;", `-W) w=${2##*:};`, `printf 'HTTP/1.0 200 OK\r\n\r\n'`, `nc 127.0.0.1 "$w"`).Replace(sshBootstrapFakeSSH))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cli := filepath.Join(t.TempDir(), "kaji-cli")
	writeTestFile(t, cli, fmt.Sprintf(`#!/bin/sh
case "$1 $2" in
  "version "*) echo '{"version":%q}' ;;
  "daemon start") touch "$HOME/running" ;;
esac
`, server.Version))
	selectTestCLI(t, "", cli, server.Version)
	remote, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { remote.Close() })
	addr, err := url.Parse(remote.WSURL())
	if err != nil {
		t.Fatal(err)
	}

	local := fixture.StartTestDaemon(t)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	// connected waits until the dialog is gone, and returns the one SSH host, which the app is on.
	connected := func() state.HostEntry {
		t.Helper()
		app.WaitForGone("id:add-host-dialog", 60*time.Second)
		var saved []state.HostEntry
		for _, h := range fixture.ReadState(app, st.Hosts.Get) {
			if h.Transport == state.HostTransportSSH {
				saved = append(saved, h)
			}
		}
		active, status := fixture.ReadState(app, st.ActiveHostID.Get), fixture.ReadState(app, st.ConnStatus.Get)
		if len(saved) != 1 || saved[0].ID != active || status != "connected" {
			t.Fatalf("%s to %s with the SSH hosts %+v", status, active, saved)
		}
		return saved[0]
	}
	app.WaitFor("id:home-surface", 3*time.Second)
	open := func() {
		t.Helper()
		fixture.OpenFromMore(app, "nav-more-add-host")
		app.WaitFor("id:add-host-dialog", 3*time.Second)
	}
	open()
	app.Press("id:add-host-method-ssh")
	app.WaitFor("id:add-host-ssh-target", 3*time.Second)
	if app.Exists("id:add-host-daemon-port") || app.Exists("id:add-host-ssh-daemon-password") {
		t.Fatal("the daemon's port and password show before anyone asks for them")
	}
	app.Type("id:add-host-name", "Build box")
	app.Type("id:add-host-ssh-target", "build-box")
	app.Press("id:add-host-ssh-advanced")
	app.WaitFor("id:add-host-daemon-port", 3*time.Second)
	app.Type("id:add-host-daemon-port", addr.Port())
	app.Press("id:add-host-submit")
	app.WaitFor("text:Install / start Kaji", 30*time.Second)
	if got, want := app.Find("id:add-host-ssh-reason").Text, "Kaji is not running on Build box"; got != want {
		t.Fatalf("reason = %q, want %q", got, want)
	}
	app.Settle()
	app.Screenshot("ssh-host-add/install")

	app.Press("id:add-host-submit")
	first := connected()
	app.Settle()
	app.Screenshot("ssh-host-add/connected")

	// Nothing of that host is left in the dialog, and adding it once more finds the entry it has.
	open()
	if app.Exists("id:add-host-ssh-reason") || app.Exists("id:ssh-setup-log") {
		t.Fatal("the dialog opens with the result of the last host")
	}
	app.WaitFor("id:add-host-ssh-target", 3*time.Second)
	app.Type("id:add-host-ssh-target", "build-box")
	app.Press("id:add-host-ssh-advanced")
	app.WaitFor("id:add-host-daemon-port", 3*time.Second)
	app.Type("id:add-host-daemon-port", addr.Port())
	app.Press("id:add-host-submit")
	if again := connected(); again.ID != first.ID || again.Name != "Build box" {
		t.Fatalf("added again as %+v, want %+v", again, first)
	}
}
