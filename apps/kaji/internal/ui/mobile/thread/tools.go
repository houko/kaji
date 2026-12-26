package thread

import (
	"path"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/design"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhonePane is a tool of the selected workspace as a page over its conversation, with what the workspace asks at its foot while it is on top.
func PhonePane(cx *core.Scope, app *state.AppState, kind state.PaneKind) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		return ofWorkspace(cx, app, func(cx *core.Scope) core.Node {
			return core.View{TestID: "phone-pane-" + string(kind), Style: phone.Fill, Children: []core.Node{
				core.Func(func(cx *core.Scope) core.Node { return phoneTool(cx, app, kind) }),
				core.Show{When: func() bool {
					top := app.Shell.PhoneTop()
					return top.Page == state.PhonePane && top.ID == string(kind) && phoneOffers(app)
				}, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 8, Left: phone.DeckInset, Right: phone.DeckInset, Bottom: 8}, FlexShrink: core.NoShrink}, Children: []core.Node{phone.Requests(cx, app, phone.InDock, nil, func(req state.ControlRequest) {
						if req.Kind == state.ControlAccept {
							app.Shell.OpenStudioOrder(req.Mission.ID)
							return
						}
						app.ActivePane.Set(state.PaneChat)
					})}}
				}},
			}}
		})
	})
}

func phoneTool(cx *core.Scope, app *state.AppState, kind state.PaneKind) core.Node {
	switch kind {
	case state.PaneDiff:
		return phoneRepositoriesOr(cx, app, kind, func(cx *core.Scope) core.Node { return newPhoneChanges(cx, app).render(cx) })
	// A window that narrows with the repository view open shows the commits instead.
	case state.PaneGit, state.PaneRepository:
		return phoneRepositoriesOr(cx, app, state.PaneGit, func(cx *core.Scope) core.Node { return phoneGitPage(cx, app) })
	case state.PaneTerminal:
		return phoneTerminalPage(cx, app)
	case state.PaneEditor:
		return phoneFilesPage(cx, app)
	case state.PaneBrowser:
		return phoneBrowserPage(cx, app)
	case state.PaneScripts:
		return phoneScriptsPage(cx, app)
	case state.PaneDeploy:
		return core.View{TestID: "pane-deploy-phone", Style: phone.Fill, Children: []core.Node{toolHeader(cx, app, kind), phone.OfflineBar(cx, app), workspace.DeployPane(cx, app)}}
	case state.PaneCanvas:
		return core.View{TestID: "pane-canvas-phone", Style: phone.Fill, Children: []core.Node{toolHeader(cx, app, kind), phone.OfflineBar(cx, app), workspace.CanvasPane(cx, app)}}
	}
	return core.View{TestID: "pane-design", Style: phone.Fill, Children: []core.Node{toolHeader(cx, app, state.PaneDesign), phone.OfflineBar(cx, app), core.View{Style: phone.Fill.Merge(core.Style{Padding: core.Edges{Bottom: 8}}), Children: []core.Node{design.Pane(cx, app)}}}}
}

// toolTitle names the tool kind, as the contact's page does.
func toolTitle(cx *core.Scope, kind state.PaneKind) func() string {
	switch kind {
	case state.PaneGit:
		return func() string { return locales.PhWorkCommits(cx) }
	case state.PaneEditor:
		return func() string { return locales.PaneFiles(cx) }
	}
	_, title := shellkit.PaneMeta(cx, kind)
	return title
}

// toolDetail is whose tool it is, under its name.
func toolDetail(app *state.AppState) func() string {
	return func() string { return phone.RowWork(threadRow(app)) }
}

// toolHeader is the header of the tool kind.
func toolHeader(cx *core.Scope, app *state.AppState, kind state.PaneKind, trailing ...core.Node) core.Node {
	return phone.PushHeader{Title: toolTitle(cx, kind), Detail: toolDetail(app), Lined: true, Back: phone.Back(cx, app),
		Trailing: core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: trailing}}
}

// PhoneThreadDetail is a page the conversation or one of its tools opens, with ShellUIState.OpenPhoneDetail(state.PhoneThreadDetail, id). Every id it knows has its case here.
func PhoneThreadDetail(cx *core.Scope, app *state.AppState, id string) core.Node {
	kind, arg, _ := strings.Cut(id, ":")
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		return ofWorkspace(cx, app, func(cx *core.Scope) core.Node {
			switch kind {
			case "output":
				return outputPage(cx, app, arg)
			case "rules":
				return rulesPage(cx, app, arg)
			case "commit":
				return commitPage(cx, app, arg)
			}
			return imagePage(cx, app, arg)
		})
	})
}

// imagePage is a picture of a message, which a pinch makes larger.
func imagePage(cx *core.Scope, app *state.AppState, file string) core.Node {
	name, height := path.Base(file), core.NewSignal(cx, core.Points(0))
	return core.View{TestID: "thread-image-page", Style: phone.Fill, Children: []core.Node{
		phone.PushHeader{Title: func() string { return name }, Back: phone.Back(cx, app)},
		core.Scroll{Behavior: phone.Typing, TestID: "thread-image-zoom", Style: phone.Fill, OnLayout: func(b core.Bounds) { height.Set(b.Size.Height) }, MinZoomScale: 1, MaxZoomScale: 5, Children: []core.Node{
			core.View{StyleFunc: func() core.Style { return core.Style{Height: core.Pt(height.Get())} }, Children: []core.Node{
				workspace.HostImage(cx, app, protocol.SessionAttachment{Type: "image", Name: name, Path: file}, core.Style{Width: core.Pct(100), Height: core.Pct(100)}, core.Contain),
			}},
		}},
	}}
}
