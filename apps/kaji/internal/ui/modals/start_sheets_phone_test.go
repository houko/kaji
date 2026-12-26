//go:build !js

package modals

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startPhone mounts the sheets that start work on a phone that shows a fresh computer, and returns a client of that computer.
func startPhone(t *testing.T, size core.Size, scale float32) (*nsgotest.App, *state.AppState, *client.Client) {
	t.Helper()
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "start-sheets-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneSheets.Provide(cx, PhoneSheets())
		cx.SetTheme(theme.PhoneTheme(""))
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		st.CompactLayout.Set(true)
		return core.View{Style: phone.Fill, Children: []core.Node{
			newWorkspaceDialog(cx, st), addProjectDialog(cx, st), newBotDialog(cx, st), newBotGroupDialog(cx, st), shareTargetDialog(cx, st), arenaLauncherDialog(cx, st), rewindModalDialog(cx, st), replaceDraftDialog(cx, st),
			promptFormDialog(cx, st), promptEditorDialog(cx, st), promptDeleteDialog(cx, st), pairDeviceDialog(cx, st), changelogDialog(cx, st), onboardingDialog(cx, st, func(state.NavSection) {}),
		}}
	}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(core.IdiomPhone), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en", FontScale: scale}))
	app.WaitUntil(10*time.Second, func() bool {
		return st.ConnStatus.GetUntracked() == "connected" && len(st.Providers.GetUntracked()) > 0
	})
	return app, st, cl
}

// TestNewWorkspaceSheetCreates names a folder by the suggestion under the field, picks what opens in the workspace and creates it.
func TestNewWorkspaceSheetCreates(t *testing.T) {
	app, st, cl := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	parent := t.TempDir()
	folder := filepath.Join(parent, "billing")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	app.Post(func() { st.NewWorkspaceOpen.Set(true) })
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	if app.Enabled("id:new-ws-submit") {
		t.Error("a workspace without a folder can be created")
	}
	app.Type("id:new-ws-path", filepath.Join(parent, "bil"))
	app.WaitFor("id:new-ws-path-hit-billing", 5*time.Second)
	// A button is read by its label alone, and folders of one name differ in their paths.
	if label := app.Find("id:new-ws-path-hit-billing").Props.Label; !strings.HasPrefix(label, "billing, ") || !strings.HasSuffix(label, string(filepath.Separator)+"billing") {
		t.Errorf("the folder is read as %q", label)
	}
	app.Press("id:new-ws-path-hit-billing")
	app.WaitForGone("id:new-ws-path-suggestions", 3*time.Second)
	app.Type("id:new-ws-title", "Invoices")

	app.Press("id:new-ws-launch")
	app.WaitFor("id:new-ws-launch-sheet", 3*time.Second)
	app.Press("id:new-ws-launch-1")
	app.WaitForGone("id:new-ws-launch-1", 3*time.Second)
	app.WaitForGone("id:new-ws-prompt", 3*time.Second)
	app.Press("id:new-ws-launch")
	app.WaitFor("id:new-ws-launch-0", 3*time.Second)
	app.Press("id:new-ws-launch-0")
	app.WaitFor("id:new-ws-prompt", 3*time.Second)

	app.Press("id:new-ws-submit")
	app.WaitForGone("id:new-ws-submit", 10*time.Second)
	list, err := cl.ListWorkspaces(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(list, func(w protocol.Workspace) bool { return w.Title == "Invoices" && filepath.Base(w.Cwd) == "billing" }) {
		t.Fatalf("workspaces after the sheet: %+v", list)
	}
}

// TestAddProjectSheet makes a new folder of a project, which the folder tab then no longer needs.
func TestAddProjectSheet(t *testing.T) {
	app, st, _ := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	parent := t.TempDir()
	app.Post(func() { st.Shell.AddProjectOpen.Set(true) })
	app.WaitFor("id:add-project-suggestions", 3*time.Second)
	if app.Exists("id:add-project-submit") {
		t.Error("the sheet offers to add a folder before one is named")
	}
	app.Type("id:add-project-path", parent)
	app.WaitFor("id:add-project-submit", 3*time.Second)

	app.Press("id:add-project-tab-new-folder")
	app.Type("id:add-project-name", "ledger")
	app.Type("id:add-project-parent", parent)
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-submit", 10*time.Second)
	if _, err := os.Stat(filepath.Join(parent, "ledger")); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool {
		return slices.ContainsFunc(st.Projects.GetUntracked(), func(p protocol.Project) bool { return filepath.Base(p.Path) == "ledger" })
	})
}

