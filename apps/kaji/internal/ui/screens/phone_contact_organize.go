package screens

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// boardColumns are the columns of the workspaces' board, in its order.
var boardColumns = []struct {
	status protocol.WorkspaceBoardStatus
	icon   phone.Icon
	name   func(*core.Scope) string
}{
	{protocol.BoardTodo, lucide.Circle, locales.BoardTodo},
	{protocol.BoardInProgress, lucide.Play, locales.BoardInProgress},
	{protocol.BoardInReview, lucide.GitPullRequest, locales.BoardInReview},
	{protocol.BoardDone, lucide.Check, locales.BoardDone},
}

// organize is how the workspace is filed: its column, its labels, its color and whether it notifies. Each row shows what is set and opens the choices.
func (c workContact) organize(cx *core.Scope) core.Node {
	app := c.app
	ws := func() protocol.Workspace { return c.row().Workspace }
	board, labels, color, mute := core.NewSignal(cx, false), core.NewSignal(cx, false), core.NewSignal(cx, false), core.NewSignal(cx, false)
	text := func(label func(*core.Scope) string) func() string { return func() string { return label(cx) } }
	row := func(id string, icon phone.Icon, name func(*core.Scope) string, value func() string, end core.Node, open *core.Signal[bool]) core.Node {
		return phone.ActionRow{TestID: id, Icon: icon, Text: text(name), Value: value, End: end, Push: true, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() {
			if open == labels && len(app.Labels.GetUntracked()) == 0 {
				app.LabelManagerOpen.Set(true) // the first one is made before any can be chosen
				return
			}
			open.Set(true)
		}}
	}
	colored := core.Show{When: func() bool { return ws().Color != "" }, Then: func(*core.Scope) core.Node {
		return phone.Swatch(func() core.Color { return theme.IdentityFill(ws().Color) })
	}}
	return core.Group{
		phone.Card(cx, "contact-organize", phone.Actions(cx,
			row("contact-board", lucide.SquareKanban, locales.WorkspaceStatusComment, func() string {
				for _, col := range boardColumns {
					if app.EffectiveBoardStatus(ws()) == col.status {
						return col.name(cx)
					}
				}
				return ""
			}, nil, board),
			row("contact-labels", lucide.Tag, locales.WorkspaceLabelsMenu, func() string { return c.labelNames() }, nil, labels),
			row("contact-color", lucide.Palette, locales.WorkspaceColor, nil, colored, color),
			row("contact-mute", lucide.BellOff, locales.WorkspaceMute, func() string {
				w := ws()
				switch {
				case !w.IsMuted(cx.Now()):
					return ""
				case w.MutedUntil != nil:
					return shellkit.MuteEndLabel(cx, *w.MutedUntil, time.Now())
				}
				return locales.MuteAlways(cx)
			}, nil, mute),
		)),
		c.boardSheet(cx, board), c.labelSheet(cx, labels), c.colorSheet(cx, color), c.muteSheet(cx, mute),
	}
}

// labelNames are the workspace's labels in the order of the user's list (tracked).
func (c workContact) labelNames() string {
	on := map[string]bool{}
	for _, id := range c.row().Workspace.LabelIDs {
		on[id] = true
	}
	var names []string
	for _, l := range c.app.Labels.Get() {
		if on[l.ID] {
			names = append(names, l.Name)
		}
	}
	return strings.Join(names, ", ")
}

