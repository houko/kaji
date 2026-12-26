package screens

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLiveBoardRowsAreNamed(t *testing.T) {
	var items []protocol.BotItem
	for i := range 10 {
		it := studioItem(fmt.Sprint("job", i), "engineering", protocol.BotItemInProgress, "building", "", i)
		it.Title = fmt.Sprintf("Calendar  part %d", i)
		items = append(items, it)
	}
	var opened []string
	var connect func(string)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		connection := core.NewSignal(cx, "connected")
		connect = func(v string) { cx.Post(func() { connection.Set(v) }) }
		return studioLiveBoard(cx, new(uint64), func(now time.Time) wallStats {
			return wallSnapshot(items, companydata.OfficeFloors{}, protocol.DefaultStudioProfile(), summarizeOffice(items, nil, now), now)
		}, connection.Get, func() bool { return true }, func(room string, _ int) string { return room }, func(string) string { return "Demo" }, func() {}, func() {}, func() {},
			func(id string, mode int) { opened = append(opened, fmt.Sprint(id, " ", mode)) })
	}, nsgotest.Size(1280, 900), nsgotest.Locale("en"))
	app.Advance(3 * time.Second)

	rows := func() (out []*nsgotest.View) {
		for _, v := range app.Find("id:studio-live-data").Children {
			if v.Node != nil {
				out = append(out, v)
			}
		}
		return out
	}
	// The button and a click in the middle of its bounds open the same thing.
	same := func(selector, want string) {
		t.Helper()
		v := app.Find(selector)
		if v.Node.Role != core.RoleButton {
			t.Fatalf("%s is no button: %+v", selector, v.Node)
		}
		b := v.Node.Bounds
		opened = nil
		app.AccessibilityAction(selector, core.ActionActivate)
		app.PressAt("id:studio-live-data", core.Point{X: b.Origin.X + b.Size.Width/2, Y: b.Origin.Y + b.Size.Height/2})
		if len(opened) != 2 || opened[0] != want || opened[1] != want {
			t.Fatalf("%s opened %v, want %q twice", selector, opened, want)
		}
	}
	first := app.Find("id:studio-live-task-job9").Node
	if first.Label != "Calendar part 9 · Running" {
		t.Fatalf("overview row %+v", first)
	}
	same("label:"+first.Label, "job9 0")
	size := app.Find("id:studio-live-data").Frame.Size
	for _, v := range rows() {
		if b := v.Node.Bounds; b.Origin.Y < 0 || b.Origin.Y+b.Size.Height > size.Height+1 {
			t.Fatalf("%s at %v is outside %v", v.Node.Label, b, size)
		}
	}

	if app.Find("id:studio-live-floor-2").Node.Selected {
		t.Fatal("no floor is selected yet")
	}
	app.AccessibilityAction("id:studio-live-floor-2", core.ActionActivate)
	if !app.Find("id:studio-live-floor-2").Node.Selected {
		t.Fatal("the button did not select the floor")
	}
	b := app.Find("id:studio-live-floor-2").Node.Bounds
	app.PressAt("id:studio-live-data", core.Point{X: b.Origin.X + 20, Y: b.Origin.Y + b.Size.Height/2})
	if app.Find("id:studio-live-floor-2").Node.Selected {
		t.Fatal("a click on the row did not clear the floor")
	}

	app.Press("id:studio-wall-1")
	app.Advance(time.Second)
	if n := len(rows()); n != 8 || app.Exists("label:/part 0/") {
		t.Fatalf("%d rows named, want only the page's 8", n)
	}
	row := app.Find("label:/part 9/").Node
	if !strings.HasPrefix(row.Label, "Demo / Calendar part 9 · ") {
		t.Fatalf("project row %+v", row)
	}
	same("label:"+row.Label, "job9 1")
	app.Press("id:studio-wall-next")
	app.Advance(time.Second)
	if n := len(rows()); n != 2 || app.Exists("label:/part 9/") {
		t.Fatalf("%d rows named on the second page, want 2", n)
	}
	same("label:/part 0/", "job0 1")

	app.Press("id:studio-wall-5")
	app.Advance(time.Second)
	if n := len(rows()); n != 8 {
		t.Fatalf("%d collaboration rows named, want 8", n)
	}
	same("label:/^Calendar part 0 · /", "job0 5")

	// The technology tab starts with two rows about this computer, which open nothing.
	app.Press("id:studio-wall-3")
	app.Advance(time.Second)
	if v := app.Find("id:studio-live-row-1").Node; v.Role != core.RoleText || v.HasAction(core.ActionActivate) {
		t.Fatalf("runtime row %+v", v)
	}
	same("id:studio-live-row-3", "job9 3")

	connect("connecting")
	app.Advance(time.Second)
	if n := len(rows()); n != 0 {
		t.Fatalf("%d rows named while the board shows none", n)
	}
}