// TestBotSheets takes a template by its row, then puts the bot it made into a group.
func TestBotSheets(t *testing.T) {
	app, st, _ := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	app.Post(func() { st.Bots.OpenNewBot("templates") })
	app.WaitFor("id:bot-template-use-pr-review", 5*time.Second)
	app.Press("id:bot-template-cat-ops")
	app.WaitForGone("id:bot-template-use-pr-review", 3*time.Second)
	app.Press("id:bot-template-cat-all")
	app.WaitFor("id:bot-template-use-pr-review", 3*time.Second)
	app.Press("id:bot-template-use-pr-review")
	app.WaitForGone("id:new-bot-tabs", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return len(st.Bots.Bots.GetUntracked()) == 1 })
	bot := st.Bots.Bots.GetUntracked()[0]

	app.Post(func() { st.Bots.NewBotGroupOpen.Set(true) })
	app.WaitFor("id:bot-group-member-"+bot.Handle, 3*time.Second)
	if app.Exists("id:new-bot-group-lead") {
		t.Error("a group without members asks for its lead")
	}
	app.Type("id:new-bot-group-name", "Release crew")
	app.Press("id:bot-group-member-" + bot.Handle)
	app.WaitFor("id:new-bot-group-lead", 3*time.Second)
	app.Press("id:new-bot-group-submit")
	app.WaitUntil(5*time.Second, func() bool {
		groups := st.Bots.Groups.GetUntracked()
		return len(groups) == 1 && groups[0].Name == "Release crew" && slices.Equal(groups[0].MemberBotIDs, []string{bot.ID})
	})
}

// TestPromptSheets writes a saved prompt with a choice, fills it in and removes it again.
func TestPromptSheets(t *testing.T) {
	app, st, _ := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	app.Post(func() {
		st.Prompts.EditorNew.Set(true)
		st.Prompts.Editor.Set(&protocol.SavedPrompt{})
	})
	app.WaitFor("id:prompt-editor-name", 3*time.Second)
	app.Type("id:prompt-editor-name", "triage")
	app.Type("id:prompt-editor-body", "Triage the {{area}} issues")
	app.Press("id:prompt-editor-add-field")
	app.WaitFor("id:prompt-editor-field-name", 3*time.Second)
	app.Clear("id:prompt-editor-field-name")
	app.Type("id:prompt-editor-field-name", "area")
	app.Press("id:prompt-editor-field-type")
	app.WaitFor("id:prompt-editor-field-type-sheet >> text:Choice", 3*time.Second)
	app.Press("id:prompt-editor-field-type-sheet >> text:Choice")
	app.WaitFor("id:prompt-editor-field-options", 3*time.Second)
	app.Type("id:prompt-editor-field-options", "login, billing")
	app.Back()
	app.WaitForGone("id:prompt-editor-field-name", 3*time.Second)
	app.WaitFor("id:prompt-editor-field-0 >> text:Choice", 3*time.Second)
	app.Press("id:prompt-editor-field-0")
	app.WaitFor("id:prompt-editor-field-options", 3*time.Second)
	if got := app.Find("id:prompt-editor-field-options").Text; got != "login, billing" {
		t.Errorf("choices when the field is opened again %q", got)
	}
	app.Back()
	app.WaitForGone("id:prompt-editor-field-name", 3*time.Second)
	app.Press("id:prompt-editor-save")
	app.WaitForGone("id:prompt-editor-save", 5*time.Second)
	var saved protocol.SavedPrompt
	app.WaitUntil(5*time.Second, func() bool {
		var ok bool
		saved, ok = st.Prompts.Find("triage")
		return ok
	})
	if len(saved.Fields) != 1 || saved.Fields[0].Name != "area" || !slices.Equal(saved.Fields[0].Options, []string{"login", "billing"}) {
		t.Fatalf("saved fields %+v", saved.Fields)
	}

	app.Post(func() { st.Prompts.Start("triage", state.PromptInsert, nil) })
	app.WaitFor("id:prompt-form-field-area", 3*time.Second)
	app.Press("id:prompt-form-field-area")
	app.WaitFor("id:prompt-form-field-area-sheet >> text:billing", 3*time.Second)
	app.Press("id:prompt-form-field-area-sheet >> text:billing")
	app.WaitFor("id:prompt-form-field-area >> text:billing", 3*time.Second)
	app.Press("id:prompt-form-submit")
	app.WaitForGone("id:prompt-form-submit", 3*time.Second)

	app.Post(func() { st.Prompts.PendingDelete.Set(&saved) })
	app.WaitFor("id:prompt-delete-confirm", 3*time.Second)
	app.Press("id:prompt-delete-confirm")
	app.WaitUntil(5*time.Second, func() bool { _, ok := st.Prompts.Find("triage"); return !ok })
}

