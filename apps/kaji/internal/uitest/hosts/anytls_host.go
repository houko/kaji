//go:build !js

package hosts

import (
	"net/url"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls/anytlstest"
)

// AnyTLSHost adds a computer behind an AnyTLS server: on a desktop from the form, after a wrong password was explained, and on a phone from a pasted link and a pairing link.
func AnyTLSHost(t *testing.T) {
	far := startRemoteHost(t, "home-lab")
	addr, err := url.Parse(far.WSURL())
	if err != nil {
		t.Fatal(err)
	}
	srv := anytlstest.Start(t, "correct horse")
	invite := func() string {
		inv, err := far.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
		if err != nil {
			t.Fatal(err)
		}
		return inv.Link
	}
	connected := func(st *state.AppState) func() bool {
		return func() bool {
			return st.ConnStatus.Get() == "connected" && st.ServerInfo.Get().ServerID == far.ServerID()
		}
	}

	t.Run("desktop", func(t *testing.T) {
		near, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { near.Close() })
		var st *state.AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			st = state.NewAppState(cx, state.BootOptions{DaemonURL: near.WSURL(), SkipFirstRun: true})
			return shell.Root{App: st}
		}, fixture.FocusingViews(), nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Secrets(map[string]string{}), fixture.EnglishStorage(nil))
		fill := func(password, credential string) {
			fixture.OpenFromMore(app, "nav-more-add-host")
			app.WaitFor("id:add-host-dialog", 3*time.Second)
			app.Press("id:add-host-method-anytls")
			app.WaitFor("id:add-host-anytls-server", 3*time.Second)
			app.Type("id:add-host-name", "Home Lab")
			app.Type("id:add-host-anytls-server", srv.Addr)
			app.Type("id:add-host-anytls-password", password)
			app.Type("id:add-host-anytls-fingerprint", srv.PinSHA256)
			app.Type("id:add-host-anytls-credential", credential)
		}
		fill("wrong", "")
		app.Press("id:add-host-submit")
		app.Settle()
		if !app.Exists("id:add-host-dialog") {
			t.Fatal("the form closed without the computer's address")
		}
		app.Screenshot("anytls-host/01-address-missing")
		app.Type("id:add-host-anytls-daemon", addr.Host)
		app.Press("id:add-host-submit")
		app.WaitForGone("id:add-host-dialog", 5*time.Second)
		fixture.WaitState(t, app, 15*time.Second, func() bool {
			return st.ConnStatus.Get() == "error" && st.ConnHelp.Get() == "The AnyTLS server hung up. Check the AnyTLS password."
		})
		fill("correct horse", invite())
		app.Type("id:add-host-anytls-daemon", addr.Host)
		app.Press("id:add-host-submit")
		app.WaitForGone("id:add-host-dialog", 5*time.Second)
		fixture.WaitState(t, app, 15*time.Second, connected(st))
	})

	t.Run("phone", func(t *testing.T) {
		var st *state.AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			st = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
			return shell.Root{App: st}
		}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Secrets(map[string]string{}), fixture.EnglishStorage(nil))
		app.Post(func() { st.AddHostOpen.Set(true) })
		app.WaitFor("id:add-host-url", 5*time.Second)
		target := srv.Target("")
		app.Type("id:add-host-url", target.URI())
		app.WaitFor("id:add-host-anytls-daemon", 3*time.Second)
		app.Type("id:add-host-anytls-daemon", addr.Host)
		app.Type("id:add-host-anytls-credential", invite())
		app.Settle()
		app.Screenshot("anytls-host/02-phone")
		app.Press("id:add-host-submit")
		fixture.WaitState(t, app, 15*time.Second, connected(st))
		app.WaitForGone("id:add-host-dialog", 5*time.Second)
	})
}
