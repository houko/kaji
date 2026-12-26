package workspace

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// autoCompactThresholds are the thresholds the chat header's context ring offers.
var autoCompactThresholds = []int{60, 70, 80, 85, 90, 95}

// compactionCard is the timeline row of a compaction: a divider naming what happened to the context, with the tokens before and after and how long it took, and the instructions or the failure below it.
func compactionCard(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	detail := func() protocol.CompactionDetail {
		if c := itemFn().Item.Compaction; c != nil {
			return *c
		}
		return protocol.CompactionDetail{Trigger: protocol.CompactionManual}
	}
	failed := func() bool { d := detail(); return d.Error != "" && !itemFn().Item.Streaming }
	tone := func() core.Color {
		if failed() {
			return theme.StatusDanger(cx.Dark())
		}
		return colors.Muted()
	}
	rule := func() core.Node {
		return core.View{
			Style:     core.Style{Height: core.Pt(1), FlexGrow: 1, FlexShrink: core.Shrink(1)},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} },
		}
	}
	note := func() string {
		d := detail()
		if failed() {
			return d.Error
		}
		if d.SessionLost {
			return locales.CompactionSessionLost(cx)
		}
		return d.Instructions
	}
	return core.View{
		TestID: "compaction-card",
		Style:  core.Style{Gap: 4, Padding: core.Symmetric(8, 8)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					rule(),
					theme.Icon(lucide.FoldVertical, 14, tone),
					core.Text{
						TestID:      "compaction-summary",
						ContentFunc: func() string { return CompactionSummary(cx, detail(), itemFn().Item.Streaming) },
						MaxLines:    1,
						Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
						StyleFunc:   func() core.Style { return core.Style{Color: tone()} },
					},
					rule(),
				},
			},
			core.Show{
				When: func() bool { return note() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: note,
						MaxLines:    2,
						Style:       core.Style{FontSize: 11.5, AlignSelf: core.AlignCenter, TextAlign: core.TextAlignCenter},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					}
				},
			},
		},
	}
}

// CompactionSummary is the compaction row's one line, e.g. "Auto-compacted · 118.0k → 9.0k tokens · 4s".
func CompactionSummary(cx *core.Scope, d protocol.CompactionDetail, streaming bool) string {
	switch {
	case d.Trigger == protocol.CompactionHandoff:
		return locales.CompactionHandoff(cx)
	case streaming:
		return locales.CompactionRunning(cx)
	case d.Canceled:
		return locales.CompactionCanceled(cx)
	case d.Error != "":
		return locales.CompactionFailed(cx)
	}
	parts := []string{locales.CompactionDone(cx)}
	switch d.Trigger {
	case protocol.CompactionAuto:
		parts[0] = locales.CompactionAuto(cx)
	case protocol.CompactionOverflow:
		parts[0] = locales.CompactionOverflow(cx)
	}
	switch {
	case d.BeforeTokens > 0 && d.AfterTokens > 0:
		parts = append(parts, locales.CompactionTokens(cx, CompactCount(d.BeforeTokens), CompactCount(d.AfterTokens)))
	case d.AfterTokens > 0:
		parts = append(parts, locales.CompactionTokensLeft(cx, CompactCount(d.AfterTokens)))
	}
	if d.DurationMs >= 1000 {
		parts = append(parts, FormatElapsed(time.Duration(d.DurationMs)*time.Millisecond))
	}
	return strings.Join(parts, " · ")
}

