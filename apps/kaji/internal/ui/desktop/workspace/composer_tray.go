package workspace

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The tray's drawers, beside the tracks' panels (trackTasks and the others).
const (
	trayOutbox = "outbox"
	trayQueue  = "queue"
	trayLater  = "later"
	trayGoal   = "goal"
	trayLoop   = "loop"
)

// composerTray is the one row of chips above the composer for what goes on without waiting on the user: the messages waiting for their host, the session's queue, the messages waiting for their time, its goal, its loops, its tracks, its shipping and the checkout's changes. A chip counts its items and opens its drawer above the row, one at a time; the diff chip opens the Diff pane.
func composerTray(cx *core.Scope, app *state.AppState, timeline func() []protocol.TimelineRow) core.Node {
	sessionID := app.SelectedSessionID.Get
	tracks := newComposerTracks(cx, app, timeline)
	open := core.NewSignal(cx, "")
	queued := func() int {
		if ag := app.Session(sessionID()); ag != nil {
			return len(ag.QueuedMessages)
		}
		return 0
	}
	later := func() []protocol.LaterMessage {
		if ag := app.Session(sessionID()); ag != nil {
			return ag.LaterMessages
		}
		return nil
	}
	goal := func() *protocol.SessionGoal {
		if ag := app.Session(sessionID()); ag != nil {
			return ag.Goal
		}
		return nil
	}
	loops := func() []protocol.Schedule { return app.Loops(sessionID()) }
	has := func(item string) bool {
		switch item {
		case trayOutbox:
			return len(app.Outbox.ForComposer()) > 0
		case trayQueue:
			return queued() > 0
		case trayLater:
			return len(later()) > 0
		case trayGoal:
			return goal() != nil
		case trayLoop:
			return len(loops()) > 0
		}
		return tracks.has(item)
	}
	changes := func() bool {
		st := app.CheckoutStatus.Get()
		return st != nil && (st.Additions > 0 || st.Deletions > 0 || st.Dirty)
	}
	shown := func() bool {
		for _, item := range []string{trayOutbox, trayQueue, trayLater, trayGoal, trayLoop, trackTasks, trackBackground, trackSubagents, trackSideChats} {
			if has(item) {
				return true
			}
		}
		return changes() || sessionShipping(app, sessionID())
	}
	active := func(item string) bool { return open.Get() == item }
	toggle := func(item string) {
		open.Update(func(cur string) string {
			if cur == item {
				return ""
			}
			return item
		})
	}
	// A drawer whose content goes closes, and so does any drawer as another session comes up.
	cx.Effect(func() {
		if cur := open.Get(); cur != "" && !has(cur) {
			cx.Untrack(func() { open.Set("") })
		}
	})
	cx.Effect(func() {
		sessionID()
		cx.Untrack(func() { open.Set("") })
	})

	chip := func(item, testID string, icon func() *core.SVG, text func() string) core.Node {
		return core.Show{
			When: func() bool { return has(item) },
			Then: func(cx *core.Scope) core.Node {
				return trackPill(cx, testID, icon, text, func() bool { return active(item) }, func() bool { return false }, func() { toggle(item) })
			},
		}
	}
	row := []core.Node{
		chip(trayOutbox, "tray-outbox", lucide.CloudOff, func() string { return locales.TrayOutboxCount(cx, len(app.Outbox.ForComposer())) }),
		chip(trayQueue, "tray-queue", lucide.ListOrdered, func() string { return locales.ComposerQueuedCount(cx, queued()) }),
		chip(trayLater, "tray-later", lucide.Clock, func() string { return locales.TrayLaterCount(cx, len(later())) }),
		chip(trayGoal, "tray-goal", lucide.Goal, func() string {
			if g := goal(); g != nil {
				return workspace.GoalStatusLabel(cx, g.Status)
			}
			return ""
		}),
		loopChip(cx, app, loops, func() bool { return active(trayLoop) }, func() { toggle(trayLoop) }),
	}
	row = append(row, tracks.pills(cx, active, toggle)...)
	row = append(row,
		core.Show{
			When: func() bool { return sessionShipping(app, sessionID()) },
			Then: func(cx *core.Scope) core.Node { return shipPill(cx) },
		},
		core.Show{When: changes, Then: func(cx *core.Scope) core.Node { return diffPill(cx, app) }},
	)
	return core.Group{
		motion.Reveal{
			When: shown,
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					TestID: "composer-tray",
					Style:  core.Style{Width: core.Pct(100), MaxWidth: app.Chat.MaxWidth(760), Gap: 6},
					Children: []core.Node{
						motion.Reveal{When: func() bool { return active(trayOutbox) }, Then: func(cx *core.Scope) core.Node { return outboxDrawer(cx, app) }},
						motion.Reveal{When: func() bool { return active(trayQueue) }, Then: func(cx *core.Scope) core.Node { return sessionQueueDrawer(cx, app, sessionID) }},
						motion.Reveal{When: func() bool { return active(trayLater) }, Then: func(cx *core.Scope) core.Node { return laterDrawer(cx, app, sessionID, later) }},
						motion.Reveal{When: func() bool { return active(trayGoal) }, Then: func(cx *core.Scope) core.Node { return goalChip(cx, app, sessionID) }},
						motion.Reveal{When: func() bool { return active(trayLoop) }, Then: func(cx *core.Scope) core.Node { return loopDrawer(cx, app, loops) }},
						tracks.panel(cx, open.Get),
						core.View{
							Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap},
							Children: row,
						},
					},
				}
			},
		},
		tracks.dialogs(cx),
	}
}

// diffPill is Paseo's floating diff stats pill (+N -M) for a checkout with changes; it opens the Diff pane.
func diffPill(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.Button{
		TestID:    "composer-diff-pill",
		LabelFunc: func() string { return locales.ComposerViewDiff(cx) },
		OnPress: func(core.PressEvent) {
			app.ActivePane.Set(state.PaneDiff)
		},
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          6,
			Padding:      core.Symmetric(4, 10),
			CornerRadius: 999,
			BorderWidth:  1,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					if st := app.CheckoutStatus.Get(); st != nil {
						return fmt.Sprintf("+%d", st.Additions)
					}
					return ""
				},
				Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FontWeight: core.FontWeightMedium},
				StyleFunc: func() core.Style { return core.Style{Color: theme.StatusSuccess(cx.Dark())} },
			},
			core.Text{
				ContentFunc: func() string {
					if st := app.CheckoutStatus.Get(); st != nil {
						return fmt.Sprintf("-%d", st.Deletions)
					}
					return ""
				},
				Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FontWeight: core.FontWeightMedium},
				StyleFunc: func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
			},
		},
	}
}
