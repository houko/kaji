//go:build !js

package mobile

import (
	"context"
	"strings"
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

// fits fails the test unless every one of sels takes a finger and stands inside a window width wide.
func fits(t *testing.T, app *nsgotest.App, width core.Points, sels ...string) {
	t.Helper()
	for _, sel := range sels {
		if f := app.Find(sel).WindowFrame(); f.Size.Width < 44 || f.Size.Height < 44 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > width+.5 {
			t.Fatalf("%s is clipped or too small at %v: %v", sel, width, f)
		}
	}
}

// MobileSpacesViews covers what stands beside the list on the phone's Spaces page: the board by column, the prompts several agents work on, the archive, each of which back leaves for the list, and the sheet that arranges the list and starts choosing rows.
func MobileSpacesViews(t *testing.T) {
	app, st := startSpaces(t, "Mac Studio", nil)
	app.Post(func() {
		list := append([]protocol.Workspace(nil), st.Workspaces.GetUntracked()...)
		for i := range list {
			switch list[i].ID {
			case "relay", "main":
				list[i].ArenaGroupID, list[i].ArenaPrompt = "arena-1", "Reconnect without losing a message"
			case "vite":
				list[i].Archived = true
			}
		}
		st.Workspaces.Set(list)
	})
	app.WaitForGone("id:ws-row-vite", 3*time.Second)
	fits(t, app, 390, "id:spaces-view-board", "id:spaces-view-compare", "id:spaces-view-archived")

	// 1. The board shows one column at a time.
	app.Press("id:spaces-view-board")
	app.WaitFor("id:spaces-board", 3*time.Second)
	app.Press("id:board-column-tab-" + string(protocol.BoardInProgress))
	app.WaitFor("id:spaces-board >> id:kanban-card-search", 3*time.Second)
	fits(t, app, 390, "id:board-project", "id:kanban-open-search", "id:kanban-advance-search")
	// The daemon does not know the projects set here and says so, over which back would only close the message.
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("spaces/board")
	app.Back()
	app.WaitFor("id:ws-row-fix", 3*time.Second)

	// 2. The attempts of one prompt stand together, and one opens its conversation.
	app.Press("id:spaces-view-compare")
	app.WaitFor("id:arena-group-arena-1 >> text:Reconnect without losing a message", 3*time.Second)
	app.WaitFor("id:arena-lane-relay", 3*time.Second)
	app.WaitFor("id:arena-lane-main", 3*time.Second)
	app.Settle()
	app.Screenshot("spaces/compare")

	// 3. The archive lists only what was put away.
	app.Press("id:spaces-view-archived")
	app.WaitFor("id:ws-row-vite", 3*time.Second)
	if app.Exists("id:ws-row-fix") {
		t.Fatal("the archive shows a workspace that is not archived")
	}
	app.Settle()
	app.Screenshot("spaces/archived")
	app.Back()
	app.WaitFor("id:ws-row-fix", 3*time.Second)

	// 4. The sheet arranges the list and starts choosing rows.
	app.Press("id:sidebar-options")
	app.WaitFor("id:spaces-arrange", 3*time.Second)
	app.Settle()
	app.Screenshot("spaces/arrange")
	app.ScrollIntoView("id:spaces-select")
	app.Press("id:spaces-select")
	app.WaitForGone("id:spaces-arrange", 3*time.Second)
	app.WaitFor("id:sidebar-selection-bar", 3*time.Second)
	app.Press("id:ws-row-fix")
	app.WaitFor("id:sidebar-selection-bar >> text:1 selected", 3*time.Second)
	fits(t, app, 390, "id:btn-selection-all", "id:btn-selection-archive", "id:btn-selection-clear")
	app.Back()
	app.WaitForGone("id:sidebar-selection-bar", 3*time.Second)
}

// MobileSettingsPages covers the phone's settings: the computers and their page, a group of sections, a choice that opens a page of check marks and takes effect, and the search, at the narrowest width.
func MobileSettingsPages(t *testing.T) {
	app, st := startSpaces(t, "Mac Studio", nil)
	app.Resize(320, 720)
	fixture.PressMobileTab(app, "tab-settings")
	var id string
	fixture.WaitState(t, app, 3*time.Second, func() bool { id = st.ActiveHostID.GetUntracked(); return id != "" })
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("settings/phone-narrow")

	// 1. The computer says how it is, and its page takes another name.
	fits(t, app, 320, "id:settings-host-"+id, "id:settings-add-computer", "id:settings-search-toggle")
	app.Press("id:settings-host-" + id)
	app.WaitFor("id:settings-host >> text:/Connected/", 3*time.Second)
	app.Settle()
	app.Screenshot("settings/phone-computer")
	app.Back()
	app.WaitFor("id:more-list", 3*time.Second)

	// 2. A choice opens what it can be, with a check mark on what it is.
	app.ScrollIntoView("id:settings-nav-appearance")
	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:settings-page-appearance", 3*time.Second)
	app.Settle()
	app.Screenshot("settings/phone-appearance")
	app.Press("id:settings-theme-select")
	app.WaitFor("id:settings-choice", 3*time.Second)
	app.Settle()
	app.Screenshot("settings/phone-choice")
	app.Press("id:settings-theme-select-2")
	app.WaitFor("id:settings-page-appearance", 3*time.Second)
	app.WaitFor("id:settings-theme-select >> text:Dark", 3*time.Second)
	// Two sizes have no name of their own, and each still opens its own page.
	app.Press("id:settings-row-appearance.code-size-choice")
	app.WaitFor("id:settings-choice >> text:12 pt", 3*time.Second)
	app.Back()
	app.WaitFor("id:settings-page-appearance", 3*time.Second)
	app.Back()

	// 3. The sections of a group are one page further.
	app.WaitFor("id:more-list", 3*time.Second)
	app.ScrollIntoView("id:settings-group-agents")
	app.Press("id:settings-group-agents")
	app.WaitFor("id:settings-group >> id:settings-nav-models", 3*time.Second)
	app.Settle()
	app.Screenshot("settings/phone-group")
	app.Press("id:settings-nav-models")
	app.WaitFor("id:settings-page-models >> id:settings-limits-turn-minutes", 3*time.Second)
	app.Settle()
	app.Screenshot("settings/phone-models")
	app.Back()
	app.WaitFor("id:settings-group", 3*time.Second)
	// A profile's skills are chosen together: a tap marks one and stays.
	app.Press("id:settings-nav-profiles")
	app.WaitFor("id:profile-skills", 5*time.Second)
	app.ScrollIntoView("id:profile-skills")
	app.Press("id:profile-skills")
	app.WaitFor("id:profile-skill-diff-review", 3*time.Second)
	app.ScrollIntoView("id:profile-skill-diff-review")
	app.Press("id:profile-skill-diff-review")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:profile-skill-diff-review").Props.Selected })
	app.Back()
	app.WaitFor("id:profile-skills >> text:1", 3*time.Second)
	app.Back()
	app.WaitFor("id:settings-group", 3*time.Second)
	app.Back()

	// 4. The search finds a single setting.
	app.WaitFor("id:settings-search-toggle", 3*time.Second)
	app.Press("id:settings-search-toggle")
	app.Type("id:settings-search", "cloudflare")
	app.WaitFor("id:settings-result-tunnels.cloudflared", 3*time.Second)
	app.Press("id:settings-result-tunnels.cloudflared")
	app.WaitFor("id:settings-page-tunnels", 3*time.Second)
}

// MobilePairingAnswers covers what the first pairing says when it does not work: a code the computer no longer takes is not kept, and an address where nothing answers can be tried again. A computer that is paired already keeps its pairing when it refuses a code, and asks for a new one once it has revoked the phone.
func MobilePairingAnswers(t *testing.T) {
	if !fixture.Headless() && !strings.HasPrefix(nsgotest.Target(), "ios") {
		t.Skip("requires a phone idiom with no preconfigured host")
	}
	host, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Close() })
	inv, err := host.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	owner := fixture.DialTestDaemon(t, host)
	if err := owner.RevokeInvitation(ctx, inv.Invitation.ID); err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Idiom(core.IdiomPhone), nsgotest.Size(390, 844), fixture.EnglishStorage(nil))
	app.WaitFor("id:campus-pair", 3*time.Second)
	app.Settle()
	app.Screenshot("pairing/first")

	// 1. A code that was taken back is refused, and its computer is not left behind.
	app.Press("id:campus-add-host")
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Type("id:add-host-url", inv.Link)
	app.Press("id:add-host-submit")
	app.WaitFor("id:settings-pair-refused", 10*time.Second)
	fixture.WaitState(t, app, 5*time.Second, func() bool { return len(st.Hosts.GetUntracked()) == 0 })
	app.Settle()
	app.Screenshot("pairing/refused")
	app.Press("id:settings-pair-link")

	// 2. Nothing listens at the address: the sheet says so and dials again when asked.
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Type("id:add-host-url", "ws://127.0.0.1:1/ws")
	app.Type("id:add-host-name", "Attic")
	app.Press("id:add-host-submit")
	app.WaitFor("id:settings-pair-unreached >> text:/Attic/", 15*time.Second)
	app.Settle()
	app.Screenshot("pairing/unreached")
	app.Press("id:settings-pair-retry")
	app.WaitFor("id:settings-pair-unreached", 15*time.Second)
	app.Back()
	app.WaitForGone("id:add-host-dialog", 3*time.Second)

	// 3. A used code leaves the pairing with its computer as it was.
	inv, err = host.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	add := func() {
		t.Helper()
		app.Post(func() { st.AddHostOpen.Set(true) })
		app.WaitFor("id:add-host-url", 3*time.Second)
		app.Type("id:add-host-url", inv.Link)
		app.Press("id:add-host-submit")
	}
	add()
	app.WaitForGone("id:add-host-dialog", 10*time.Second)
	paired := func() (token string) {
		for _, h := range st.Hosts.GetUntracked() {
			if h.ID == inv.Offer.ServerID {
				token = h.Token
			}
		}
		return token
	}
	token := paired()
	add()
	app.WaitFor("id:settings-pair-refused", 10*time.Second)
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ConnStatus.GetUntracked() == "connected" })
	if token == "" || paired() != token {
		t.Fatal("a used code replaced the pairing")
	}
	app.Back()
	app.WaitForGone("id:add-host-dialog", 3*time.Second)

	// 4. The computer revokes the phone, which only another pairing mends.
	var principal string
	fixture.WaitState(t, app, 3*time.Second, func() bool {
		principal = st.ServerInfo.GetUntracked().Access.PrincipalID
		return principal != ""
	})
	if err := owner.RevokePrincipal(ctx, principal); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:phone-pair-again", 10*time.Second)
	app.Settle()
	app.Screenshot("pairing/revoked")
}
