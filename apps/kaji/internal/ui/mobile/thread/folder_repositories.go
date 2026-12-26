package thread

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneRepository is the line under a page's header that names the repository the page is about and goes back to the others.
func phoneRepository(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.ActiveRepository() != "" }, Then: func(cx *core.Scope) core.Node {
		return phoneNotice{TestID: "folder-repository-chosen", Icon: lucide.FolderGit2, Tint: phone.ColorsOf(cx).Muted, Text: func() string { return app.RepositoryName(app.ActiveRepository()) }, ActionID: "folder-repositories-all", Action: reviewdata.Saying(cx, locales.FolderRepositoriesAll), Run: func() { app.ChooseRepository("") }}
	}}
}

func phoneRepositoryLimits(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.ActiveRepository() != "" }, Then: func(cx *core.Scope) core.Node {
		return phoneNotice{TestID: "git-repository-limits", Icon: lucide.Info, Tint: phone.ColorsOf(cx).Muted, Text: reviewdata.Saying(cx, locales.FolderRepositoryLimitsPhone), ActionID: "git-repository-open", Action: reviewdata.Saying(cx, locales.FolderRepositoryOpen), Run: func() { workspace.OpenRepositoryWorkspace(app) }}
	}}
}

// phoneRepositoriesOr is repositoriesOr for a phone's page.
func phoneRepositoriesOr(cx *core.Scope, app *state.AppState, kind state.PaneKind, page func(*core.Scope) core.Node) core.Node {
	return workspace.PerRepository(cx, app, func(cx *core.Scope) core.Node {
		return core.View{TestID: "pane-" + string(kind), Style: phone.Fill, Children: []core.Node{
			toolHeader(cx, app, kind, phone.IconButton{TestID: "folder-repositories-refresh", Icon: lucide.RefreshCw, Label: reviewdata.Saying(cx, locales.ExplorerRefresh), Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { workspace.SearchRepositories(app) }}),
			phone.OfflineBar(cx, app),
			phone.Column("folder-repositories", workspace.EachRepository(app, func(cx *core.Scope, id string, item func() protocol.FolderRepository) core.Node {
				colors := phone.ColorsOf(cx)
				return base.Button{TestID: id, LabelFunc: func() string { return workspace.RepositoryLabel(cx, app, item()) }, OnPress: func(core.PressEvent) { app.ChooseRepository(core.Untracked(cx, item).Path) }, Style: core.Style{Padding: core.Symmetric(9, phone.Inset), Gap: 2}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10}, Children: []core.Node{
						phone.Label(func() string { return app.RepositoryName(item().Path) }, phone.TypeName.Merge(phone.Grow), colors.Text, 1),
						phone.Label(func() string { return item().Status.Branch }, phone.TypeMeta.Merge(core.Style{MaxWidth: core.Pct(45), FlexShrink: core.NoShrink}), colors.Muted, 1),
					}},
					phone.Label(func() string { return workspace.RepositoryStanding(cx, item().Status) }, phone.TypeBody, colors.Muted, 1),
				}}
			}), workspace.RepositoriesIncomplete(cx, app, func(text func() string) core.Node {
				return phone.Label(text, phone.TypeMeta, phone.ColorsOf(cx).Muted, 0)
			})),
		}}
	}, page)
}
