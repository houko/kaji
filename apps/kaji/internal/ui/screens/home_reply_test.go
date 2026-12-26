//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Home's reply box holds what was written for the session of the selected row, so it is not sent to the next one.
func TestHomeReplyStaysWithItsSession(t *testing.T) {
	var row *core.Signal[state.HomeRow]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		row = core.NewSignalFunc(cx, state.HomeRow{Session: protocol.SessionSnapshot{ID: "one"}}, nil)
		return homeReply(cx, s, row.Get)
	})
	app.Type("id:home-reply", "Ship it")
	row.Set(state.HomeRow{Session: protocol.SessionSnapshot{ID: "two"}})
	app.Settle()
	if got := app.Find("id:home-reply").Text; got != "" {
		t.Errorf("the next session's reply reads %q", got)
	}
	row.Set(state.HomeRow{Session: protocol.SessionSnapshot{ID: "one"}})
	app.Settle()
	if got := app.Find("id:home-reply").Text; got != "Ship it" {
		t.Errorf("the reply reads %q", got)
	}
}
