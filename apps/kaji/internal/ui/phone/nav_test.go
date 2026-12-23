//go:build !js

package phone

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestLevelsBack has a pushed page with a level open in its own place: back closes the level first, then the page, and a covered page's level leaves back alone.
func TestLevelsBack(t *testing.T) {
	var nav *base.Nav[string]
	var searching *core.Signal[bool]
	popped := ""
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		nav = base.NewNav(cx, "root", "list", "detail")
		return nav.Stack(Fill, func(cx *core.Scope, r string, _ func() int) base.NavPage {
			l := ProvideLevels(cx, r != "root")
			page := base.NavPage{HeaderHidden: true, TestID: "page-" + r, NoPopOnBackFunc: l.Open, NoPopOnSwipeFunc: l.Open, OnBackPress: func() {
				if core.Untracked(cx, l.Open) {
					cx.Post(func() { l.Back(cx) })
				}
			}, OnDismiss: func() { popped = r }}
			page.Children = []core.Node{core.Func(func(cx *core.Scope) core.Node {
				if r == "list" {
					searching = core.NewSignal(cx, true)
					InPage(cx, searching.Get, func() { searching.Set(false) })
				}
				return core.View{Style: Fill, Children: []core.Node{core.Text{TestID: "text-" + r, Content: r}}}
			})}
			return page
		})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	app.WaitFor("id:text-detail", time.Second)
	if app.Exists("id:text-list") {
		t.Error("a covered page still shows")
	}
	app.Back()
	app.WaitFor("id:text-list", time.Second)
	if popped != "detail" {
		t.Fatalf("back popped %q, want detail", popped)
	}
	app.Back()
	app.WaitUntil(time.Second, func() bool { return !searching.GetUntracked() })
	if !app.Exists("id:text-list") {
		t.Fatalf("back left the page with a level open: popped %q, routes %v, searching %v", popped, nav.Routes(), searching.GetUntracked())
	}
	app.Back()
	app.WaitFor("id:text-root", time.Second)
	if popped != "list" {
		t.Fatalf("back popped %q, want list", popped)
	}
}
