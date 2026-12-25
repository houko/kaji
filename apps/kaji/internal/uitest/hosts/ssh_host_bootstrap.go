//go:build !js

package hosts

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// sshBootstrapFakeSSH stands in for the system ssh client: it runs the remote command locally with sh, as sshd would through the login shell, answers `-W` like a daemon's /health once $HOME/running is there and as sshd does for a port nothing listens on until then, prints the test config's resolution for `-G` (the real client would read the account's own ~/.ssh/config, not the test HOME), fails authentication for locked-box and cannot verify the key of far-box.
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
if [ "$host" = "far-box" ]; then
  echo "Host key verification failed." >&2
  exit 255
fi
if [ -n "$w" ]; then
  if [ ! -f "$HOME/running" ]; then
    echo "channel 0: open failed: connect failed: Connection refused" >&2
    exit 255
  fi
  printf 'HTTP/1.0 200 OK\r\n\r\n'
  exit 0
fi
exec /bin/sh -c "$*"
`

// SSHHostBootstrapVisualAcceptance adds an SSH host from ~/.ssh/config, installs kaji on it with a live log, leaves a newer kaji on it alone, and shows why other hosts cannot be reached in the dialog that adds them (Cindy installer.ts, Orca ssh-host-server-setup-failure.ts).
func SSHHostBootstrapVisualAcceptance(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	version := server.Version
	// A window has the app's own version, and an older CLI would give way to the one in its bundle.
	server.Version = cmp.Or(core.App().Version, "0.1.0.4")
	t.Cleanup(func() { server.Version = version })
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
Host far-box
  HostName 10.0.0.12
  ProxyJump gateway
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
	// The bundled CLI streamed to hosts of this platform: it answers the version check, and `daemon start` opens the tunnel.
	cli := filepath.Join(t.TempDir(), "kaji-cli")
	writeTestFile(t, cli, fmt.Sprintf("#!/bin/sh\ncase \"$1\" in version) echo '{\"version\":%q}' ;; daemon) [ \"$2\" = start ] && touch \"$HOME/running\" ;; esac\n", server.Version))
	selectTestCLI(t, "", cli, server.Version)

	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 3*time.Second)
	fixture.OpenFromMore(app, "nav-projects")
	app.Settle()

	fixture.OpenFromMore(app, "nav-more-add-host")
	app.WaitFor("id:add-host-dialog", 3*time.Second)
	app.Press("id:add-host-method-ssh")
	app.WaitFor("id:add-host-ssh-alias", 5*time.Second)
	app.Press("id:add-host-ssh-alias")
	app.WaitFor("id:add-host-ssh-alias-build-box", 3*time.Second)
	app.WaitFor("text:dev@10.0.0.5", 3*time.Second)
	// gpu-box's user comes from the wildcard Host block, which only ssh -G resolves.
	app.WaitFor("text:admin@gpu.example.com:2200", 3*time.Second)
	app.Screenshot("ssh-host-bootstrap/alias-picker")
	app.Press("id:add-host-ssh-alias-build-box")
	app.Settle()
	if got := app.Find("id:add-host-ssh-target").Text; got != "build-box" {
		t.Fatalf("SSH target = %q, want the picked alias", got)
	}

	const install = "text:Install / start Kaji"
	app.Press("id:add-host-submit")
	app.WaitFor(install, 30*time.Second)
	if got, want := app.Find("id:add-host-ssh-reason").Text, "Kaji is not running on build-box"; got != want {
		t.Fatalf("reason = %q, want %q", got, want)
	}
	app.Screenshot("ssh-host-bootstrap/not-running")
	app.Press("id:add-host-submit")
	app.WaitFor("id:ssh-setup-ready", 60*time.Second)
	app.WaitFor("text:Receiving kaji", 3*time.Second)
	installed := filepath.Join(home, ".kaji", "server", server.Version, "kaji")
	if _, err := os.Stat(installed); err != nil {
		t.Fatalf("kaji was not installed on the host: %v", err)
	}
	app.Screenshot("ssh-host-bootstrap/setup-ready")

	// Someone with a newer Kaji has updated the host since.
	link := filepath.Join(home, ".kaji", "bin", "kaji")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, link, `#!/bin/sh
