//go:build !js

package mobile

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startMobileShellApp starts a daemon that lists a git project, then the app on a 390×844 phone unless extra says otherwise, and returns the app, a client of the daemon and the project's folder.
func startMobileShellApp(t *testing.T, extra ...nsgotest.Option) (*nsgotest.App, *client.Client, string) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	repo := filepath.Join(t.TempDir(), "mobile-share")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# mobile share\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, append([]nsgotest.Option{nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil)}, extra...)...)
	return app, cl, repo
}

// MobileShell covers the phone layout: it lands on Control with the tab bar; a permission is allowed on its card without leaving the page, and the tab says who waits while another one shows; the portrait opens Settings and back leaves them; a workspace covers the tab bar and back returns to the page it was opened from without stopping its session; and its diff stat opens Review as a page over the conversation.
func MobileShell(t *testing.T) {
	app, cl, repo := startMobileShellApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	demo := &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}
	create := func(title, prompt string) protocol.CreateWorkspaceResponse {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: title, InitialSession: demo, InitialPrompt: prompt})
		if err != nil || res.Session == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return res
	}
	pending := func(sessionID string) int { return len(fixture.SessionAttention(t, cl, sessionID).PendingPermissions) }

	// 1. The app lands on Control with the tab bar.
	app.WaitFor("id:control-room-surface", 5*time.Second)
	app.WaitFor("id:tabbar", 3*time.Second)
	fixture.TabSelected(t, app, "tab-control")

	// 2. A permission and a question wait there. From another tab a dot says that someone waits, and the count is in the tab's label. Allow answers on the card.
	build := create("fix-auth-401", "Run shell verification with permission")
	app.WaitUntil(10*time.Second, func() bool { return pending(build.Session.ID) == 1 })
	create("api-pagination", "Ask a question about storage")
	app.WaitFor("id:control-deck-next", 10*time.Second)
	fixture.PressMobileTab(app, "tab-team")
	app.WaitFor("id:tab-control-waits", 3*time.Second)
	if label := app.Find(fixture.MobileTabSelector("tab-control")).Props.Label; !strings.Contains(label, "2") {
		t.Fatalf("Control's tab is labelled %q, without the two who wait", label)
	}
	fixture.PressMobileTab(app, "tab-control")
	app.WaitForGone("id:tab-control-waits", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile/after-control")
	app.Advance(state.CardGuard)
	app.Press("id:control-room-surface >> id:request-allow")
	app.WaitUntil(8*time.Second, func() bool { return pending(build.Session.ID) == 0 })
	if !app.Exists("id:control-room-surface") || app.Exists("id:workspace-surface") {
		t.Fatal("allowing on the card left Control")
	}

	// 3. The portrait opens Settings over the page, and back closes them. Back closes a toast first, as it does any layer over the page.
	fixture.PressMobileTab(app, "tab-settings")
	fixture.TabSelected(t, app, "tab-settings")
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:control-room-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-control")

	// 4. A workspace covers the tab bar; back returns to the tab it was opened from and its session keeps running.
	hang := create("nightly-build", "Tail the build log and hang forever")
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, hang.Workspace.ID)
	app.Press("id:ws-row-" + hang.Workspace.ID)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	app.WaitFor("id:tabbar", 3*time.Second)
	fixture.TabSelected(t, app, "tab-spaces")
	fixture.SessionKeepsRunning(t, cl, hang.Session.ID, "back")

	// 5. With changes in the checkout the workspace shows its diff stat, which opens Review as a page over the conversation. Back from it is the chat, and then Spaces, where the workspace was opened.
	if _, err := cl.WaitForFinish(ctx, build.Session.ID, 15000); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# mobile share\n\nShare sheets from the phone.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RevealRow(app, build.Workspace.ID)
	app.Press("id:ws-row-" + build.Workspace.ID)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.WaitFor("id:thread-diff", 10*time.Second)
	app.Settle()
	app.Screenshot("mobile/after-ship")
	app.Press("id:thread-diff")
	app.WaitFor("id:phone-pane-diff", 5*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitForGone("id:phone-pane-diff", 3*time.Second)
	app.WaitFor("id:mobile-workspace-header", 3*time.Second)
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-spaces")
}

