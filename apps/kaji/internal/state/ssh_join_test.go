//go:build !js && !ios && !android

package state

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// joinFakeSSH stands in for the ssh client: the tunnel leads to a daemon on this machine once $HOME/running is there, a remote command runs here, and a host's name says what is wrong with it. The answer of slow-box waits for $HOME/answer.
const joinFakeSSH = `#!/bin/sh
w=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o|-p) shift 2 ;;
    -W) w=${2##*:}; shift 2 ;;
    -*) shift ;;
    *) break ;;
  esac
done
host=$1; shift
case "$host" in
  dev@locked-box) echo "$host: Permission denied (publickey)." >&2; exit 255 ;;
  gone-box) echo "ssh: connect to host $host port 22: No route to host" >&2; exit 255 ;;
  slow-box)
    while [ -d "$HOME" ] && [ ! -f "$HOME/answer" ]; do sleep 0.05; done
    echo "ssh: Could not resolve hostname $host" >&2; exit 255 ;;
esac
if [ -n "$w" ]; then
  if [ ! -f "$HOME/running" ]; then
    echo "channel 0: open failed: connect failed: Connection refused" >&2
    exit 255
  fi
  exec nc 127.0.0.1 "$w"
fi
exec /bin/sh -c "$*"
`

// joinFakeKaji is the kaji the setup installs; starting its daemon opens the tunnel.
const joinFakeKaji = `#!/bin/sh
case "$*" in
  "version --json") echo '{"version":"0.1.0.4"}' ;;
  "daemon start"*) touch "$HOME/running" ;;
esac
`

type sshJoinTest struct {
	s    *AppState
	app  *nsgotest.App
	home string
	// port is where the daemon of every host that answers listens.
	port int
}

