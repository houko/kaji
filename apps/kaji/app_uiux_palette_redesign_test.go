//go:build !js

package main

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/protocol"
)

// closePalette leaves the command center with Escape, which first clears a query.
func closePalette(app *nsgotest.App) {
	for range 2 {
		if !app.Exists("id:command-center-palette") {
			return
		}
		app.Key("escape")
		app.Settle()
	}
	app.WaitForGone("id:command-center-palette", 3*time.Second)
}

// openPalette opens the command center with mod+k and types query into it.
func openPalette(app *nsgotest.App, query string) {
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	if query != "" {
		app.Type("id:command-center-palette >> role:textbox", query)
	}
}

// startPaletteWaits creates two workspaces that wait on the user, a permission (Deploy) and a question (Storage), and an archived one (Ship spike), and waits until both waits are pending.
func startPaletteWaits(t *testing.T, app *nsgotest.App, cl *client.Client, repo string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	demo := &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}
	create := func(title, prompt string) protocol.CreateWorkspaceResponse {
		t.Helper()
		req := protocol.CreateWorkspaceRequest{Cwd: repo, Title: title}
		if prompt != "" {
			req.InitialAgent, req.InitialPrompt = demo, prompt
		}
		ws, err := cl.CreateWorkspace(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return ws
	}
	agentOf := func(wsID string) protocol.AgentSnapshot {
		t.Helper()
		agents, err := cl.ListAgents(ctx, wsID, false)
		if err != nil || len(agents) != 1 {
			t.Fatalf("agents of %s: %v %+v", wsID, err, agents)
		}
		return agents[0]
	}
	deploy := create("Deploy", "Run shell verification with permission")
	storage := create("Storage", "Ask a question about storage")
	spike := create("Ship spike", "")
	if _, err := cl.ArchiveWorkspace(ctx, spike.Workspace.ID, false, true); err != nil {
		t.Fatal(err)
	}
	deployAgent, storageAgent := agentOf(deploy.Workspace.ID), agentOf(storage.Workspace.ID)
	app.WaitUntil(8*time.Second, func() bool { return len(agentAttention(t, cl, deployAgent.ID).PendingPermissions) == 1 })
	app.WaitUntil(8*time.Second, func() bool { return len(agentAttention(t, cl, storageAgent.ID).PendingQuestions) == 1 })
	app.WaitFor("id:home-section-needs >> id:home-row-"+storage.Workspace.ID, 5*time.Second)
}

