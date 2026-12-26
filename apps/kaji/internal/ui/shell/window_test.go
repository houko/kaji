package shell

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// A new window gets all it takes to reach the host on show, whichever way that is.
func TestNewWindowOpensOnTheActiveHost(t *testing.T) {
	local := state.HostEntry{ID: "local", URL: "ws://127.0.0.1:6767/ws", IsLocal: true}
	token := state.HostEntry{ID: "token", URL: "wss://studio.example/ws", Token: "secret"}
	ssh := state.HostEntry{ID: "ssh", Transport: state.HostTransportSSH, SSHTarget: "dev@studio.example", DaemonPort: 6767}
	cx := core.NewRoot(core.RootOptions{})
	app := &state.AppState{Hosts: core.NewSignalFunc(cx, []state.HostEntry{local, token, ssh}, nil), ActiveHostID: core.NewSignal(cx, ""), Cloudflare: &state.CloudflareState{}}
	for _, want := range []state.HostEntry{token, ssh} {
		app.ActiveHostID.Set(want.ID)
		if got := windowOptions(app); got.DaemonURL != local.URL || got.Host == nil || *got.Host != want {
			t.Errorf("%s: a new window opens with %+v on %+v", want.ID, got, got.Host)
		}
	}
	app.ActiveHostID.Set("local")
	if got := windowOptions(app); got.DaemonURL != local.URL || got.Host != nil {
		t.Errorf("a new window opens with %+v", got)
	}
}
