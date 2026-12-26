//go:build !js

package workspaces

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sayInTerminal fills the only terminal of workspace ws with lines of text, waits until they are there and returns the terminal's ID.
func sayInTerminal(t *testing.T, app *nsgotest.App, cl *client.Client, ws, text string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var terms []protocol.TerminalInfo
	app.WaitUntil(10*time.Second, func() bool {
		var err error
		terms, err = cl.ListTerminals(ctx, ws)
		return err == nil && len(terms) == 1
	})
	if err := cl.SendTerminalInput(ctx, terms[0].ID, "clear; yes '"+text+"' | head -60\r"); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool {
		out, err := cl.CaptureTerminal(ctx, terms[0].ID)
		return err == nil && strings.Contains(out, text) && !strings.Contains(out, "yes")
	})
	return terms[0].ID
}

// TerminalQuotes covers quoting what is selected in a terminal to the session, from the terminal's menu and from the button that shows while something is selected.
func TerminalQuotes(t *testing.T) {
	t.Setenv("PS1", "$ ")
	app, d := fixture.StartTestApp(t, 1280, 820, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	cl := fixture.DialTestDaemon(t, d)
	list, err := cl.ListWorkspaces(context.Background(), false)
	if err != nil || len(list) == 0 {
		t.Fatalf("workspaces = %v, %v", list, err)
	}
	fixture.ShowDocument(app, "terminal")
	app.WaitFor("id:terminal-active", 10*time.Second)
	sayInTerminal(t, app, cl, list[0].ID, "3 failed, 41 passed")
	app.Press("id:terminal-active")
	app.Settle()
	if app.Exists("id:btn-terminal-quote") {
		t.Fatal("a quote is offered while nothing is selected")
	}
	quote := func() nsgotest.MenuItem {
		t.Helper()
		app.RightClick("id:terminal-active")
		i := slices.IndexFunc(app.PopupMenu, func(it nsgotest.MenuItem) bool { return it.Label == "Quote" })
		if i < 0 {
			t.Fatalf("the terminal's menu has no Quote: %+v", app.PopupMenu)
		}
		return app.PopupMenu[i]
	}
	if !quote().Disabled {
		t.Fatal("the menu quotes nothing")
	}
	app.ChoosePopup("Select all")
	app.WaitFor("id:btn-terminal-quote", 3*time.Second)
	app.Settle()
	app.Screenshot("terminal-quotes/selection")
	if quote().Disabled {
		t.Fatal("the menu does not quote what is selected")
	}
	app.ChoosePopup("Quote")
	app.WaitFor("text:/added to your message/", 3*time.Second)
	// The same text again is the same quote.
	app.Press("id:btn-terminal-quote")

	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:composer-context-attachment-terminal_quote", 5*time.Second)
	if got := app.Query("id:composer-context-attachment-terminal_quote"); len(got) != 1 {
		t.Fatalf("%d quotes, want 1", len(got))
	}
	app.Settle()
	app.Screenshot("terminal-quotes/composer")
}

// PhoneTerminalQuotes covers the same on a phone, where a long press selects.
func PhoneTerminalQuotes(t *testing.T) {
	t.Setenv("PS1", "$ ")
	app, cl, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-terminal", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-terminal")
	app.Press("id:contact-pane-terminal")
	app.WaitFor("id:terminal-keyboard", 10*time.Second)
	id := sayInTerminal(t, app, cl, ws.Workspace.ID, "3 failed, 41 passed")
	if app.Exists("id:btn-terminal-quote") {
		t.Fatal("a quote is offered while nothing is selected")
	}
	screen := "id:terminal-view-" + id + "-screen"
	if fixture.Headless() {
		app.LongPress(screen)
	} else {
		// A narrow window of a desktop is still a desktop, where a right click opens the menu.
		app.RightClick(screen)
	}
	app.WaitFor("text:Select All", 3*time.Second)
	app.Press("text:Select All")
	app.WaitFor("id:btn-terminal-quote", 3*time.Second)
	app.Settle()
	app.Screenshot("terminal-quotes/phone")
	app.Press("id:btn-terminal-quote")
	app.WaitFor("text:/added to your message/", 3*time.Second)
}