// TestKajiPaletteRedesign: with two workspaces waiting, mod+k opens on Needs you, numbered, then the actions; 1 lands on the permission's agent with the attention slot focused, while a digit is text once the query holds any; there the palette's Approve and Deny show their keys, and d denies from the palette; ",auto" finds the auto review setting, which Enter opens in Settings, highlighted; ">ship" finds only actions; is:archived lists only the archived workspace.
func TestKajiPaletteRedesign(t *testing.T) {
	app, cl, repo := startHomeTestApp(t, 1280, 820, nil)
	app.WaitFor("id:home-surface", 5*time.Second)
	startPaletteWaits(t, app, cl, repo)

	// 1. The empty query opens on Needs you: the permission, then the question, numbered 1 and 2, each with what it asks; the actions follow.
	openPalette(app, "")
	app.WaitFor("id:cc-needs-1", 5*time.Second)
	app.WaitFor("id:cc-needs-1 >> text:Deploy", 3*time.Second)
	app.WaitFor("id:cc-needs-2 >> text:Storage", 3*time.Second)
	app.WaitFor("id:cc-needs-2 >> text:Clarify architecture preference", 3*time.Second)
	headings := app.Query("id:command-center-palette >> text:/^(?i)(needs you|recent|actions)$/")
	if len(headings) < 2 || headings[0].Text != "Needs you" || headings[len(headings)-1].Text != "Actions" {
		var got []string
		for _, h := range headings {
			got = append(got, h.Text)
		}
		t.Fatalf("the empty query's sections are %q, want Needs you first and Actions last", got)
	}
	app.WaitFor("id:command-center-palette >> role:option >> text:Next workspace that needs you", 3*time.Second)
	app.WaitFor("id:command-center-palette >> role:option >> text:New workspace", 3*time.Second)
	expireToasts(app)
	app.Settle()
	app.Screenshot("palette/after-empty")

	// A digit is text once the query holds any: "s1" stays in the field and opens nothing.
	app.Type("id:command-center-palette >> role:textbox", "s")
	app.KeyPress("id:command-center-palette >> role:textbox", "1")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:command-center-palette >> role:textbox").Text == "s1" })
	if !app.Exists("id:command-center-palette") || app.Exists("id:workspace-surface") {
		t.Fatal("a digit after text opened a Needs you row")
	}
	app.Key("escape")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:command-center-palette >> role:textbox").Text == "" })

	// 2. 1 lands on the agent that waits for the permission, the attention slot taking the keyboard.
	app.WaitFor("id:cc-needs-1", 3*time.Second)
	app.Key("1")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("id:attention-slot >> id:permission-card", 5*time.Second)
	app.WaitFor("id:attention-key-attention.approve", 3*time.Second)
	app.WaitFor("id:agent-conversation >> text:Run shell verification with permission >> nth=0", 5*time.Second)

	// With the permission on show, the empty query's Approve and Deny show their slot keys, which work from the palette: d denies it and closes the palette.
	openPalette(app, "")
	app.WaitFor("id:command-center-palette >> role:option >> text:/^Approve$/ >> nth=0", 3*time.Second)
	app.WaitFor("id:command-center-palette >> role:option >> text:/^(?i)a$/ >> nth=0", 3*time.Second)
	app.WaitFor("id:command-center-palette >> role:option >> text:/^(?i)d$/ >> nth=0", 3*time.Second)
	expireToasts(app)
	app.Settle()
	app.Screenshot("palette/after-slot-keys")
	app.Key("d")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	app.WaitForGone("id:attention-slot >> id:permission-card", 5*time.Second)

	// 3. ",auto" lists the settings, auto review's reviewer model among them under its group and section; Enter on it opens Settings with the row highlighted.
	openPalette(app, ",auto")
	app.WaitFor("id:command-center-palette >> role:option >> text:Reviewer model", 3*time.Second)
	app.WaitFor("id:command-center-palette >> text:Agents › Models & permissions >> nth=0", 3*time.Second)
	app.Settle()
	app.Screenshot("palette/after-settings-search")
	app.Type("id:command-center-palette >> role:textbox", " review model")
	app.Key("enter")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.WaitFor("id:settings-page-models >> id:settings-item-auto-review.model", 3*time.Second)
	if app.Find("id:settings-item-auto-review.model").Style.Background == 0 {
		t.Fatal("the setting the palette opened is not highlighted")
	}

	// 4. ">ship" finds the Ship action but no workspace, which a plain search finds.
	openPalette(app, ">ship")
	app.WaitFor("id:command-center-palette >> role:option >> text:Run the Ship action", 3*time.Second)
	if app.Exists("id:command-center-palette >> text:Ship spike") {
		t.Fatal(">ship lists a workspace")
	}
	app.Key("escape")
	app.Type("id:command-center-palette >> role:textbox", "ship")
	app.WaitFor("id:command-center-palette >> role:option >> text:Ship spike", 3*time.Second)
	closePalette(app)

	// 5. is:archived lists the archived workspace alone.
	openPalette(app, "is:archived")
	app.WaitFor("id:command-center-palette >> role:option >> text:Ship spike", 3*time.Second)
	for _, title := range []string{"Deploy", "Storage"} {
		if app.Exists("id:command-center-palette >> role:option >> text:" + title) {
			t.Fatalf("is:archived lists the active workspace %s", title)
		}
	}
	app.Settle()
	app.Screenshot("palette/after-archived-filter")
	closePalette(app)
}