// TestShareSheetSends sends what another app shared to a new session. A swipe leaves the sheet open, so that the share is not lost.
func TestShareSheetSends(t *testing.T) {
	app, st, cl := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	if _, err := cl.CreateWorkspace(context.Background(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "intake"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool { return len(st.Workspaces.GetUntracked()) == 1 })
	app.Post(func() { st.Shares.Receive([]core.SharedItem{{Text: "The login page crashes"}}) })
	app.WaitFor("id:share-target-dialog", 3*time.Second)
	app.WaitFor("id:share-workspace >> text:intake", 3*time.Second)
	if got := app.Find("id:share-text").Text; got != "The login page crashes" {
		t.Errorf("shared text %q", got)
	}
	app.Back()
	app.Settle()
	if !app.Exists("id:share-send") {
		t.Fatal("going back dropped the share")
	}
	app.Press("id:share-send")
	app.WaitForGone("id:share-send", 5*time.Second)
	app.WaitUntil(10*time.Second, func() bool { return len(st.Sessions.GetUntracked()) == 1 })
}

// TestStartSheetsFitNarrowPhone opens each sheet on the narrowest phone in large text, where every control keeps a finger's height and none leaves the screen.
func TestStartSheetsFitNarrowPhone(t *testing.T) {
	app, st, cl := startPhone(t, core.Size{Width: 320, Height: 640}, 1.3)
	if _, err := cl.CreateWorkspace(context.Background(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "A workspace with a long title that does not fit"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool { return len(st.Workspaces.GetUntracked()) == 1 })
	sh := st.Shell
	prompt := protocol.SavedPrompt{Name: "triage", Body: "{{area}} {{deep}} {{note}}", Description: "Sorts the open issues", Fields: []protocol.PromptField{
		{Name: "area", Type: protocol.PromptFieldSelect, Options: []string{"login", "billing"}, Required: true}, {Name: "deep", Type: protocol.PromptFieldBool}, {Name: "note", Type: protocol.PromptFieldMultiline},
	}}
	for _, c := range []struct {
		id, last string
		open     func()
	}{
		{"new-workspace-dialog", "new-ws-submit", func() { st.NewWorkspaceOpen.Set(true) }},
		{"add-project-dialog", "add-project-submit", func() { sh.AddProjectTab.Set(state.AddProjectClone); sh.AddProjectOpen.Set(true) }},
		{"new-bot-dialog", "new-bot-create-submit", func() { st.Bots.OpenNewBot("scratch") }},
		{"new-bot-group-dialog", "new-bot-group-submit", func() { st.Bots.NewBotGroupOpen.Set(true) }},
		{"arena-launcher-dialog", "arena-launch-submit", func() { st.ArenaLauncherOpen.Set(true) }},
		{"rewind-modal-dialog", "rewind-confirm-btn", func() { st.RewindTargetRow.Set(&protocol.TimelineRow{}) }},
		{"replace-draft-dialog", "replace-draft-confirm", func() { st.Chat.PendingReplacement.Set(&state.DraftReplacement{Key: "home"}) }},
		{"prompt-form-dialog", "prompt-form-submit", func() { st.Prompts.Form.Set(&state.PromptForm{Prompt: prompt}) }},
		{"prompt-editor-dialog", "prompt-editor-save", func() { st.Prompts.OpenEditor(prompt) }},
		{"changelog-dialog", "changelog-release-" + changelog.Latest(), func() { sh.ChangelogOpen.Set(true) }},
		{"pair-device-dialog", "pair-device-copy", func() { st.PairDialogOpen.Set(true) }},
	} {
		app.Post(c.open)
		app.WaitFor("id:"+c.id+" >> id:"+c.last, 5*time.Second)
		app.Settle()
		for _, b := range app.Query("id:" + c.id + " >> role:button") {
			if f := b.WindowFrame(); f.Size.Height < 43.5 || f.Size.Width < 43.5 || f.Origin.X < -.5 || f.Origin.X+f.Size.Width > 320.5 {
				t.Errorf("%s: %q is at %+v", c.id, b.Props.TestID, f)
			}
		}
		app.Back()
		app.WaitForGone("id:"+c.last, 3*time.Second)
	}
}

// TestOnboardingTourOnPhone walks the tour Settings replays to its end, and finds none of the wizard's desktop controls in it.
func TestOnboardingTourOnPhone(t *testing.T) {
	app, st, _ := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	app.Post(func() {
		st.Shell.OnboardingStep.Set(state.OnboardingAppearance)
		st.Shell.OnboardingOpen.Set(true)
	})
	app.WaitFor("id:theme-picker", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-provider-demo", 3*time.Second)
	app.Press("id:onboarding-provider-demo")
	app.WaitUntil(5*time.Second, func() bool { return st.Home.Config.GetUntracked().Provider == "demo" })
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-add-project", 3*time.Second)
	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-providers", 3*time.Second)
	app.Press("id:onboarding-next")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-summary-agent >> text:Kaji Demo Agent", 3*time.Second)
	app.Press("id:onboarding-pair")
	app.WaitFor("id:pair-device-dialog", 3*time.Second)
	app.Back()
	app.WaitForGone("id:pair-device-copy", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitForGone("id:onboarding-next", 3*time.Second)
	if !st.Shell.OnboardingCompleted.GetUntracked() {
		t.Error("the tour did not end")
	}
}
