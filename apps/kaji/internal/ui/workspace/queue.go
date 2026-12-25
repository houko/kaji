package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type queuedDrag struct{ key, id string }

func queueRow(cx *core.Scope, app *state.AppState, sessionID func() string, queued func() []protocol.QueuedMessage, item func() protocol.QueuedMessage, index func() int) core.Node {
	owner := sessionID()
	key := app.Chat.SessionDraftKey(owner)
	disabled := func() bool {
		a := app.Session(owner)
		if a == nil || owner != sessionID() || key != app.Chat.SessionDraftKey(owner) {
			return true
		}
		_, _, _, moved := protocol.SessionMovedTo(*a)
		return moved || app.QueueMoving(owner)
	}
	colors := ui.ColorsOf(cx)
	expanded := core.NewSignal(cx, false)
	over := core.NewSignal(cx, false)
	text := func() string {
		msg := item()
		parts := []string{}
		if msg.Text != "" {
			parts = append(parts, msg.Text)
		}
		for _, att := range msg.Attachments {
			parts = append(parts, att.Name)
		}
		return strings.Join(parts, " · ")
	}
	return dragdrop.Target{
		Accept: func(data any) bool {
			from, ok := data.(queuedDrag)
			return ok && from.key == key && from.id != item().ID && !disabled()
		},
		OnEnter: func(dragdrop.Event) { over.Set(true) },
		OnLeave: func(dragdrop.Event) { over.Set(false) },
		OnDrop: func(e dragdrop.Event) {
			over.Set(false)
			if from, ok := e.Data.(queuedDrag); ok && from.key == key && !disabled() {
				app.MoveQueuedMessage(owner, from.id, item().ID)
			}
		},
		View: core.View{
			TestID: "queue-row-" + item().ID,
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, CornerRadius: 6},
			StyleFunc: func() core.Style {
				if over.Get() {
					return core.Style{Background: ui.Alpha(colors.Accent(), 0.14)}
				}
				return core.Style{}
			},
			Children: []core.Node{
				core.Show{When: func() bool { return len(queued()) > 1 }, Then: func(cx *core.Scope) core.Node {
					open := core.NewSignal(cx, false)
					move := func(id string, icon func() *core.SVG, label func(*core.Scope) string, to func() int) core.Node {
						return motion.MenuItem{TestID: "queue-" + id, Icon: icon, TextFunc: func() string { return label(cx) },
							Disabled: func() bool { return disabled() || to() < 0 || to() >= len(queued()) || to() == index() },
							OnSelect: func() {
								open.Set(false)
								rows, i := queued(), to()
								if !disabled() && i >= 0 && i < len(rows) {
									app.MoveQueuedMessage(owner, item().ID, rows[i].ID)
								}
							},
						}
					}
					return dragdrop.Source{
						Data: func() any { return queuedDrag{key, item().ID} },
						View: core.View{
							TestID: "queue-grip-" + item().ID, LabelFunc: text, Disabled: disabled,
							Children: []core.Node{motion.Menu{
								TestID: "queue-order-" + item().ID,
								Open:   open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v && !disabled()) },
								LabelFunc: func() string { return locales.QueueOrder(cx) + " " + strconv.Itoa(index()+1) },
								Placement: core.PlaceTop, Align: core.AlignStart,
								Face: motion.MenuFace{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Height: core.Pt(26), MinWidth: core.Pt(30), CornerRadius: 5, Gap: 2}, Children: []core.Node{
									theme.Icon(lucide.GripVertical, 13, colors.Muted), theme.Textf(func() string { return strconv.Itoa(index() + 1) }, 11, ui.Medium, colors.Muted),
								}},
								Children: []core.Node{
									move("first", lucide.ArrowUpToLine, locales.QueueFirst, func() int { return 0 }),
									move("up", lucide.ArrowUp, locales.QueueUp, func() int { return index() - 1 }),
									move("down", lucide.ArrowDown, locales.QueueDown, func() int { return index() + 1 }),
									move("last", lucide.ArrowDownToLine, locales.QueueLast, func() int { return len(queued()) - 1 }),
								},
							}},
						},
					}
				}},
				motion.Button{
					TestID: "queue-preview-" + item().ID, Expanded: expanded.Get,
					LabelFunc: func() string {
						label := locales.QueueExpand(cx)
						if expanded.Get() {
							label = locales.QueueCollapse(cx)
						}
						return label + " · " + text()
					},
					Style:   core.Style{MinWidth: core.Pt(0), FlexGrow: 1, FlexShrink: core.Shrink(1), Padding: core.Symmetric(5, 4), CornerRadius: 5},
					OnPress: func(core.PressEvent) { expanded.Set(!expanded.GetUntracked()) },
					Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
						lines := 1
						if expanded.Get() {
							lines = 0
						}
						return core.Text{TestID: "queue-text-" + item().ID, ContentFunc: text, MaxLines: lines, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }}
					})},
				},
				queueActions(cx, app, owner, item, disabled),
			},
		},
	}
}

func queueActions(cx *core.Scope, app *state.AppState, owner string, item func() protocol.QueuedMessage, disabled func() bool) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 4, FlexShrink: core.NoShrink},
		Children: []core.Node{
			motion.Action{
				TestID: "queue-edit", Disabled: disabled,
				TextFunc: func() string { return locales.QueueEdit(cx) },
				Icon:     lucide.Pencil,
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress: func() {
					if !disabled() {
						app.EditQueuedMessage(owner, item())
					}
				},
			},
			motion.Action{
				TestID: "queue-promote", Disabled: disabled,
				TextFunc: func() string {
					if a := app.Session(owner); a != nil && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || a.ActiveTurnID != "") {
						return locales.QueueStopAndSend(cx)
					}
					return locales.QueueSendNow(cx)
				},
				Variant: ui.ButtonOutline,
				Size:    ui.SizeSmall,
				OnPress: func() {
					if !disabled() {
						app.SendQueuedMessageNow(owner, item().ID)
					}
				},
			},
			motion.IconButton{
				Icon:   lucide.X,
				Size:   22,
				TestID: "queue-withdraw", Disabled: disabled, LabelFunc: func() string { return locales.QueueRemoveMessage(cx) },
				OnPress: func() {
					if !disabled() {
						app.RemoveQueuedMessage(owner, item())
					}
				},
			},
		},
	}
}
