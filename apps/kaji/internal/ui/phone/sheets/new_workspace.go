package sheets

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// NewWorkspaceForm is what the new workspace dialog and its phone sheet share.
type NewWorkspaceForm struct {
	Path, Title, Branch, Prompt *core.Signal[string]
	Worktree                    func() bool
	SetWorktree                 func(bool)
	Launches, Providers         func() []ui.Option[string]
	Launch, Provider            func() string
	SetLaunch, SetProvider      func(string)
	Submit                      func()
}

// NewWorkspaceSheet is newWorkspaceDialog on a phone.
func NewWorkspaceSheet(cx *core.Scope, app *state.AppState, f NewWorkspaceForm) core.Node {
	return phone.Sheet{TestID: "new-workspace-dialog", Open: app.NewWorkspaceOpen.Get, OnClose: func() { app.NewWorkspaceOpen.Set(false) }, Title: func() string { return locales.NewWorkspace(cx) }, Children: []core.Node{
		sheetPath{App: app, TestID: "new-ws-path", Label: func() string { return locales.ProjectsPath(cx) }, Value: f.Path},
		sheetPart(phone.Field{TestID: "new-ws-title", Value: f.Title.Get, OnChange: f.Title.Set, Placeholder: func() string { return locales.NewWsTitlePlaceholder(cx) }}),
		phone.OrderSwitch{TestID: "new-ws-worktree-switch", Icon: lucide.GitBranchPlus, Text: func() string { return locales.PhoneNewBranch(cx) }, On: f.Worktree, OnChange: f.SetWorktree},
		core.Show{When: f.Worktree, Then: func(cx *core.Scope) core.Node {
			return sheetPart(phone.Field{TestID: "new-ws-branch", Exact: true, Value: f.Branch.Get, OnChange: f.Branch.Set, Placeholder: func() string { return locales.NewWsBranchPlaceholder(cx) }})
		}},
		phone.Hairline(cx, phone.LabelEdge),
		sheetPick{TestID: "new-ws-launch", Icon: lucide.Play, Text: func() string { return locales.NewWsLaunch(cx) }, Options: f.Launches, Value: f.Launch, OnChange: f.SetLaunch},
		core.Show{When: func() bool { return f.Launch() == formdata.LaunchChat }, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				phone.Hairline(cx, phone.LabelEdge),
				sheetPick{TestID: "new-ws-provider", Icon: lucide.Bot, Text: func() string { return locales.ComposerProvider(cx) }, Options: f.Providers, Value: f.Provider, OnChange: f.SetProvider},
				sheetPart(phone.Field{TestID: "new-ws-prompt", Multiline: true, Value: f.Prompt.Get, OnChange: f.Prompt.Set, Placeholder: func() string { return locales.NewWsInitialPrompt(cx) }}),
			}
		}},
		sheetEnd(phone.Button{TestID: "new-ws-submit", Kind: phone.Primary, Text: func() string { return locales.ActionCreate(cx) }, Busy: app.CreatingWorkspace, Disabled: func() bool { return strings.TrimSpace(f.Path.Get()) == "" || !phone.Online(app) }, OnPress: f.Submit,
			LabelFunc: func() string {
				if c := app.WorkspaceCreation.Get(); c != nil {
					return formdata.WorkspaceCreationLabel(cx, c)
				}
				return locales.ActionCreate(cx)
			}}),
	}}
}