func (c workContact) boardSheet(cx *core.Scope, open *core.Signal[bool]) core.Node {
	var rows []core.Node
	for _, col := range boardColumns {
		rows = append(rows, phone.ActionRow{TestID: "contact-board-" + string(col.status), Icon: col.icon, Text: func() string { return col.name(cx) }, Checked: func() bool { return c.app.EffectiveBoardStatus(c.row().Workspace) == col.status }, OnPress: func() {
			cx.PlayHaptic(core.HapticSelection)
			c.app.SetWorkspaceBoardStatus(c.workspace(cx).ID, col.status)
			open.Set(false)
		}})
	}
	return phone.Sheet{TestID: "contact-board-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: func() string { return locales.WorkspaceStatusComment(cx) }, Children: rows}
}

// labelSheet stays open while labels are put on and off, as a workspace has several.
func (c workContact) labelSheet(cx *core.Scope, open *core.Signal[bool]) core.Node {
	app := c.app
	return phone.Sheet{TestID: "contact-labels-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: func() string { return locales.WorkspaceLabelsMenu(cx) }, Children: []core.Node{
		core.Each(app.Labels.Get, func(l protocol.WorkspaceLabel) string { return l.ID }, func(cx *core.Scope, l func() protocol.WorkspaceLabel, _ func() int) core.Node {
			id := l().ID
			on := func() bool {
				for _, have := range c.row().Workspace.LabelIDs {
					if have == id {
						return true
					}
				}
				return false
			}
			return phone.ActionRow{TestID: "contact-label-" + id, Leading: phone.Swatch(func() core.Color { return theme.IdentityTint(l().Color, cx.Dark()) }), Text: func() string { return l().Name }, Checked: on, OnPress: func() {
				cx.PlayHaptic(core.HapticSelection)
				app.ToggleWorkspaceLabel(c.workspace(cx).ID, id, !core.Untracked(cx, on))
			}}
		}),
		phone.ActionRow{TestID: "contact-labels-manage", Icon: lucide.Pencil, Text: func() string { return locales.LabelsTitle(cx) }, Push: true, OnPress: func() {
			open.Set(false)
			app.LabelManagerOpen.Set(true)
		}},
	}}
}

func (c workContact) colorSheet(cx *core.Scope, open *core.Signal[bool]) core.Node {
	row := func(token string, label func(*core.Scope) string) core.Node {
		id, swatch := "none", core.Node(core.View{})
		if token != "" {
			id, swatch = token, phone.Swatch(func() core.Color { return theme.IdentityFill(token) })
		}
		return phone.ActionRow{TestID: "contact-color-" + id, Leading: swatch, Text: func() string { return label(cx) }, Checked: func() bool { return c.row().Workspace.Color == token }, OnPress: func() {
			cx.PlayHaptic(core.HapticSelection)
			c.app.SetWorkspaceColor(c.workspace(cx).ID, token)
			open.Set(false)
		}}
	}
	rows := []core.Node{row("", locales.WorkspaceColorNone)}
	for _, token := range protocol.ColorTokens {
		rows = append(rows, row(token, shellkit.ColorName(token)))
	}
	return phone.Sheet{TestID: "contact-color-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: func() string { return locales.WorkspaceColor(cx) }, Children: rows}
}

func (c workContact) muteSheet(cx *core.Scope, open *core.Signal[bool]) core.Node {
	set := func(muted bool, until *time.Time) {
		cx.PlayHaptic(core.HapticSelection)
		c.app.SetWorkspaceMute(c.workspace(cx).ID, muted, until)
		open.Set(false)
	}
	muted := func() bool { return c.row().Workspace.IsMuted(cx.Now()) }
	rows := []core.Node{core.Show{When: muted, Then: func(cx *core.Scope) core.Node {
		return phone.ActionRow{TestID: "contact-mute-off", Text: func() string { return locales.WorkspaceUnmute(cx) }, OnPress: func() { set(false, nil) }}
	}}}
	for _, p := range []struct {
		id   string
		name func(*core.Scope) string
	}{{state.MuteOneHour, locales.MuteOneHour}, {state.MuteTomorrow, locales.MuteTomorrow}, {state.MuteAlways, locales.MuteAlways}} {
		rows = append(rows, phone.ActionRow{TestID: "contact-mute-" + p.id, Text: func() string { return p.name(cx) }, Checked: func() bool { return p.id == state.MuteAlways && muted() && c.row().Workspace.MutedUntil == nil }, OnPress: func() {
			for _, preset := range state.MutePresets(time.Now()) {
				if preset.ID == p.id {
					set(true, preset.Until)
				}
			}
		}})
	}
	return phone.Sheet{TestID: "contact-mute-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: func() string { return locales.WorkspaceMute(cx) }, Children: rows}
}
