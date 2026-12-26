package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The strip belongs to the main panel. A split and the file explorer have their own controls.
func documentTabs(cx *core.Scope, app *state.AppState, c *workspace.SessionConversation) core.Node {
	colors := ui.ColorsOf(cx)
	tabs := []core.Node{
		sessionTabs(cx, app),
		// An active session already owns a tab. Keep the draft reachable when no session is selected.
		core.Show{When: func() bool { return app.SelectedSession() == nil }, Then: func(cx *core.Scope) core.Node {
			return documentTab(cx, app, state.PaneChat)
		}},
		core.Each(app.OpenToolPanes.Get, func(k state.PaneKind) string { return string(k) }, func(cx *core.Scope, item func() state.PaneKind, _ func() int) core.Node {
			return documentTab(cx, app, item())
		}),
	}
	return core.View{
		TestID:    "workspace-documents",
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinWidth: core.Pt(0), Height: core.Pt(36), FlexShrink: core.NoShrink, Padding: core.Symmetric(0, 5), Borders: core.Edges{Bottom: 1}, Gap: 3},
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
		Children: []core.Node{
			core.Scroll{Horizontal: true, Style: core.Style{MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2}, Children: tabs},
			}},
			newDocumentMenu(cx, app),
			core.View{Style: core.Style{FlexGrow: 1}},
			canvasButton(cx, app),
			core.Show{When: func() bool { return app.ActivePane.Get() == state.PaneChat && app.SelectedSession() != nil }, Then: func(cx *core.Scope) core.Node {
				rewind := func() {
					if row, ok := lastPromptRow(c.Timeline.GetUntracked()); ok {
						app.RewindTargetRow.Set(&row)
					}
				}
				return chatHeader(cx, app, c.Conv, rewind, c.View.Get)
			}},
		},
	}
}

func documentLabel(cx *core.Scope, app *state.AppState, k state.PaneKind) func() string {
	if k == state.PaneGit {
		return func() string {
			if st := app.CheckoutStatus.Get(); st != nil && st.PullRequest != nil {
				return workspace.ChangeRequestRef(st.PullRequest.Forge, st.PullRequest.Number)
			}
			return workspace.ChangeRequestAbbrev(app)
		}
	}
	_, label := shellkit.PaneMeta(cx, k)
	return label
}

func documentTab(cx *core.Scope, app *state.AppState, k state.PaneKind) core.Node {
	colors := ui.ColorsOf(cx)
	label := documentLabel(cx, app, k)
	icon, _ := shellkit.PaneMeta(cx, k)
	active := func() bool { return app.ActivePane.Get() == k }
	body := motion.Button{
		TestID: "tab-" + string(k), Selected: active, LabelFunc: label,
		Tooltip: theme.Textf(shortcuts.Tooltip(cx, app, "pane."+string(k)), 12, ui.Regular, colors.Text),
		OnPress: func(core.PressEvent) { app.OpenPane(k) },
		Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(3, 6), Gap: 4},
		StyleFunc: func() core.Style {
			if active() {
				return core.Style{Color: colors.Text()}
			}
			return core.Style{Color: colors.Muted()}
		},
		Children: []core.Node{motion.Crest(icon, 23, active), core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12.5}}},
	}
	children := []core.Node{ui.ContextMenu{Trigger: body, Children: splitItems(cx, app)}}
	if k != state.PaneChat {
		children = append(children, motion.IconButton{TestID: "tab-close-" + string(k), Icon: lucide.X, Size: 18,
			LabelFunc: func() string { return locales.PaneCloseTab(cx) + " " + label() },
			OnPress:   func() { app.Shell.CloseToolPane(k) }})
	}
	return tabFrame(cx, active, children...)
}

func tabFrame(cx *core.Scope, active func() bool, children ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	ref := &core.Ref{}
	selected := core.NewMemo(cx, active)
	cx.Effect(func() {
		if selected.Get() {
			cx.Post(func() {
				if selected.GetUntracked() {
					ref.Reveal(core.RevealOptions{})
				}
			})
		}
	})
	return core.View{Ref: ref, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(35), Padding: core.Edges{Right: 3, Top: 2}, Borders: core.Edges{Bottom: 2}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			if selected.Get() {
				return core.Style{Background: colors.Now().Selection, CornerRadius: 14, BorderColors: core.EdgeColors{Bottom: colors.Accent()}}
			}
			return core.Style{BorderColors: core.EdgeColors{Bottom: core.Transparent}}
		}, Children: children}
}

func newDocumentMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	items := []core.Node{motion.MenuItem{
		TestID: "btn-new-session", TextFunc: func() string { return locales.SessionNew(cx) }, Icon: lucide.MessageSquare,
		OnSelect: func() { open.Set(false); app.StartNewSessionDraft(); app.OpenPane(state.PaneChat) },
	}}
	items = append(items, core.Show{When: func() bool { return app.ActivePane.Get() != state.PaneChat }, Then: func(cx *core.Scope) core.Node {
		return motion.MenuItem{TestID: "ws-more-pane-chat", TextFunc: func() string { return locales.PaneChat(cx) }, Icon: lucide.MessageSquare, Shortcut: app.Shell.ShortcutCombo("pane.chat"), OnSelect: func() { open.Set(false); app.OpenPane(state.PaneChat) }}
	}})
	for _, k := range []state.PaneKind{state.PaneDesign, state.PaneDiff, state.PaneGit, state.PaneEditor, state.PaneTerminal, state.PaneBrowser, state.PaneScripts} {
		if k == state.PaneEditor {
			items = append(items, ui.MenuSeparator{})
		}
		icon, _ := shellkit.PaneMeta(cx, k)
		items = append(items, motion.MenuItem{
			TestID: "ws-more-pane-" + string(k), TextFunc: documentLabel(cx, app, k), Icon: icon,
			Shortcut: app.Shell.ShortcutCombo("pane." + string(k)), Checked: func() bool { return app.ActivePane.Get() == k },
			OnSelect: func() { open.Set(false); app.OpenPane(k) },
		})
	}
	items = append(items, core.Show{When: app.RepositoryPaneAvailable, Then: func(cx *core.Scope) core.Node {
		icon, label := shellkit.PaneMeta(cx, state.PaneRepository)
		return motion.MenuItem{TestID: "ws-more-pane-repository", TextFunc: label, Icon: icon, Shortcut: app.Shell.ShortcutCombo("pane.repository"), Checked: func() bool { return app.ActivePane.Get() == state.PaneRepository }, OnSelect: func() { open.Set(false); app.OpenPane(state.PaneRepository) }}
	}})
	items = append(items, core.Show{When: app.DeployPaneAvailable, Then: func(cx *core.Scope) core.Node {
		icon, label := shellkit.PaneMeta(cx, state.PaneDeploy)
		return motion.MenuItem{TestID: "ws-more-pane-deploy", TextFunc: label, Icon: icon, Shortcut: app.Shell.ShortcutCombo("pane.deploy"), Checked: func() bool { return app.ActivePane.Get() == state.PaneDeploy }, OnSelect: func() { open.Set(false); app.OpenPane(state.PaneDeploy) }}
	}})
	return motion.Menu{TestID: "ws-new-tab", Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
		LabelFunc: func() string { return locales.PaneNewTab(cx) }, Face: headerMenuFace(cx, "ws-new-tab-icon", lucide.Plus, nil, open.Get), Children: items}
}

func sessionTabs(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	workspaceSessions := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot {
		wsID := app.SelectedWorkspaceID.Get()
		// Only fold chats reachable in the current navigator. Independent
		// sessions and the active child's tab keep their menus and shortcuts.
		family := app.Shell.TaskFamily.Get()
		selected := app.SelectedSessionID.Get()
		folded := make(map[string]bool)
		for _, group := range [][]state.TaskEntry{family.Working, family.Completed} {
			for _, entry := range group {
				if entry.TranscriptID == "" && entry.SessionID != selected {
					folded[entry.SessionID] = true
				}
			}
		}
		var out []protocol.SessionSnapshot
		for _, a := range app.Sessions.Get() {
			if folded[a.ID] {
				continue
			}
			// Painters in their lead's own workspace are many. The canvas and their lead list them.
			if lead := a.Labels[protocol.LabelCanvas]; lead != "" && lead != a.ID && a.ID != selected {
				if l := app.Session(lead); l != nil && l.WorkspaceID == wsID {
					continue
				}
			}
			// Side chats open beside their parent and are listed under it, not as tabs.
			if a.WorkspaceID == wsID && !a.Archived && a.SideChatOf == "" {
				out = append(out, a)
			}
		}
		return out
	}, nil)

	return core.EachFunc(workspaceSessions.Get, func(a protocol.SessionSnapshot) string { return a.ID }, workspace.EqualSessionSnapshot,
		func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
			selected := func() bool { return app.SelectedSessionID.Get() == item().ID }
			dotCol := func() core.Color {
				return theme.StateBucketDot(protocol.SessionStateBucket(item()), cx.Dark(), ui.ColorsOf(cx).Faint())
			}
			active := func() bool { return app.ActivePane.Get() == state.PaneChat && selected() }
			pill := motion.Button{Selected: active,
				TestID:    "session-tab-" + item().ID,
				LabelFunc: func() string { return item().Title },
				OnPress:   func(core.PressEvent) { app.SelectSession(item().ID); app.OpenPane(state.PaneChat) },
				Style: core.Style{
					Direction:  core.Row,
					MaxWidth:   core.Pt(210),
					AlignItems: core.AlignCenter,
					Gap:        6,
					Padding:    core.Symmetric(4, 10),
				},
				StyleFunc: func() core.Style {
					if active() {
						return core.Style{Color: colors.Text()}
					}
					return core.Style{Color: colors.Muted()}
				},
				Children: []core.Node{
					core.View{
						Style:     core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
						StyleFunc: func() core.Style { return core.Style{Background: dotCol()} },
					},
					core.Text{
						ContentFunc: func() string { return item().Title },
						MaxLines:    1,
						Style:       core.Style{FontSize: 12, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pt(180)},
					},
					sessionMutedGlyph(cx, item),
					core.Show{
						When: func() bool { return len(app.SessionPRRefsFor(item().ID)) > 0 },
						Then: func(cx *core.Scope) core.Node { return sessionPRBadge(cx, app, item().ID) },
					},
				},
			}
			menu := ui.ContextMenu{
				Trigger: pill,
				Children: []core.Node{
					sessionMenuItems(cx, app, func() string { return item().ID }, func(action string) string { return "session-tab-" + action + "-" + item().ID }),
					ui.MenuSeparator{},
					openInSplitItem(cx, app, "session-tab-split-"+item().ID, func() string { return item().ID }),
					sessionMuteMenu(cx, app, item),
					core.Show{
						When: func() bool { return !selected() },
						Then: func(cx *core.Scope) core.Node {
							return motion.MenuItem{
								TestID:   "session-tab-reference-" + item().ID,
								Icon:     lucide.AtSign,
								TextFunc: func() string { return locales.ComposerReferenceSession(cx) },
								OnSelect: func() { app.AttachSessionRef(item().ID) },
							}
						},
					},
				},
			}
			menu.Children = append(menu.Children, ui.MenuSeparator{})
			menu.Children = append(menu.Children, splitItems(cx, app)...)
			return tabFrame(cx, active, menu)
		})
}