// MobileNewTask covers starting work on the phone: the compose key opens the workspace composer over Spaces, a dispatched task opens its workspace over the tab bar, and back returns to Spaces.
func MobileNewTask(t *testing.T) {
	app, cl, _ := startMobileShellApp(t)
	app.WaitFor("id:tabbar", 5*time.Second)
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.PressCompose(app)
	app.WaitFor("id:home-dispatch", 3*time.Second)
	fixture.TabSelected(t, app, "tab-spaces")
	if app.Exists("id:new-workspace-dialog") {
		t.Fatal("an existing project must open the task composer without a workspace dialog")
	}
	// The page can open before the daemon's provider list arrives, so wait for the demo provider among the recipients.
	app.WaitFor("id:compose-to-session-demo", 5*time.Second)
	app.Press("id:compose-to-session-demo")
	app.Type("id:home-dispatch-input", "Summarize the open work")
	app.WaitUntil(20*time.Second, func() bool { return app.Enabled("id:home-dispatch-send") })
	app.Press("id:home-dispatch-send")
	// The conversation opens with the host's answer, which takes over ten seconds on a loaded machine.
	app.WaitFor("id:mobile-workspace-header", 30*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-spaces")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("dispatched workspaces: %v %+v", err, list)
	}
}

// MobileControlRoom runs the phone's landing page: the deck asks one thing at a time and goes on to the next, an answer reaches the session and shows its outcome, a row opens its conversation, a swipe stops work, the filters and the search leave what they name, and choosing the tab again scrolls to the top.
func MobileControlRoom(t *testing.T) {
	app, host, repo := startMobileShellApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	app.WaitFor("id:control-room-surface", 6*time.Second)
	fixture.TabSelected(t, app, "tab-control")
	for _, id := range []string{"campus-floor", "campus-gpu", "studio-gpu", "studio-floor", "field-radio", "radio-city", "radio-beach"} {
		if app.Exists("id:" + id) {
			t.Fatalf("the phone still shows %s", id)
		}
	}
	// Nothing waits: whom to write to stands where the filters will.
	app.WaitFor("id:control-strip-provider-demo", 8*time.Second)
	if app.Exists("id:control-chips") {
		t.Fatal("a quiet page needs no filters")
	}
	ask := func(title, prompt string) protocol.CreateWorkspaceResponse {
		t.Helper()
		res, err := host.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: prompt})
		if err != nil || res.Session == nil {
			t.Fatalf("create workspace %s: %v", title, err)
		}
		return res
	}
	waits := func(r protocol.CreateWorkspaceResponse) int {
		a := fixture.SessionAttention(t, host, r.Session.ID)
		return len(a.PendingPermissions) + len(a.PendingQuestions)
	}
	row := func(r protocol.CreateWorkspaceResponse) string { return "workspace:" + r.Workspace.ID }
	const page = "id:control-room-surface >> id:"

	// 1. The oldest request shows alone, whole on the narrowest phone too, with who waits behind it.
	first := ask("fix-auth-401", "Run shell verification with permission")
	app.WaitUntil(10*time.Second, func() bool { return waits(first) == 1 })
	second := ask("fix-auth-403", "Run shell verification with permission")
	app.WaitUntil(10*time.Second, func() bool { return waits(second) == 1 })
	question := ask("storage-choice", "Ask a question about storage")
	app.WaitUntil(10*time.Second, func() bool { return waits(question) == 1 })
	card := func(r protocol.CreateWorkspaceResponse) string {
		return "id:control-card-permission:" + fixture.SessionAttention(t, host, r.Session.ID).PendingPermissions[0].ID
	}
	one, two := card(first), card(second)
	app.WaitFor(one, 8*time.Second)
	app.WaitFor("id:control-deck-next", 8*time.Second)
	if app.Exists(two) || app.Exists("id:control-row-"+row(first)) {
		t.Fatal("the deck shows more than one request, or a request is in the list too")
	}
	for _, size := range []core.Size{{Width: 320, Height: 640}, {Width: 390, Height: 844}} {
		app.Resize(size.Width, size.Height)
		app.Settle()
		app.Screenshot("control/needs-you-" + strconv.Itoa(int(size.Width)))
		for _, id := range []string{"home-host", "control-search", "open-settings", "control-chips-all", "control-chips-waiting", "request-deny", "request-allow", "control-deck-next"} {
			f := app.Find(page + id).WindowFrame()
			if f.Size.Width < 44 || f.Size.Height < 44 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > size.Width+1 {
				t.Fatalf("%s is clipped or too small for a finger at %v: %v", id, size, f)
			}
		}
	}

	// 2. The next request comes in its place. Its answer reaches the session, stays readable for a moment, and gives way to the one behind it.
	app.Press("id:control-deck-next")
	app.WaitFor(two, 3*time.Second)
	app.WaitForGone(one, 3*time.Second)
	app.Advance(time.Second)
	app.Press(two + " >> id:request-allow")
	app.WaitFor(two+" >> id:request-outcome", 3*time.Second)
	app.WaitUntil(8*time.Second, func() bool { return waits(second) == 0 })
	app.Advance(state.AnswerHold)
	app.WaitForGone(two, 5*time.Second)
	// A question whose choices need explaining opens its conversation, and back returns to its card.
	app.WaitFor(page+"request-open", 3*time.Second)
	app.Advance(time.Second)
	fixture.ExpireToasts(app)
	app.Press(page + "request-open")
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor(page+"request-open", 4*time.Second)
	app.Press("id:control-deck-next")
	app.WaitFor(one, 3*time.Second)
	app.Advance(time.Second)
	app.Press(one + " >> id:request-allow")
	app.WaitUntil(8*time.Second, func() bool { return waits(first) == 0 })
	app.Advance(state.AnswerHold)
	app.WaitForGone(one, 5*time.Second)

	// 3. A row opens its conversation, and back returns to the list.
	if _, err := host.WaitForFinish(ctx, first.Session.ID, 15000); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:control-row-"+row(first), 5*time.Second)
	// A finished run raises a toast, which would take the first back.
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("control/list")
	app.Press("id:control-row-" + row(first))
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:tab-bar", 4*time.Second)
	fixture.TabSelected(t, app, "tab-control")

	// 4. Work that goes on stops with a swipe on its row.
	third := ask("watch-logs", "hang forever")
	app.WaitFor("id:control-row-"+row(third), 10*time.Second)
	app.WaitUntil(10*time.Second, func() bool {
		return fixture.SessionAttention(t, host, third.Session.ID).Status == protocol.SessionStatusRunning
	})
	app.Advance(time.Second)
	app.SwipeAction("id:control-row-"+row(third), "control-stop-"+row(third))
	app.WaitUntil(10*time.Second, func() bool {
		return fixture.SessionAttention(t, host, third.Session.ID).Status != protocol.SessionStatusRunning
	})
	fixture.ExpireToasts(app)

	// 5. The search leaves the conversations it names, and back closes it.
	app.Press("id:control-search")
	app.WaitFor("id:control-search-field", 3*time.Second)
	app.Type("id:control-search-field", "watch")
	app.WaitForGone("id:control-row-"+row(first), 3*time.Second)
	app.WaitFor("id:control-row-"+row(third), 3*time.Second)
	app.Back()
	app.WaitForGone("id:control-search-field", 3*time.Second)
	app.WaitFor("id:control-row-"+row(first), 3*time.Second)

	// 6. Compose speaks to everyone.
	fixture.PressCompose(app)
	app.Press("id:compose-to-everyone")
	app.WaitFor("id:compose-meet", 3*time.Second)
	app.Type("id:home-dispatch-input", "Post a short ")
	app.Settle()
	app.Screenshot("control/broadcast")
	// The keyboard still composes the last word when Send is pressed.
	app.Compose("id:home-dispatch-input", "status")
	app.Press("id:home-dispatch-send")
	app.WaitForGone("id:home-dispatch-input", 5*time.Second)
	// It reaches the sessions at work. Their turns end before the test does, as the daemon writes a checkpoint into the project's folder when a turn starts and when it ends.
	app.WaitUntil(20*time.Second, func() bool {
		sessions, err := host.ListSessions(ctx, "", false)
		reached := false
		for _, a := range sessions {
			// The question of step 2 stays open.
			if a.Status == protocol.SessionStatusRunning && len(a.PendingQuestions) == 0 {
				return false
			}
			prompts, _ := host.ListTimelinePrompts(ctx, a.ID)
			reached = reached || strings.Contains(fmt.Sprintf("%+v", prompts), "Post a short status")
		}
		return err == nil && reached
	})

	// 7. A phone turned sideways keeps the same page. A desktop target's window that wide is not compact.
	if !fixture.Headless() {
		return
	}
	app.Resize(844, 390)
	app.WaitFor("id:control-room-surface", 3*time.Second)
	app.WaitFor("id:tab-bar", 3*time.Second)
	app.Settle()
	app.Screenshot("control/landscape")
	if app.Exists("id:campus-floor") {
		t.Fatal("a rotated phone mounted the desktop world")
	}
}

