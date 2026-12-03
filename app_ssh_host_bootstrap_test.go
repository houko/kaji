//go:build !js

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm/kaji/pkg/daemon/server"
)

// sshBootstrapFakeSSH stands in for the system ssh client: it runs the remote command locally with sh, as sshd would through the login shell, answers `-W` like a daemon's /health, prints the test config's resolution for `-G` (the real client would read the account's own ~/.ssh/config, not the test HOME), and fails authentication for locked-box.
const sshBootstrapFakeSSH = `#!/bin/sh
w=""
g=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o|-p) shift 2 ;;
    -W) w=1; shift 2 ;;
    -G) g=1; shift ;;
    -*) shift ;;
    *) break ;;
  esac
done
host=$1; shift
if [ -n "$g" ]; then
  case "$host" in
    build-box) printf 'host build-box\nhostname 10.0.0.5\nuser dev\nport 22\n' ;;
    gpu-box) printf 'host gpu-box\nhostname gpu.example.com\nuser admin\nport 2200\n' ;;
    *) printf 'host %s\nhostname 10.0.0.9\nuser admin\nport 22\n' "$host" ;;
  esac
  exit 0
fi
if [ "$host" = "locked-box" ]; then
  echo "$host: Permission denied (publickey)." >&2
  exit 255
fi
if [ -n "$w" ]; then
  printf 'HTTP/1.0 200 OK\r\n\r\n'
  exit 0
fi
exec /bin/sh -c "$*"
`

// TestSSHHostBootstrapVisualAcceptance adds an SSH host from ~/.ssh/config, installs kaji on it with a live log, and shows a typed failure (Cindy installer.ts, Orca ssh-host-server-setup-failure.ts).
func TestSSHHostBootstrapVisualAcceptance(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeTestFile(t, filepath.Join(home, ".ssh", "config"), `Host build-box
  HostName 10.0.0.5
  User dev
Host gpu-box
  HostName gpu.example.com
  Port 2200
Host locked-box
  HostName 10.0.0.9
Host *.corp
  User ops
Match host *.corp
  ForwardAgent yes
Host *
  User admin
`)
	bin := t.TempDir()
	writeTestFile(t, filepath.Join(bin, "ssh"), sshBootstrapFakeSSH)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The bundled CLI streamed to hosts of this platform: it answers the version check and accepts `daemon start`.
	cli := filepath.Join(t.TempDir(), "kaji-cli")
	writeTestFile(t, cli, fmt.Sprintf("#!/bin/sh\ncase \"$1\" in version) echo '{\"version\":%q}' ;; esac\n", server.Version))
	t.Setenv("KAJI_CLI_PATH", cli)

	app, _ := startTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-screen", 3*time.Second)
	app.Press("id:nav-projects")
	app.Settle()

	app.Press("id:btn-add-host")
	app.WaitFor("id:add-host-dialog", 3*time.Second)
	app.Press("id:add-host-method-ssh")
	app.WaitFor("id:add-host-ssh-alias", 5*time.Second)
	app.Press("id:add-host-ssh-alias")
	// The first alias row: ui.Select names its options by index and ignores Option.TestID (https://github.com/nsgo-dev/nsgo/issues/3020).
	app.WaitFor("id:add-host-ssh-alias-0", 3*time.Second)
	app.WaitFor("text:dev@10.0.0.5", 3*time.Second)
	// gpu-box's user comes from the wildcard Host block, which only ssh -G resolves.
	app.WaitFor("text:admin@gpu.example.com:2200", 3*time.Second)
	app.Screenshot("ssh-host-bootstrap/alias-picker")
	app.Press("id:add-host-ssh-alias-0")
	app.Settle()
	if got := app.Find("id:add-host-ssh-target").Text; got != "build-box" {
		t.Fatalf("SSH target = %q, want the picked alias", got)
	}

	app.Press("id:ssh-setup-install")
	app.WaitFor("id:ssh-setup-ready", 60*time.Second)
	app.WaitFor("text:Receiving kaji", 3*time.Second)
	installed := filepath.Join(home, ".kaji", "server", server.Version, "kaji")
	if _, err := os.Stat(installed); err != nil {
		t.Fatalf("kaji was not installed on the host: %v", err)
	}
	app.Screenshot("ssh-host-bootstrap/setup-ready")

	app.Press("id:add-host-ssh-alias")
	app.WaitFor("id:add-host-ssh-alias-2", 3*time.Second)
	app.Press("id:add-host-ssh-alias-2")
	app.Press("id:ssh-setup-install")
	app.WaitFor("id:ssh-setup-error", 30*time.Second)
	if got, want := app.Find("id:ssh-setup-error-summary").Text, "SSH authentication failed: add your key to ssh-agent or the SSH config"; got != want {
		t.Fatalf("setup error = %q, want %q", got, want)
	}
	app.Screenshot("ssh-host-bootstrap/setup-auth-failed")
	app.Key("escape")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)

	// The user service toggle sits with the other local daemon controls, scrolled so the host machine row above it stays out of view.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.ScrollIntoView("id:settings-daemon-service")
	app.Scroll("id:settings-daemon-service", 600)
	app.WaitFor("text:Run as a login service", 3*time.Second)
	app.Screenshot("ssh-host-bootstrap/settings-daemon-service")
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}
