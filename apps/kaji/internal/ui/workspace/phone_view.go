package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func always() bool { return true }

// PhoneView is the page of the selected workspace: its conversation. Its tools are pages over it (PhonePane), which AppState.OpenPane opens.
func PhoneView(cx *core.Scope, app *state.AppState) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		conv := chat.NewConversationState(cx)
		conversation := newAgentConversation(cx, app, app.SelectedAgentID.Get, conv)
		// The page stays under the tools it opens, which carry the slot while they show.
		shown := func() bool { return app.Shell.PhoneTop().Page == state.PhoneThread }
		return ofWorkspace(cx, app, func(cx *core.Scope) core.Node {
			return core.View{TestID: "workspace-surface", Style: phone.Fill, Children: []core.Node{
				mobileHeader(cx, app),
				statusBar(cx, app),
				chatPane(cx, app, always, conversation),
				ComposerDock(cx, app, conv, always, shown, app.Ship.ShownOnPhone),
				sideChatSheet(cx, app),
				filesSheet(cx, app),
			}}
		})
	})
}

// PhonePane is the page of one of the selected workspace's tools, with what waits on the user at its foot.
func PhonePane(cx *core.Scope, app *state.AppState, kind state.PaneKind) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		// The tool's own controls fold away under its title.
		controls := core.NewSignal(cx, false)
		radioSheet.Provide(cx, always)
		toolDetails.Provide(cx, controls.Get)
		shown := func() bool { return app.Shell.PhoneTop().ID == string(kind) }
		_, title := shellkit.PaneMeta(cx, kind)
		var fold core.Node
		switch kind {
		case state.PaneDiff, state.PaneGit, state.PaneTerminal, state.PaneEditor:
			fold = base.Button{TestID: "radio-instrument", LabelFunc: title, Expanded: controls.Get, OnPress: func(core.PressEvent) { controls.Update(func(was bool) bool { return !was }) },
				Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: mobilePressed(cx), Children: []core.Node{ui.IconOf(func() *core.SVG {
					if controls.Get() {
						return lucide.ChevronUp()
					}
					return lucide.SlidersHorizontal()
				}, 20, colors.Muted)}}
		}
		return ofWorkspace(cx, app, func(cx *core.Scope) core.Node {
			return core.View{TestID: "phone-pane-" + string(kind), Style: phone.Fill, Children: []core.Node{
				phone.PushHeader{Title: title, Detail: func() string {
					if ws := app.SelectedWorkspace(); ws != nil {
						return ws.Title
					}
					return ""
				}, Lined: true, Trailing: fold, Back: phone.Back(cx, app)},
				core.View{Style: phone.Fill, Children: []core.Node{toolPane(cx, app, kind, always)}},
				core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.Edges{Top: 6, Right: 12, Left: 12}, FlexShrink: core.NoShrink}, Children: []core.Node{AttentionSlot(cx, app)}}
				}},
			}}
		})
	})
}

// ofWorkspace is page once the host has sent the selected workspace, and a way back until then.
func ofWorkspace(cx *core.Scope, app *state.AppState, page func(*core.Scope) core.Node) core.Node {
	return core.Show{When: func() bool { return app.SelectedWorkspace() != nil }, Then: page, Else: func(cx *core.Scope) core.Node {
		return phone.PageHeader(cx, func() string { return locales.NavSpaces(cx) }, phone.Back(cx, app), nil)
	}}
}

// PhoneThreadDetail is a page of the conversation's own, opened with ShellUIState.OpenPhoneDetail(state.PhoneThreadDetail, id). Every id it knows has its case here.
func PhoneThreadDetail(cx *core.Scope, app *state.AppState, _ string) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		return phone.PageHeader(cx, func() string { return "" }, phone.Back(cx, app), nil)
	})
}