func StudioMobile(t *testing.T) {
	app, host, _ := startMobileShellApp(t)
	app.WaitFor("id:tabbar", 5*time.Second)
	fixture.PressMobileTab(app, "tab-team")
	app.WaitFor("id:team-orders", 8*time.Second)
	app.Press("id:team-orders")
	app.WaitFor("id:studio-terminal", 5*time.Second)
	if app.Exists("id:studio-gpu") || app.Exists("id:studio-floor") {
		t.Fatal("phone should not mount a 3D scene")
	}
	// The first order starts from the empty page, the next ones go on in the same workspace from the order before.
	app.WaitFor("id:studio-orders-empty", 6*time.Second)
	app.Screenshot("studio/terminal")
	app.Press("id:studio-new-order")
	for i, room := range []string{"product", "design", "engineering", "launch"} {
		if i == 0 {
			// Another department takes along what was typed.
			app.Type("id:home-dispatch-input", "Calendar "+room)
			// The demo team only works in the practice folder.
			app.Press("id:home-project")
			app.Press("id:studio-practice")
			app.WaitForGone("id:studio-practice", 3*time.Second)
			app.Press("id:compose-options")
			app.Press("id:studio-department")
			app.Press("id:studio-room-data")
			app.WaitForGone("id:studio-room-data", 3*time.Second)
		} else {
			app.Press("id:studio-compose")
			app.WaitFor("id:home-dispatch-input", 3*time.Second)
			app.Press("id:compose-options")
		}
		app.Press("id:studio-department")
		app.Press("id:studio-room-" + room)
		app.WaitForGone("id:studio-room-"+room, 3*time.Second)
		app.Back()
		app.WaitForGone("id:studio-order-form", 3*time.Second)
		if i > 0 {
			app.Type("id:home-dispatch-input", "Calendar "+room)
		} else if got := app.Find("id:home-dispatch-input").Text; got != "Calendar "+room {
			t.Fatalf("the brief after another department: %q", got)
		}
		app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:home-dispatch-send") })
		app.Press("id:home-dispatch-send")
		app.WaitFor("id:studio-accept", 18*time.Second)
		app.Press("id:studio-accept")
		app.WaitForGone("id:studio-accept", 5*time.Second)
	}
	app.WaitFor("id:studio-trophy", 5*time.Second)
	app.Advance(time.Second)
	app.Screenshot("studio/phone")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	items, err := host.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil || len(items) != 4 {
		t.Fatal("missing assignments on host", len(items), err)
	}
	for _, it := range items {
		if it.Status != protocol.BotItemClosed || it.WorkspaceID != items[0].WorkspaceID || it.Studio == nil {
			t.Fatal("phone did not advance same host workspace")
		}
	}
	app.Press("id:studio-compose")
	app.Press("id:compose-options")
	app.Press("id:studio-reset")
	app.WaitForGone("id:studio-reset", 3*time.Second)

	// Back leaves the options, then Compose for the order it was opened from, and the order for the list, which has all four.
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitForGone("id:studio-order-form", 3*time.Second)
	app.Back()
	app.WaitFor("id:studio-trophy", 3*time.Second)
	app.Press("id:studio-view-team")
	app.WaitFor("id:studio-npc-0", 3*time.Second)
	app.Back()
	app.WaitFor("id:studio-trophy", 3*time.Second)
	app.Back()
	app.WaitForGone("id:studio-order", 3*time.Second)
	for _, it := range items {
		app.WaitFor("id:studio-item-"+it.ID, 3*time.Second)
	}

	// The second client acts as the computer. Its changes must reach an already open list without a manual refresh, and are accepted on their row.
	next, err := host.StudioOrder(ctx, protocol.StudioOrder{BotID: items[0].BotID, Room: "product", Seats: 1, Brief: "Computer assignment"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:studio-item-"+next.ID, 5*time.Second)
	app.WaitFor("id:studio-accept-"+next.ID, 15*time.Second)
	app.Screenshot("studio/orders")
	app.Press("id:studio-accept-" + next.ID)
	app.WaitForGone("id:studio-accept-"+next.ID, 5*time.Second)

	// The operations open from Team, and back closes them a level at a time.
	app.Back()
	app.Press("id:team-operations")
	app.WaitFor("id:studio-ops-3", 6*time.Second)
	app.Press("id:studio-ops-3")
	app.WaitFor("id:studio-ops-save", 3*time.Second)
	app.Back()
	app.WaitFor("id:studio-ops-0", 3*time.Second)
	app.Back()
	app.WaitForGone("id:studio-ops-page", 3*time.Second)
	app.WaitFor("id:tab-bar", 3*time.Second)
	fixture.TabSelected(t, app, "tab-team")
}

// CampusPairing starts with no daemon URL or preselected host. The only
// workspace comes from the daemon the player pairs from the pairing page.
func CampusPairing(t *testing.T) {
	if !fixture.Headless() && !strings.HasPrefix(nsgotest.Target(), "ios") {
		t.Skip("requires a phone idiom with no preconfigured host")
	}
	host, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Close() })
	cl := fixture.DialTestDaemon(t, host)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Host assignment", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{SkipFirstRun: true})
	}, nsgotest.Idiom(core.IdiomPhone), nsgotest.Size(390, 844), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:campus-pair", 3*time.Second)
	if app.Exists("id:campus-gpu") || app.Exists("id:home-surface") {
		t.Fatal("unpaired phone was given a local workspace")
	}
	app.Press("id:campus-add-host")
	app.WaitFor("id:add-host-url", 3*time.Second)
	if app.Enabled("id:add-host-submit") || app.Exists("id:add-host-name") || app.Exists("id:tailnet-device") {
		t.Fatal("the empty form asks for more than a link")
	}
	app.Settle()
	app.Screenshot("pairing/add-computer")
	app.Type("id:add-host-url", "nonsense")
	app.Press("id:add-host-submit")
	app.WaitFor("id:add-host-error >> text:not a Kaji pairing link", 3*time.Second)
	app.Settle()
	app.Screenshot("pairing/add-computer-error")
	// A bare address has no name of its own.
	app.Clear("id:add-host-url")
	app.Type("id:add-host-url", host.WSURL())
	app.WaitForGone("id:add-host-error", 3*time.Second)
	app.Type("id:add-host-name", "Host computer")
	app.Press("id:add-host-submit")
	app.WaitFor("id:control-room-surface >> text:Host computer", 6*time.Second)
	fixture.TabSelected(t, app, "tab-control")
	if app.Exists("id:campus-floor") || app.Exists("id:campus-pair") {
		t.Fatal("pairing did not open the host's control room")
	}
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 8*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:workspace-surface", 4*time.Second)
}

