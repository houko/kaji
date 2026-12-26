//go:build !js

package navigation

import (
	"cmp"
	"context"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkingRowsHoldStill covers the order of the workspaces at work, in the sidebar as on Home: the one that started last is on top, and renaming the others, which moves the time of their last change, moves no row.
func WorkingRowsHoldStill(t *testing.T) {
	f := startAttentionRankApp(t)
	app := f.app
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	started := []string{f.idle, f.ready, f.asking}
	for _, ws := range started {
		sessions, err := f.cl.ListSessions(ctx, ws, false)
		if err != nil || len(sessions) == 0 {
			t.Fatalf("list the sessions of %s: %v", ws, err)
		}
		if _, err := f.cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessions[0].ID, Text: "hello, hang forever"}); err != nil {
			t.Fatal(err)
		}
	}
	app.Press("id:nav-home")
	app.WaitFor("id:home-section-count-working", 8*time.Second)
	app.WaitUntil(8*time.Second, func() bool { return app.Find("id:home-section-count-working").Text == "3" })
	app.Press("id:home-section-toggle-working")
	app.Press("id:sidebar-section-inbox:working")
	for _, ws := range started {
		app.WaitFor("id:sidebar-group-inbox:working >> id:ws-row-"+ws, 8*time.Second)
		app.WaitFor("id:home-section-working >> id:home-row-"+ws, 3*time.Second)
	}
	// Neither the pointer nor the keyboard focus may hold a list still here.
	app.Focus("id:home-dispatch-input")
	app.HoverOut()
	app.Settle()

	want := []string{f.asking, f.ready, f.idle}
	check := func(when string) {
		t.Helper()
		for _, row := range []string{"id:sidebar-group-inbox:working >> id:ws-row-", "id:home-section-working >> id:home-row-"} {
			got := slices.Clone(started)
			slices.SortFunc(got, func(a, b string) int {
				return cmp.Compare(app.Find(row+a).WindowFrame().Origin.Y, app.Find(row+b).WindowFrame().Origin.Y)
			})
			if !slices.Equal(got, want) {
				t.Fatalf("%s: %s shows %v, want %v", when, row, got, want)
			}
		}
	}
	check("at first")
	for ws, title := range map[string]string{f.idle: "Docs refresh, part two", f.ready: "Release notes draft"} {
		if _, err := f.cl.RenameWorkspace(ctx, ws, title); err != nil {
			t.Fatal(err)
		}
		app.WaitFor("id:sidebar-group-inbox:working >> id:ws-row-"+ws+" >> text:"+title, 5*time.Second)
	}
	app.Settle()
	check("after two renames")
	app.Screenshot("sidebar/working-rows-hold-still")
}