func startSSHJoinTest(t *testing.T) *sshJoinTest {
	t.Helper()
	for _, tool := range []string{"bash", "nc"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	const version = "0.1.0.4"
	prev := server.Version
	server.Version = version
	t.Cleanup(func() { server.Version = prev })
	home, bin, localHome := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KAJI_CLI_PATH", "")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cli := filepath.Join(bin, "kaji-cli")
	for path, content := range map[string]string{filepath.Join(bin, "ssh"): joinFakeSSH, cli: joinFakeKaji} {
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sum, err := devrelease.Digest(cli)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := devrelease.SelectDaemon(localHome, devrelease.DaemonTarget{Binary: cli, SHA256: sum, Version: version}); err != nil {
		t.Fatal(err)
	}
	remote, _ := startPairingDaemon(t)
	local, err := server.Start(server.Options{HomeDir: localHome, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { local.Close() })
	j := &sshJoinTest{home: home, port: daemonPortOf(t, remote)}
	j.app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		j.s = NewAppState(cx, BootOptions{DaemonURL: local.WSURL(), LocalHomeDir: localHome, SkipFirstRun: true})
		return ui.Toasts{Toaster: j.s.Toasts}
	}, nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	j.app.WaitUntil(10*time.Second, func() bool { return j.s.ConnStatus.GetUntracked() == "connected" })
	return j
}

func daemonPortOf(t *testing.T, d *server.Daemon) int {
	t.Helper()
	u, err := url.Parse(d.WSURL())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func (j *sshJoinTest) touch(t *testing.T, name string) {
	t.Helper()
	path := filepath.Join(j.home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// add is the user pressing Add in the open dialog.
func (j *sshJoinTest) add(t *testing.T, name, target string, sshPort int, password string) {
	t.Helper()
	j.app.Post(func() {
		j.s.AddHostOpen.Set(true)
		if err := j.s.JoinSSHHost(name, target, sshPort, j.port, password); err != nil {
			t.Error(err)
		}
	})
	j.app.Settle()
}

// guard puts a daemon that asks for password behind every host that answers.
func (j *sshJoinTest) guard(t *testing.T, password string) {
	t.Helper()
	home := t.TempDir()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetPassword(password); err != nil {
		t.Fatal(err)
	}
	guarded, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { guarded.Close() })
	j.port = daemonPortOf(t, guarded)
}

func (j *sshJoinTest) join() SSHJoin { return j.s.SSHSetup.Join.GetUntracked() }

// failed waits for the reason a connection did not come about.
func (j *sshJoinTest) failed(t *testing.T) SSHJoin {
	t.Helper()
	j.app.WaitUntil(20*time.Second, func() bool { return j.join().Failed() })
	if !j.s.AddHostOpen.GetUntracked() {
		t.Fatal("the dialog closed on a connection that failed")
	}
	return j.join()
}

func (j *sshJoinTest) closed(t *testing.T) {
	t.Helper()
	j.app.WaitUntil(30*time.Second, func() bool { return !j.s.AddHostOpen.GetUntracked() })
	if got := j.s.ConnStatus.GetUntracked(); got != "connected" {
		t.Fatalf("the dialog closed while the connection was %q", got)
	}
	if j.join() != (SSHJoin{}) || j.s.SSHSetup.Run.GetUntracked().Target != "" {
		t.Fatal("the next opening would show the result of this one")
	}
}

func (j *sshJoinTest) sshHosts() []HostEntry {
	var list []HostEntry
	for _, h := range j.s.Hosts.GetUntracked() {
		if h.Transport == HostTransportSSH {
			list = append(list, h)
		}
	}
	return list
}

func TestAddingAnSSHHostWaitsForTheConnection(t *testing.T) {
	j := startSSHJoinTest(t)
	j.touch(t, "running")
	j.add(t, "Build box", "build-box", 0, "")
	j.closed(t)
	if hosts := j.sshHosts(); len(hosts) != 1 || hosts[0].ID != j.s.ActiveHostID.GetUntracked() {
		t.Fatalf("saved hosts = %+v", hosts)
	}

	// The same computer once more is the same entry, under the name it is given now.
	j.app.Settle()
	first := j.sshHosts()[0]
	j.add(t, "", "ssh://build-box", 0, "")
	j.closed(t)
	if hosts := j.sshHosts(); len(hosts) != 1 || hosts[0].ID != first.ID || hosts[0].Name != "Build box" {
		t.Fatalf("saved hosts after adding it again = %+v", hosts)
	}
	j.add(t, "Office", "build-box", 0, "")
	j.closed(t)
	j.app.WaitUntil(5*time.Second, func() bool { h := j.sshHosts(); return len(h) == 1 && h[0].Name == "Office" })
}

func TestAddingAnSSHHostInstallsKajiThere(t *testing.T) {
	j := startSSHJoinTest(t)
	j.add(t, "Build box", "build-box", 0, "")
	if got := j.failed(t); !got.NeedsInstall() || got.Name != "Build box" {
		t.Fatalf("a host without Kaji = %+v", got)
	}
	// The dialog offers the setup itself. Without it the next retry in the background does so in a notice.
	const notice = "text:Kaji is not running on Build box"
	if j.app.Exists(notice) {
		t.Fatal("a notice offers what the dialog does")
	}
	j.app.Post(j.s.ResetSSHSetup)
	j.app.WaitFor(notice, 20*time.Second)
	j.add(t, "Build box", "build-box", 0, "")
	j.failed(t)
	j.app.Post(func() { j.s.SetupSSHHostByID(j.join().HostID) })
	j.closed(t)
	if hosts := j.sshHosts(); len(hosts) != 1 {
		t.Fatalf("saved hosts = %+v", hosts)
	}
}

func TestAddingAnSSHHostTellsWhatFailed(t *testing.T) {
	j := startSSHJoinTest(t)
	j.add(t, "", "dev@locked-box", 2222, "")
	got := j.failed(t)
	if got.ErrCode != string(sshtunnel.ErrAuthFailed) || !got.KeyMissing || got.Command != sshtunnel.KeygenCommand {
		t.Fatalf("a host that takes no key, on a computer without one = %+v", got)
	}
	j.touch(t, ".ssh/id_ed25519.pub")
	j.add(t, "", "dev@locked-box", 2222, "")
	got = j.failed(t)
	if want := "ssh-copy-id -i ~/.ssh/id_ed25519.pub -p 2222 dev@locked-box"; got.KeyMissing || got.Command != want {
		t.Fatalf("command = %q, want %q", got.Command, want)
	}
	if hosts := j.sshHosts(); len(hosts) != 1 {
		t.Fatalf("adding a host again after it failed saved %d", len(hosts))
	}

	j.add(t, "", "gone-box", 0, "")
	if got := j.failed(t); got.ErrCode != string(sshtunnel.ErrUnreachable) || got.Command != "" || !strings.Contains(got.Err, "No route to host") {
		t.Fatalf("a host out of reach = %+v", got)
	}
}

// The result of an address belongs to it alone: one that fails late is not shown for the address typed since, nor when the dialog opens again.
func TestLateSSHFailureStaysWithItsAddress(t *testing.T) {
	j := startSSHJoinTest(t)
	j.add(t, "", "slow-box", 0, "")
	if got := j.join(); !got.Connecting {
		t.Fatalf("a host being dialed = %+v", got)
	}
	// Editing the address and closing the dialog both end the wait.
	j.app.Post(j.s.ResetSSHSetup)
	j.app.Settle()
	slow := j.sshHosts()[0].ID
	j.touch(t, "answer")
	j.app.WaitUntil(10*time.Second, func() bool { return j.s.ConnStatus.GetUntracked() == "error" })
	if got := j.join(); got != (SSHJoin{}) || j.s.ActiveHostID.GetUntracked() != slow {
		t.Fatalf("a late failure is shown: %+v", got)
	}

	if err := os.Remove(filepath.Join(j.home, "answer")); err != nil {
		t.Fatal(err)
	}
	j.touch(t, "running")
	j.add(t, "", "slow-box", 0, "")
	// A dial starts on its own goroutine, so the next one would otherwise be able to overtake it.
	j.app.WaitUntil(10*time.Second, func() bool { return j.s.ConnStatus.GetUntracked() == "connecting" })
	j.add(t, "", "build-box", 0, "")
	j.touch(t, "answer")
	j.closed(t)
	if h, _ := j.s.savedHost(j.s.ActiveHostID.GetUntracked()); h.SSHTarget != "build-box" {
		t.Fatalf("connected to %q", h.SSHTarget)
	}
}

// A password that was forgotten is added to the entry the first try saved, and is kept once the daemon has taken it.
func TestAddingAnSSHHostAgainWithItsPassword(t *testing.T) {
	j := startSSHJoinTest(t)
	j.touch(t, "running")
	j.guard(t, "example-secret")
	j.add(t, "", "build-box", 0, "")
	if got := j.failed(t); !got.PasswordRefused || got.NeedsInstall() {
		t.Fatalf("a daemon that wants a password = %+v", got)
	}
	j.add(t, "", "build-box", 0, "example-secret")
	j.closed(t)
	j.app.WaitUntil(5*time.Second, func() bool {
		h := j.sshHosts()
		return len(h) == 1 && h[0].Token == "example-secret" && h[0].HasCredential
	})
}

// Opening another computer, as a notification does, ends the wait: the dial it replaces never answers.
func TestLeavingAnSSHHostEndsTheWait(t *testing.T) {
	j := startSSHJoinTest(t)
	j.add(t, "", "slow-box", 0, "")
	slow := j.sshHosts()[0].ID
	j.app.WaitUntil(5*time.Second, func() bool { return j.s.ActiveHostID.GetUntracked() == slow })
	j.app.Post(func() {
		local, _ := j.s.savedHost("local")
		go j.s.ConnectHost(local)
	})
	j.app.WaitUntil(10*time.Second, func() bool {
		return j.s.ActiveHostID.GetUntracked() == "local" && j.s.ConnStatus.GetUntracked() == "connected"
	})
	if got := j.join(); got != (SSHJoin{}) {
		t.Fatalf("the dialog still waits for the host left behind: %+v", got)
	}
}

// Adding a host that works with a wrong password leaves it the one it had, and connects with that.
func TestAddingAnSSHHostWithAWrongPasswordKeepsItsOwn(t *testing.T) {
	j := startSSHJoinTest(t)
	j.touch(t, "running")
	j.guard(t, "example-secret")
	j.add(t, "", "build-box", 0, "example-secret")
	j.closed(t)
	kept := j.sshHosts()[0]
	j.add(t, "", "build-box", 0, "wrong-secret")
	j.closed(t)
	if hosts := j.sshHosts(); len(hosts) != 1 || hosts[0].ID != kept.ID || hosts[0].Token != "example-secret" {
		t.Fatalf("saved hosts = %+v", hosts)
	}
}