// contextMeterMenu is the chat header's context ring: how full the session's context window is, amber within ten points of its auto-compact threshold. Its menu opens the context window's breakdown, compacts now, and sets whether and at which threshold the session compacts by itself, overriding the daemon default.
func contextMeterMenu(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	fraction := func() float64 {
		ag := app.SelectedSession()
		if ag == nil {
			return -1
		}
		return ag.Usage.ContextFraction()
	}
	nearThreshold := func() bool {
		on, threshold := app.AutoCompactOf(app.SelectedSession())
		f := fraction()
		return on && f >= 0 && f*100 >= float64(threshold-10)
	}
	tint := func() core.Color {
		switch f := fraction(); {
		case f >= 0.95:
			return theme.StatusDanger(cx.Dark())
		case f >= 0.8 || nearThreshold():
			return theme.StatusWarning(cx.Dark())
		}
		return colors.Accent()
	}
	percent := func() string {
		if f := fraction(); f >= 0 {
			return strconv.Itoa(int(100*min(f, 1))) + "%"
		}
		return "—"
	}
	override := func() *protocol.AutoCompactSetting {
		if ag := app.SelectedSession(); ag != nil {
			return ag.AutoCompact
		}
		return nil
	}
	set := func(setting *protocol.AutoCompactSetting) {
		app.SetSessionAutoCompact(app.SelectedSessionID.GetUntracked(), setting)
	}
	items := []core.Node{
		motion.MenuItem{
			TestID:   "context-meter-details",
			Icon:     lucide.Gauge,
			TextFunc: func() string { return locales.ContextWindowTitle(cx) },
			Trailing: theme.Textf(func() string {
				ag := app.SelectedSession()
				if ag == nil || ag.Usage == nil || ag.Usage.ContextWindowMaxTokens <= 0 {
					return ""
				}
				return CompactCount(ag.Usage.ContextWindowUsed) + " / " + CompactCount(ag.Usage.ContextWindowMaxTokens)
			}, 11.5, ui.Regular, colors.Muted),
			OnSelect: func() { app.ContextWindowOpen.Set(true) },
		},
		motion.MenuItem{
			TestID:   "auto-compact-now",
			Icon:     lucide.FoldVertical,
			TextFunc: func() string { return locales.ContextCompactNow(cx) },
			OnSelect: func() { app.CompactSession(app.SelectedSessionID.GetUntracked(), "") },
		},
		ui.MenuSeparator{},
		// The auto-compact group's heading says where the session compacts and how often it has.
		core.Dynamic(func(cx *core.Scope) core.Node {
			ag := app.SelectedSession()
			on, threshold := app.AutoCompactOf(ag)
			text := locales.ContextAutoCompactOff(cx)
			if on {
				text = locales.ContextAutoCompactAt(cx, strconv.Itoa(threshold))
			}
			if ag != nil && ag.CompactionCount > 0 {
				text += " · " + locales.ContextCompactions(cx, ag.CompactionCount)
			}
			return core.View{TestID: "auto-compact-summary", Children: []core.Node{ui.MenuLabel{Text: text}}}
		}),
		motion.MenuItem{
			TestID: "auto-compact-default",
			TextFunc: func() string {
				def := app.DaemonConfig.Get().AutoCompact
				if !def.Enabled {
					return locales.AutoCompactDefaultOff(cx)
				}
				return locales.AutoCompactDefaultAt(cx, strconv.Itoa(def.Threshold()))
			},
			Checked:  func() bool { return override() == nil },
			OnSelect: func() { set(nil) },
		},
		motion.MenuItem{
			TestID:   "auto-compact-off",
			TextFunc: func() string { return locales.AutoCompactOff(cx) },
			Checked:  func() bool { o := override(); return o != nil && !o.Enabled },
			OnSelect: func() { set(&protocol.AutoCompactSetting{}) },
		},
	}
	for _, percent := range autoCompactThresholds {
		items = append(items, motion.MenuItem{
			TestID:   "auto-compact-" + strconv.Itoa(percent),
			TextFunc: func() string { return locales.AutoCompactAt(cx, strconv.Itoa(percent)) },
			Checked: func() bool {
				o := override()
				if o == nil || !o.Enabled {
					return false
				}
				_, threshold := app.AutoCompactOf(app.SelectedSession())
				return threshold == percent
			},
			OnSelect: func() { set(&protocol.AutoCompactSetting{Enabled: true, ThresholdPercent: percent}) },
		})
	}
	return motion.Menu{
		TestID:       "context-meter",
		Open:         open.Get,
		OnOpenChange: func(isOpen bool, _ base.Reason) { open.Set(isOpen) },
		LabelFunc:    func() string { return locales.ContextWindowUsage(cx, percent()) },
		Align:        core.AlignEnd,
		Face: motion.MenuFace{
			TestID: "context-meter-face",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(26), Padding: core.Symmetric(0, 6), CornerRadius: 6},
			StyleFunc: func() core.Style {
				s := core.Style{Transition: motion.Feedback, Hover: &core.Style{Background: colors.Hover()}}
				if nearThreshold() {
					s.Background = ui.Alpha(theme.StatusWarning(cx.Dark()), 0.2)
				}
				return s
			},
			Children: []core.Node{
				ui.ProgressRing{
					Value:     func() float32 { return float32(100 * max(fraction(), 0)) },
					Size:      13,
					LineWidth: 2.5,
					Tint:      tint,
				},
				core.Text{
					TestID:      "context-meter-percent",
					ContentFunc: percent,
					MaxLines:    1,
					Style:       core.Style{FontSize: 11.5, FontFamily: ui.Mono},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
				},
			},
		},
		Children: items,
	}
}

// compactHandoffCard is the attention slot's card that offers a fresh session seeded with the chat history when /compact found session sessionID's provider unable to compact natively.
func compactHandoffCard(cx *core.Scope, app *state.AppState, sessionID string) core.Node {
	colors := ui.ColorsOf(cx)
	offer := app.Compaction.HandoffOffer
	return core.View{
		TestID: "compact-handoff-card",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					theme.Icon(lucide.FoldVertical, 15, colors.Accent),
					theme.Textf(func() string { return locales.CompactUnsupportedTitle(cx) }, 13, ui.Medium, colors.Text),
				},
			},
			theme.Textf(func() string { return locales.CompactUnsupportedMessage(cx) }, 12.5, ui.Regular, colors.Muted),
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
				Children: []core.Node{
					motion.Action{
						TestID:   "compact-handoff-cancel",
						TextFunc: func() string { return locales.ActionCancel(cx) },
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress:  func() { offer.Set("") },
					},
					motion.Action{
						TestID:   "compact-handoff-confirm",
						TextFunc: func() string { return locales.CompactStartFresh(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress: func() {
							offer.Set("")
							app.StartFreshWithHandoff(sessionID)
						},
					},
				},
			},
		},
	}
}
