package pages

import (
	"cmp"
	"strconv"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	prefsui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneBoardCount is how many cards of the current board are not done (tracked).
func PhoneBoardCount(app *state.AppState) int {
	n := 0
	for _, s := range []protocol.WorkspaceBoardStatus{protocol.BoardTodo, protocol.BoardInProgress, protocol.BoardInReview} {
		n += len(app.Boards.ColumnCards(s))
	}
	return n
}

// PhoneBoards is the board of the Spaces page: the current project's board, one column at a time.
func PhoneBoards(cx *core.Scope, app *state.AppState) core.Node {
	motion.Look.Provide(cx, settingsLook(app))
	boards := app.Boards
	columns := screens.FleetBoardColumns(cx)
	// Workspaces started for a card show as that card.
	started := core.NewMemoFunc(cx, func() map[string]bool {
		out := map[string]bool{}
		if bd, ok := boards.Current(); ok {
			for _, c := range boards.Cards(bd.ID) {
				out[c.ID] = true
			}
		}
		return out
	}, nil)
	items := func(status protocol.WorkspaceBoardStatus) []protocol.Workspace {
		var out []protocol.Workspace
		for _, w := range app.Workspaces.Get() {
			if !w.Archived && !started.Get()[w.BoardCardID] && app.EffectiveBoardStatus(w) == status {
				out = append(out, w)
			}
		}
		return out
	}
	views := make([]core.Node, len(columns))
	for i, c := range columns {
		var prev, next protocol.WorkspaceBoardStatus
		if i > 0 {
			prev = columns[i-1].Status
		}
		if i < len(columns)-1 {
			next = columns[i+1].Status
		}
		views[i] = core.Show{When: func() bool { return boards.Column.Get() == c.Status }, Then: func(cx *core.Scope) core.Node {
			return settingsBoardColumn(cx, app, c, func() []protocol.Workspace { return items(c.Status) }, prev, next)
		}}
	}
	return phone.Column("spaces-board", core.View{Style: core.Style{Gap: 12, Padding: core.Edges{Top: 8}}, Children: []core.Node{phone.Pad(12,
		screens.FleetBoardHeader(cx, app),
		phone.TabStrip(cx, "board-column-tabs", func() []ui.Option[string] {
			out := make([]ui.Option[string], len(columns))
			for i, c := range columns {
				out[i] = ui.Option[string]{Value: string(c.Status), Label: c.Label(), TestID: "board-column-tab-" + string(c.Status)}
			}
			return out
		}, func() string { return string(boards.Column.Get()) }, func(v string) { boards.Column.Set(protocol.WorkspaceBoardStatus(v)) }),
	), dragdrop.Area{Children: views}}})
}

// settingsBoardColumn is one column of the board: what adds a card to the first one, its cards, then the workspaces no card started.
func settingsBoardColumn(cx *core.Scope, app *state.AppState, c screens.FleetBoardColumn, items func() []protocol.Workspace, prev, next protocol.WorkspaceBoardStatus) core.Node {
	adding := core.NewSignal(cx, false)
	return core.View{TestID: "kanban-col-" + string(c.Status), Style: core.Style{Gap: 12}, Children: []core.Node{
		core.Show{When: func() bool { _, ok := app.Boards.Current(); return ok && c.Status == protocol.BoardTodo }, Then: func(cx *core.Scope) core.Node {
			return core.Show{When: adding.Get, Then: func(cx *core.Scope) core.Node {
				return phone.Pad(0, screens.BoardCardForm(cx, app, protocol.BoardCard{}, func(card protocol.BoardCard) {
					app.Boards.AddCard(card)
					adding.Set(false)
				}, func() { adding.Set(false) }))
			}, Else: func(cx *core.Scope) core.Node {
				return phone.Card(cx, "", phone.ActionRow{TestID: "board-add-card", Icon: lucide.Plus, Text: func() string { return locales.BoardAddCard(cx) }, OnPress: func() { adding.Set(true) }})
			}}
		}},
		core.EachFunc(func() []protocol.BoardCard { return app.Boards.ColumnCards(c.Status) }, func(card protocol.BoardCard) string { return card.ID }, screens.EqualBoardCard, func(cx *core.Scope, item func() protocol.BoardCard, _ func() int) core.Node {
			return phone.Pad(0, screens.BoardCardView(cx, app, item, prev, next))
		}),
		core.Show{When: func() bool { return len(items()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return settingsCard(cx, core.EachFunc(items, func(w protocol.Workspace) string { return w.ID }, screens.EqualWorkspace, func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
				return settingsBoardWorkspace(cx, app, item, prev, next)
			}))
		}},
	}}
}

// settingsBoardWorkspace is a workspace on the board, which opens its conversation, and the arrows that move it to the column on either side.
func settingsBoardWorkspace(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, prev, next protocol.WorkspaceBoardStatus) core.Node {
	colors := phone.ColorsOf(cx)
	id := item().ID
	kids := []core.Node{prefsui.SettingsPress(cx, "kanban-open-"+id, func() string { return item().Title }, core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(58), JustifyContent: core.JustifyCenter, Gap: 1, Padding: core.Edges{Top: 8, Left: phone.Inset, Right: 4, Bottom: 8}}, func() { app.SelectWorkspace(id) },
		phone.Label(func() string { return item().Title }, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Medium}), colors.Text, 2),
		core.Show{When: func() bool { return item().Comment != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string { return item().Comment }, phone.TypeBody, colors.Muted, 2)
		}},
		phone.Label(func() string { return cmp.Or(item().Branch, string(item().Kind)) }, phone.TypeMono.Merge(core.Style{LineHeight: 18}), colors.Faint, 1),
	)}
	if prev != "" {
		kids = append(kids, phone.IconButton{TestID: "kanban-back-" + id, Icon: lucide.ChevronLeft, Label: func() string { return locales.BoardCardMoveLeft(cx) }, OnPress: func() { app.SetWorkspaceBoardStatus(id, prev) }})
	}
	if next != "" {
		kids = append(kids, phone.IconButton{TestID: "kanban-advance-" + id, Icon: lucide.ChevronRight, Label: func() string { return locales.BoardCardMoveRight(cx) }, OnPress: func() { app.SetWorkspaceBoardStatus(id, next) }})
	}
	return core.View{TestID: "kanban-card-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: kids}
}

