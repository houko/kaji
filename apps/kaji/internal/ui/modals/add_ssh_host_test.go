//go:build !js && !ios && !android

package modals

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// TestAddSSHHostDialogShowsHowItWent covers the dialog alone: what each result of the connection makes of it, and that a result does not outlive its address or the dialog.
func TestAddSSHHostDialogShowsHowItWent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return addHostDialog(cx, st)
	}, nsgotest.Size(900, 900), nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en"}), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	join := func(j state.SSHJoin) {
		t.Helper()
		j.HostID, j.Name = "host-1", "Build box"
		app.Post(func() { st.SSHSetup.Join.Set(j) })
		app.Settle()
	}
	shows := func(text string) {
		t.Helper()
		app.WaitFor("text:"+text, 3*time.Second)
	}
	app.Post(func() { st.AddHostOpen.Set(true) })
	app.WaitFor("id:add-host-dialog", 3*time.Second)
	app.Press("id:add-host-method-ssh")
	app.WaitFor("id:add-host-ssh-target", 3*time.Second)
	if app.Exists("id:add-host-daemon-port") || app.Exists("id:add-host-ssh-daemon-password") || app.Exists("id:ssh-setup-service") {
		t.Fatal("the daemon's settings or the setup show before anyone asks for them")
	}
	app.Type("id:add-host-ssh-target", "build-box")

	join(state.SSHJoin{Connecting: true})
	shows("Connecting...")
	shows("Close")
	join(state.SSHJoin{ErrCode: string(sshtunnel.ErrDaemonNotRunning), Err: "connect failed"})
	shows("Kaji is not running on Build box")
	shows("Install / start Kaji")
	app.WaitFor("id:ssh-setup-service", 3*time.Second)
	join(state.SSHJoin{ErrCode: string(sshtunnel.ErrAuthFailed), Err: "Permission denied (publickey).", Command: "ssh-copy-id -i ~/.ssh/id_ed25519.pub build-box"})
	shows("Or install your public key on the host:")
	shows("Try again")
	app.Press("id:add-host-ssh-command-copy")
	if got := app.Clipboard; got != "ssh-copy-id -i ~/.ssh/id_ed25519.pub build-box" {
		t.Fatalf("copied %q", got)
	}
	join(state.SSHJoin{PasswordRefused: true, Err: "unauthorized"})
	shows("The daemon password is missing or wrong")
	app.WaitFor("id:add-host-ssh-daemon-password", 3*time.Second)

	app.Type("id:add-host-ssh-target", "build-box-2")
	app.WaitForGone("id:add-host-ssh-reason", 3*time.Second)
	if st.SSHSetup.Join.GetUntracked() != (state.SSHJoin{}) {
		t.Fatal("the result stays after the address changed")
	}

	join(state.SSHJoin{ErrCode: string(sshtunnel.ErrUnreachable), Err: "No route to host"})
	shows("The host is unreachable")
	app.Key("escape")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)
	app.Post(func() { st.AddHostOpen.Set(true) })
	app.WaitFor("id:add-host-ssh-target", 3*time.Second)
	if app.Exists("id:add-host-ssh-reason") {
		t.Fatal("the dialog opens with the result of the last host")
	}
}
