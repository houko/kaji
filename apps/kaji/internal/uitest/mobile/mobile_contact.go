//go:build !js

package mobile

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileContactOrganizeAcceptance files a workspace from its page, by its column, a color and quiet, and archives it, which leaves its page and its conversation for the tab they were opened from.
func MobileContactOrganizeAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"zh-Hans"}`, "kaji.appearance": `{"version":0,"value":"dark"}`}))
	fixture.StartPhoneDemo(app)
	app.WaitFor("id:mobile-workspace-header", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 8*time.Second)
	saved := func(ok func(protocol.Workspace) bool) {
		t.Helper()
		app.WaitUntil(6*time.Second, func() bool {
			list, err := cl.ListWorkspaces(t.Context(), true)
			return err == nil && len(list) == 1 && ok(list[0])
		})
	}
	onPhone := fixture.Headless() || runtime.GOOS != "darwin" // a Mac window that is as narrow as a phone is still a Mac's
	// The answer arrived while its conversation was open, so it is read once the user goes back.
	unread := func() bool {
		sessions, err := cl.ListSessions(t.Context(), "", false)
		return err != nil || slices.ContainsFunc(sessions, func(a protocol.SessionSnapshot) bool { return a.AttentionRequired })
	}
	app.WaitUntil(6*time.Second, unread)
	app.Press("id:btn-mobile-back")
	app.WaitFor("id:tab-bar", 3*time.Second)
	if onPhone {
		app.WaitUntil(6*time.Second, func() bool { return !unread() })
	}
	list, err := cl.ListWorkspaces(t.Context(), false)
	if err != nil || len(list) != 1 {
		t.Fatalf("%d workspaces, %v", len(list), err)
	}
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:ws-row-"+list[0].ID, 3*time.Second)
	app.Press("id:ws-row-" + list[0].ID)
	app.WaitFor("id:mobile-workspace-header", 3*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-organize", 3*time.Second)
	choose := func(row, choice string) {
		t.Helper()
		app.ScrollIntoView("id:" + row)
		app.Press("id:" + row)
		app.WaitFor("id:"+choice, 3*time.Second)
		app.Settle()
		app.Screenshot("contact/" + row)
		app.Press("id:" + choice)
		app.WaitForGone("id:"+choice, 3*time.Second)
	}
	choose("contact-board", "contact-board-"+string(protocol.BoardInReview))
	saved(func(w protocol.Workspace) bool { return w.BoardStatus == protocol.BoardInReview })
	choose("contact-color", "contact-color-emerald")
	saved(func(w protocol.Workspace) bool { return w.Color == "emerald" })
	choose("contact-mute", "contact-mute-"+state.MuteAlways)
	saved(func(w protocol.Workspace) bool { return w.Muted && w.MutedUntil == nil })
	app.Settle()
	app.Screenshot("contact/organized")
	app.Press("id:contact-more")
	app.WaitFor("id:contact-archive", 3*time.Second)
	app.Settle()
	app.Screenshot("contact/more")
	app.Press("id:contact-archive")
	// The demo's checkout holds uncommitted work, so archiving asks first.
	app.WaitFor("id:archive-confirm-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("contact/archive")
	app.Press("id:archive-confirm-delete")
	saved(func(w protocol.Workspace) bool { return w.Archived })
	app.WaitForGone("id:phone-contact", 4*time.Second)
	app.WaitForGone("id:mobile-workspace-header", 4*time.Second)
	app.WaitFor("id:tab-bar", 3*time.Second)
}
