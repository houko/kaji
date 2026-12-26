//go:build !js

package mobile

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileTwoColumns opens conversations beside the lists on a tablet: a tab changes the list alone, the open conversation is marked in it, back is there only over a page of its own, and folding or turning the window keeps the draft and the place in the conversation.
func MobileTwoColumns(t *testing.T) {
	app, cl, repo := startMobileShellApp(t, nsgotest.Size(1024, 768), nsgotest.Idiom(core.IdiomTablet))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	create := func(title, prompt string) protocol.CreateWorkspaceResponse {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: prompt})
		if err != nil || res.Session == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return res
	}
	first, second := create("fix-auth-401", "Explain the login flow"), create("api-pagination", "Explain the storage layer")
	for _, s := range []protocol.CreateWorkspaceResponse{first, second} {
		if _, err := cl.WaitForFinish(ctx, s.Session.ID, 20000); err != nil {
			t.Fatal(err)
		}
	}
	// The first one gets longer than any of the windows below.
	for _, ask := range []string{"Which step fails", "What does the token hold", "How long does it live", "Where is it kept", "Who may renew it"} {
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: first.Session.ID, Text: ask}); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitForFinish(ctx, first.Session.ID, 20000); err != nil {
			t.Fatal(err)
		}
	}
	app.WaitFor("id:phone-no-page", 5*time.Second)
	beside := func(what string) {
		t.Helper()
		tabs, page := app.Find("id:phone-tabs-column").WindowFrame(), app.Find("id:session-conversation").WindowFrame()
		if tabs.Origin.X != 0 || page.Origin.X < tabs.Origin.X+tabs.Size.Width || page.Size.Width < 340 {
			t.Fatalf("%s: the tabs take %v and the conversation %v", what, tabs, page)
		}
	}

	// 1. A conversation opens beside the list, without a way back it does not need.
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, first.Workspace.ID)
	app.Press("id:ws-row-" + first.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)
	app.WaitForGone("id:phone-no-page", 3*time.Second)
	app.WaitFor("id:tab-bar", 3*time.Second)
	app.Settle()
	beside("opened")
	if app.Exists("id:btn-mobile-back") {
		t.Fatal("the page beside the tabs goes back to nothing")
	}
	app.Screenshot("two-columns/conversation")

	// 2. Another row changes the conversation, and another tab the list alone.
	app.Type("id:session-composer-input", "Keep this draft")
	app.Press("id:ws-row-" + second.Workspace.ID)
	app.WaitFor("id:session-conversation >> id:user-message >> text:Explain the storage layer", 5*time.Second)
	app.Press("id:ws-row-" + first.Workspace.ID)
	app.WaitFor("id:session-conversation >> id:user-message >> text:Explain the login flow", 5*time.Second)
	fixture.PressMobileTab(app, "tab-hosts")
	app.WaitFor("id:hosts-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-hosts")
	if !app.Exists("id:session-conversation") {
		t.Fatal("another tab closed the conversation beside it")
	}

	// 3. A page over the conversation has its way back.
	app.Press("id:thread-contact")
	app.WaitFor("id:btn-mobile-back", 5*time.Second)
	fixture.ExpireToasts(app)
	app.Press("id:btn-mobile-back")
	app.WaitForGone("id:btn-mobile-back", 3*time.Second)
	app.WaitFor("id:session-conversation", 3*time.Second)

	// 4. Turned, folded and unfolded again, the conversation keeps its draft and the place it was scrolled back to, and folded it has the window to itself.
	app.ScrollTo("id:session-conversation", core.Point{Y: 120})
	app.WaitFor("id:thread-latest", 3*time.Second)
	kept := func(what string) {
		t.Helper()
		app.Settle()
		if got := app.Find("id:session-composer-input").Text; got != "Keep this draft" {
			t.Fatalf("%s: the draft is %q", what, got)
		}
		if at := app.Find("id:session-conversation").Offset.Y; at < 60 || !app.Exists("id:thread-latest") {
			t.Fatalf("%s: the conversation went from where it was read to %v", what, at)
		}
	}
	app.Resize(744, 1133)
	kept("turned")
	beside("turned")
	app.Screenshot("two-columns/turned")
	app.Resize(390, 844)
	kept("folded")
	if app.Exists("id:phone-tabs-column") || !app.Exists("id:btn-mobile-back") {
		t.Fatal("the folded phone still shows two columns")
	}
	app.Resize(842, 701)
	kept("unfolded")
	beside("unfolded")
	fixture.TabSelected(t, app, "tab-hosts")

	// 5. On its side a phone is wide and too low for two columns.
	app.Resize(932, 430)
	kept("on its side")
	if app.Exists("id:phone-tabs-column") {
		t.Fatal("a phone on its side shows two columns")
	}

	// 6. A tablet's keyboard sends with Command and Return.
	app.Resize(1024, 768)
	app.Settle()
	app.Focus("id:session-composer-input")
	app.Key("mod+enter")
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:session-composer-input").Text == "" })
	app.WaitFor("id:session-conversation >> id:user-message >> text:Keep this draft", 5*time.Second)
}
