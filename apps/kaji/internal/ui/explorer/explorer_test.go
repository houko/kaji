//go:build !js && !android

package explorer

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestChangesLinkWithoutLines has a picture as the only change of the checkout, which adds and removes no lines.
func TestChangesLinkWithoutLines(t *testing.T) {
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return changesLink(cx, st, nil)
	}, nsgotest.Size(280, 60), nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, Locale: "en"}))
	for _, tc := range []struct {
		status protocol.CheckoutStatus
		want   string
	}{
		{protocol.CheckoutStatus{IsGitRepo: true}, ""},
		{protocol.CheckoutStatus{IsGitRepo: true, Dirty: true, ModifiedCount: 2, Additions: 3}, "Changes +3 −0"},
		{protocol.CheckoutStatus{IsGitRepo: true, Dirty: true, ModifiedCount: 1}, "Changes"},
	} {
		st.CheckoutStatus.Set(&tc.status)
		app.Settle()
		if tc.want == "" {
			if app.Exists("id:explorer-changes-link") {
				t.Error("a checkout without changes offers to show them")
			}
			continue
		}
		if !app.Exists("id:explorer-changes-link") {
			t.Errorf("no way to the changes of %+v", tc.status)
			continue
		}
		if got := app.Find("id:explorer-changes-link").Props.Label; got != tc.want {
			t.Errorf("the link is called %q, want %q", got, tc.want)
		}
		if tc.want == "Changes" && (app.Exists("text:+0") || app.Exists("text:−0")) {
			t.Error("the link counts no lines")
		}
	}
	app.Press("id:explorer-changes-link")
	app.Settle()
	if pane := st.ActivePane.GetUntracked(); pane != state.PaneDiff {
		t.Errorf("the link opened %q", pane)
	}
}