// settingsArenas are the prompts that several sessions work on side by side, each with its workspaces, newest first (tracked).
func settingsArenas(app *state.AppState) []screens.ArenaGroupView {
	var out []screens.ArenaGroupView
	at := map[string]int{}
	for _, w := range app.Workspaces.Get() {
		if w.Archived || w.ArenaGroupID == "" {
			continue
		}
		i, ok := at[w.ArenaGroupID]
		if !ok {
			i = len(out)
			at[w.ArenaGroupID] = i
			out = append(out, screens.ArenaGroupView{GroupID: w.ArenaGroupID, Prompt: w.ArenaPrompt})
		}
		out[i].Lanes = append(out[i].Lanes, w)
	}
	return out
}

// PhoneArenaCount is how many prompts are being compared (tracked).
func PhoneArenaCount(app *state.AppState) int { return len(settingsArenas(app)) }

// PhoneArenas compares what several sessions made of one prompt: each attempt opens its conversation, and one of them is kept.
func PhoneArenas(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	launch := func() { app.ArenaLauncherOpen.Set(true) }
	groups := core.NewMemoFunc(cx, func() []screens.ArenaGroupView { return settingsArenas(app) }, nil)
	return core.Show{When: func() bool { return len(groups.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return phone.Column("spaces-arenas",
			core.View{Style: core.Style{Height: core.Pt(8)}},
			phone.Card(cx, "", phone.ActionRow{TestID: "spaces-arena-new", Icon: lucide.Plus, Text: func() string { return locales.FleetLaunchArena(cx) }, OnPress: launch}),
			core.EachFunc(groups.Get, func(g screens.ArenaGroupView) string { return g.GroupID }, screens.EqualArenaGroupView, func(cx *core.Scope, group func() screens.ArenaGroupView, _ func() int) core.Node {
				return core.View{TestID: "arena-group-" + group().GroupID, Children: []core.Node{
					core.Text{Role: core.RoleHeader, ContentFunc: func() string { return cmp.Or(group().Prompt, locales.PhSpaceCompare(cx)) }, MaxLines: 3, Style: phone.TypeBody.Merge(core.Style{FontWeight: ui.Medium, Margin: core.Edges{Top: 20, Bottom: 8}, Padding: core.Symmetric(0, 2*phone.Inset)}), StyleFunc: theme.Colored(colors.Text)},
					phone.Card(cx, "", core.EachFunc(func() []protocol.Workspace { return group().Lanes }, func(w protocol.Workspace) string { return w.ID }, screens.EqualWorkspace, func(cx *core.Scope, lane func() protocol.Workspace, _ func() int) core.Node {
						return settingsArenaLane(cx, app, lane)
					})),
				}}
			}),
		)
	}, Else: func(cx *core.Scope) core.Node {
		return phone.Column("spaces-arenas", phone.EmptyList(cx, lucide.GitFork, func() string { return locales.PhSpaceNoCompare(cx) },
			phone.Button{TestID: "spaces-arena-new", Icon: lucide.Plus, Text: func() string { return locales.FleetLaunchArena(cx) }, OnPress: launch}))
	}}
}

// settingsArenaLane is one attempt: its name, its branch and its line counts, beside the action that keeps it and archives the others.
func settingsArenaLane(cx *core.Scope, app *state.AppState, lane func() protocol.Workspace) core.Node {
	colors := phone.ColorsOf(cx)
	id := lane().ID
	count := func(sign string, of func(*protocol.CheckoutStatus) int, tint func() core.Color) core.Node {
		n := func() int {
			if st := lane().CheckoutStatus; st != nil {
				return of(st)
			}
			return 0
		}
		return core.Show{When: func() bool { return n() > 0 }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string { return sign + strconv.Itoa(n()) }, phone.TypeMono.Merge(core.Style{LineHeight: 18}), tint, 1)
		}}
	}
	return core.View{TestID: "arena-lane-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 8}}, Children: []core.Node{
		prefsui.SettingsPress(cx, "arena-open-"+id, func() string { return lane().Title }, core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(58), JustifyContent: core.JustifyCenter, Gap: 1, Padding: core.Edges{Top: 8, Left: phone.Inset, Right: 8, Bottom: 8}}, func() { app.SelectWorkspace(id) },
			phone.Label(func() string { return lane().Title }, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Medium}), colors.Text, 1),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7}, Children: []core.Node{
				phone.Label(func() string { return lane().Branch }, phone.TypeMono.Merge(core.Style{LineHeight: 18, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Faint, 1),
				count("+", func(st *protocol.CheckoutStatus) int { return st.Additions }, colors.AddText),
				count("−", func(st *protocol.CheckoutStatus) int { return st.Deletions }, colors.DelText),
			}},
			core.Show{When: func() bool { text, _ := screens.ArenaCheckBadge(cx, lane().ArenaCheck); return text != "" }, Then: func(cx *core.Scope) core.Node {
				return phone.Label(func() string { text, _ := screens.ArenaCheckBadge(cx, lane().ArenaCheck); return text }, phone.TypeMeta, func() core.Color {
					switch _, v := screens.ArenaCheckBadge(cx, lane().ArenaCheck); v {
					case ui.BadgeSuccess:
						return colors.AddText()
					case ui.BadgeDanger:
						return colors.DelText()
					}
					return colors.Faint()
				}, 1)
			}},
		),
		phone.TextAction(cx, "arena-adopt-"+id, func() string { return locales.PhSpaceKeep(cx) }, func() { app.AdoptArenaWinner(id, true) }),
	}}
}
