//go:build !js

package hosts

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// sshBootstrapFakeSSH stands in for the system ssh client: it runs the remote command locally with sh, as sshd would through the login shell, answers `-W` like a daemon's /health, prints the test config's resolution for `-G` (the real client would read the account's own ~/.ssh/config, not the test HOME), fails authentication for locked-box and cannot verify the key of far-box.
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
  printf 'HTTP/1.0 200 OK\r\n\r\n'
  exit 0
fi
exec /bin/sh -c "$*"
`

// SSHHostBootstrapVisualAcceptance adds an SSH host from ~/.ssh/config, installs kaji on it with a live log, leaves a newer kaji on it alone, and shows a typed failure (Cindy installer.ts, Orca ssh-host-server-setup-failure.ts).
func SSHHostBootstrapVisualAcceptance(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	version := server.Version
	server.Version = "0.1.0.4"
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
  ForwardSession yes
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

	app.Press("id:ssh-setup-install")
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
  "version --json") echo '{"version":"0.1.0.5"}' ;;
  "daemon status") echo '{"process":{"running":true,"healthy":true},"rpc":{"version":"0.1.0.5"}}' ;;
esac
`)
	app.Press("id:ssh-setup-install")
	app.WaitFor("id:ssh-setup-error", 30*time.Second)
	if got, want := app.Find("id:ssh-setup-error-summary").Text, "The host has a newer Kaji. Update Kaji on this computer first"; got != want {
		t.Fatalf("setup error = %q, want %q", got, want)
	}
	app.WaitFor("text:0.1.0.5 > 0.1.0.4", 3*time.Second)
	if info, err := os.Lstat(link); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("the newer kaji was replaced: %v, %v", info, err)
	}
	app.Screenshot("ssh-host-bootstrap/setup-newer")

	app.Press("id:add-host-ssh-alias")
	app.WaitFor("id:add-host-ssh-alias-locked-box", 3*time.Second)
	app.Press("id:add-host-ssh-alias-locked-box")
	app.Press("id:ssh-setup-install")
	app.WaitFor("id:ssh-setup-error", 30*time.Second)
	if got, want := app.Find("id:ssh-setup-error-summary").Text, "SSH authentication failed: add your key to ssh-agent or the SSH config"; got != want {
		t.Fatalf("setup error = %q, want %q", got, want)
	}
	app.Screenshot("ssh-host-bootstrap/setup-auth-failed")

	// Behind a jump host whose key is not recorded yet, ssh says no more than that it could not verify a key; no key has changed.
	app.Press("id:add-host-ssh-alias")
	app.WaitFor("id:add-host-ssh-alias-far-box", 3*time.Second)
	app.Press("id:add-host-ssh-alias-far-box")
	app.Press("id:ssh-setup-install")
	const unverified = "SSH could not verify the host's key: connect once with ssh in a terminal to see why"
	app.WaitUntil(30*time.Second, func() bool {
		return app.Exists("id:ssh-setup-error-summary") && app.Find("id:ssh-setup-error-summary").Text == unverified
	})
	app.Screenshot("ssh-host-bootstrap/setup-key-unverified")
	app.Key("escape")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)

	// The user service toggle sits with the other local daemon controls in Settings → Daemon.
	fixture.OpenSettingsSection(app, "daemon")
	app.ScrollIntoView("id:settings-daemon-service")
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
