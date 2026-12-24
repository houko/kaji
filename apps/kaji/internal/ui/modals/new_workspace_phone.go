package modals

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// newWorkspaceForm is what the new workspace dialog and its phone sheet share.
type newWorkspaceForm struct {
	path, title, branch, prompt *core.Signal[string]
	worktree                    func() bool
	setWorktree                 func(bool)
	launches, providers         func() []ui.Option[string]
	launch, provider            func() string
	setLaunch, setProvider      func(string)
	submit                      func()
}

// newWorkspaceSheet is newWorkspaceDialog on a phone.
func newWorkspaceSheet(cx *core.Scope, app *state.AppState, f newWorkspaceForm) core.Node {
	return phone.Sheet{TestID: "new-workspace-dialog", Open: app.NewWorkspaceOpen.Get, OnClose: func() { app.NewWorkspaceOpen.Set(false) }, Title: func() string { return locales.NewWorkspace(cx) }, Children: []core.Node{
		sheetPath{App: app, TestID: "new-ws-path", Label: func() string { return locales.ProjectsPath(cx) }, Value: f.path},
		sheetPart(phone.Field{TestID: "new-ws-title", Value: f.title.Get, OnChange: f.title.Set, Placeholder: func() string { return locales.NewWsTitlePlaceholder(cx) }}),
		phone.OrderSwitch{TestID: "new-ws-worktree-switch", Icon: lucide.GitBranchPlus, Text: func() string { return locales.PhoneNewBranch(cx) }, On: f.worktree, OnChange: f.setWorktree},
		core.Show{When: f.worktree, Then: func(cx *core.Scope) core.Node {
			return sheetPart(phone.Field{TestID: "new-ws-branch", Exact: true, Value: f.branch.Get, OnChange: f.branch.Set, Placeholder: func() string { return locales.NewWsBranchPlaceholder(cx) }})
		}},
		phone.Hairline(cx, phone.LabelEdge),
		sheetPick{TestID: "new-ws-launch", Icon: lucide.Play, Text: func() string { return locales.NewWsLaunch(cx) }, Options: f.launches, Value: f.launch, OnChange: f.setLaunch},
		core.Show{When: func() bool { return f.launch() == launchChat }, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				phone.Hairline(cx, phone.LabelEdge),
				sheetPick{TestID: "new-ws-provider", Icon: lucide.Bot, Text: func() string { return locales.ComposerProvider(cx) }, Options: f.providers, Value: f.provider, OnChange: f.setProvider},
				sheetPart(phone.Field{TestID: "new-ws-prompt", Multiline: true, Value: f.prompt.Get, OnChange: f.prompt.Set, Placeholder: func() string { return locales.NewWsInitialPrompt(cx) }}),
			}
		}},
		sheetEnd(phone.Button{TestID: "new-ws-submit", Kind: phone.Primary, Text: func() string { return locales.ActionCreate(cx) }, Busy: app.CreatingWorkspace, Disabled: func() bool { return strings.TrimSpace(f.path.Get()) == "" || !phone.Online(app) }, OnPress: f.submit,
			LabelFunc: func() string {
				if c := app.WorkspaceCreation.Get(); c != nil {
					return workspaceCreationLabel(cx, c)
				}
				return locales.ActionCreate(cx)
			}}),
	}}
}