// MobilePairAgain opens a phone whose computer was paired through the relay Kaji no longer has: the page says why nothing shows, and its bar pairs the computer again instead of dialing nowhere.
func MobilePairAgain(t *testing.T) {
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
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{SkipFirstRun: true})
	}, nsgotest.Idiom(core.IdiomPhone), nsgotest.Size(390, 844), nsgotest.Storage(map[string]string{
		"kaji.language":    `{"version":0,"value":"en"}`,
		"kaji.remoteHosts": `{"version":0,"value":"[{\"id\":\"office\",\"name\":\"Office\",\"url\":\"wss://relay.example.test/ws\",\"relayUrl\":\"wss://relay.example.test/ws\",\"pubKey\":\"k\"}]"}`,
	}))
	app.WaitFor("id:connect-office", 3*time.Second)
	app.Press("id:connect-office")
	app.WaitFor("id:phone-pair-again", 5*time.Second)
	if app.Exists("id:phone-reconnect") {
		t.Fatal("the bar offers to reconnect to a computer without an address")
	}
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:phone-unreached >> text:paired through a relay", 3*time.Second)
	app.Settle()
	app.Screenshot("pairing/pair-again")
	for _, tab := range []string{"tab-control", "tab-spaces", "tab-team"} {
		fixture.PressMobileTab(app, tab)
		app.WaitFor("id:phone-unreached", 3*time.Second)
		app.Settle()
		app.Screenshot("pairing/offline-" + tab)
	}
	app.Press("id:phone-pair-again")
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Type("id:add-host-url", inv.Link)
	if app.Exists("id:add-host-name") {
		t.Fatal("an invitation brings the computer's name")
	}
	app.Press("id:add-host-submit")
	app.WaitForGone("id:add-host-dialog", 5*time.Second)
	app.WaitForGone("id:phone-offline", 8*time.Second)
}
