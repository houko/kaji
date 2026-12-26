//go:build !js

package sidebar

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneSpacesHoldStillUnderAFinger has the newest workspace take the first place while the user's hand is on the list: no row moves until the finger is up, and after a scroll not before the reader had the time to tap what they found.
func TestPhoneSpacesHoldStillUnderAFinger(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		cx.Effect(func() {
			if s.ConnStatus.Get() != "connected" {
				cx.Untrack(func() { s.ConnStatus.Set("connected") })
			}
		})
		s.CompactLayout.Set(true)
		s.Shell.SelectMobileTab(state.MobileTabSpaces)
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}})
		return core.View{Style: phone.Fill, Children: []core.Node{PhoneView(cx, s)}}
	}, nsgotest.Size(390, 400), nsgotest.Idiom(core.IdiomPhone))
	now := time.Now()
	// put has the host report the workspaces with newest changed last.
	put := func(newest string) {
		var list []protocol.Workspace
		for i, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
			at := now.Add(-time.Duration(i+1) * time.Minute)
			if id == newest {
				at = now
			}
			list = append(list, protocol.Workspace{ID: id, Title: "Talk " + id, ProjectID: "kaji", CreatedAt: at, UpdatedAt: at})
		}
		app.Post(func() { s.Workspaces.Set(list) })
		app.Settle()
	}
	order := func() []string {
		var out []string
		var walk func(v *nsgotest.View)
		walk = func(v *nsgotest.View) {
			if id, ok := strings.CutPrefix(v.Props.TestID, "ws-row-"); ok && len(id) == 1 && !slices.Contains(out, id) {
				out = append(out, id)
			}
			for _, c := range v.Children {
				walk(c)
			}
		}
		walk(app.Find("id:sidebar-list"))
		return out
	}
	first := func(what, want string) {
		t.Helper()
		if got := order(); len(got) != 8 || got[0] != want {
			t.Fatalf("%s: rows %v, want %s first", what, got, want)
		}
	}
	put("a")
	first("at first", "a")

	row := app.Find("id:ws-row-a").WindowFrame()
	finger := app.Touch("id:ws-row-a", core.Point{X: row.Size.Width / 2, Y: row.Size.Height / 2})
	put("c")
	first("with a finger on the list", "a")
	finger.Cancel()
	app.Advance(300 * time.Millisecond)
	first("once the finger is up", "c")

	app.DragScroll("id:spaces-scroll", core.Point{Y: 60}, 0)
	put("e")
	app.Advance(400 * time.Millisecond)
	first("just after a scroll", "c")
	app.Advance(time.Second)
	first("a moment after the scroll", "e")
}