case "$1 $2" in
  "version --json") echo '{"version":"99.0.0.0"}' ;;
  "daemon status") echo '{"process":{"running":true,"healthy":true},"rpc":{"version":"99.0.0.0"}}' ;;
esac
`)
	// Its daemon is gone too, which the next try in the background finds out.
	if err := os.Remove(filepath.Join(home, "running")); err != nil {
		t.Fatal(err)
	}
	app.WaitFor(install, 60*time.Second)
	app.Press("id:add-host-submit")
	app.WaitFor("id:ssh-setup-error", 30*time.Second)
	if got, want := app.Find("id:ssh-setup-error-summary").Text, "The host has a newer Kaji. Update Kaji on this computer first"; got != want {
		t.Fatalf("setup error = %q, want %q", got, want)
	}
	app.WaitFor("text:99.0.0.0 > "+server.Version, 3*time.Second)
	if info, err := os.Lstat(link); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("the newer kaji was replaced: %v, %v", info, err)
	}
	app.Screenshot("ssh-host-bootstrap/setup-newer")

	app.Press("id:add-host-ssh-alias")
	app.WaitFor("id:add-host-ssh-alias-locked-box", 3*time.Second)
	app.Press("id:add-host-ssh-alias-locked-box")
	// The result of the last address does not stay for this one.
	app.WaitForGone("id:ssh-setup-error", 3*time.Second)
	app.Press("id:add-host-submit")
	app.WaitFor("id:add-host-ssh-command", 30*time.Second)
	if got, want := app.Find("id:add-host-ssh-reason").Text, "SSH authentication failed: add your key to ssh-agent or the SSH config"; got != want {
		t.Fatalf("reason = %q, want %q", got, want)
	}
	if got, want := app.Find("id:add-host-ssh-command").Text, "ssh-keygen -t ed25519"; got != want {
		t.Fatalf("command without a key = %q, want %q", got, want)
	}
	app.Screenshot("ssh-host-bootstrap/auth-failed-no-key")
	writeTestFile(t, filepath.Join(home, ".ssh", "id_ed25519.pub"), "")
	app.Press("id:add-host-submit")
	app.WaitFor("text:ssh-copy-id -i ~/.ssh/id_ed25519.pub locked-box", 30*time.Second)
	app.Screenshot("ssh-host-bootstrap/auth-failed")

	// Behind a jump host whose key is not recorded yet, ssh says no more than that it could not verify a key; no key has changed.
	app.Press("id:add-host-ssh-alias")
	app.WaitFor("id:add-host-ssh-alias-far-box", 3*time.Second)
	app.Press("id:add-host-ssh-alias-far-box")
	app.WaitForGone("id:add-host-ssh-reason", 3*time.Second)
	app.Press("id:add-host-submit")
	const unverified = "SSH could not verify the host's key: connect once with ssh in a terminal to see why"
	app.WaitUntil(30*time.Second, func() bool {
		return app.Exists("id:add-host-ssh-reason") && app.Find("id:add-host-ssh-reason").Text == unverified
	})
	app.Screenshot("ssh-host-bootstrap/key-unverified")
	app.Key("escape")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)

	// The user service toggle sits with the other local daemon controls in Settings → Daemon.
	fixture.OpenSettingsSection(app, "daemon")
	app.ScrollIntoView("id:settings-daemon-service")
	app.WaitFor("text:Run as a login service", 3*time.Second)
	app.Screenshot("ssh-host-bootstrap/settings-daemon-service")
}

// selectTestCLI makes cli the kaji of the computer whose Kaji home is home, "" for the default one. $KAJI_CLI_PATH would name it without its version, which the setup of a host needs once the app is on that host.
func selectTestCLI(t *testing.T, home, cli, version string) {
	t.Helper()
	t.Setenv("KAJI_CLI_PATH", "")
	sum, err := devrelease.Digest(cli)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := devrelease.SelectDaemon(home, devrelease.DaemonTarget{Binary: cli, SHA256: sum, Version: version}); err != nil {
		t.Fatal(err)
	}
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
