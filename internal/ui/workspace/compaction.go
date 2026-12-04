package workspace

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// autoCompactThresholds are the thresholds the chat header's auto-compact menu offers.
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
					ui.Icon(lucide.FoldVertical, 14, tone),
					core.Text{
						TestID:      "compaction-summary",
						ContentFunc: func() string { return compactionSummary(cx, detail(), itemFn().Item.Streaming) },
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

// compactionSummary is the compaction row's one line, e.g. "Auto-compacted · 118.0k → 9.0k tokens · 4s".
func compactionSummary(cx *core.Scope, d protocol.CompactionDetail, streaming bool) string {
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
		parts = append(parts, locales.CompactionTokens(cx, compactCount(d.BeforeTokens), compactCount(d.AfterTokens)))
	case d.AfterTokens > 0:
		parts = append(parts, locales.CompactionTokensLeft(cx, compactCount(d.AfterTokens)))
	}
	if d.DurationMs >= 1000 {
		parts = append(parts, formatElapsed(time.Duration(d.DurationMs)*time.Millisecond))
	}
	return strings.Join(parts, " · ")
}

// contextMeter is the composer's context window gauge. Its tooltip names the agent's auto-compact threshold and how often it compacted, and it turns amber within ten points of the threshold.
func contextMeter(cx *core.Scope, app *state.AppState) core.Node {
	fraction := func() float64 {
		ag := app.SelectedAgent()
		if ag == nil {
			return -1
		}
		return ag.Usage.ContextFraction()
	}
	nearThreshold := func() bool {
		on, threshold := app.AutoCompactOf(app.SelectedAgent())
		f := fraction()
		return on && f >= 0 && f*100 >= float64(threshold-10)
	}
	meter := chat.ContextMeter{
		TestID:   "composer-context-meter",
		Label:    "Context window",
		Title:    "Context window",
		Fraction: fraction,
		Value: func() string {
			ag := app.SelectedAgent()
			if ag == nil || ag.Usage == nil || ag.Usage.ContextWindowMaxTokens <= 0 {
				return "—"
			}
			pct := int(100 * float64(ag.Usage.ContextWindowUsed) / float64(ag.Usage.ContextWindowMaxTokens))
			return fmt.Sprintf("%d / %d (%d%%)", ag.Usage.ContextWindowUsed, ag.Usage.ContextWindowMaxTokens, pct)
		},
		Tooltip: func() string {
			ag := app.SelectedAgent()
			on, threshold := app.AutoCompactOf(ag)
			parts := []string{locales.ContextAutoCompactOff(cx)}
			if on {
				parts[0] = locales.ContextAutoCompactAt(cx, strconv.Itoa(threshold))
			}
			if ag != nil && ag.CompactionCount > 0 {
				parts = append(parts, locales.ContextCompactions(cx, ag.CompactionCount))
			}
			return strings.Join(parts, " · ")
		},
	}
	// chat.ContextMeter fixes its warning color at 80% and has no threshold of its own, so an amber wash behind it marks the approach to the auto-compact threshold.
	return core.View{
		TestID: "composer-context-meter-wash",
		Style:  core.Style{CornerRadius: 5, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			if nearThreshold() {
				return core.Style{Background: ui.Alpha(theme.StatusWarning(cx.Dark()), 0.2)}
			}
			return core.Style{}
		},
		Children: []core.Node{meter},
	}
}

// autoCompactMenu is the chat header's auto-compact menu: compact now, and whether and at which threshold the agent compacts by itself, overriding the daemon default.
func autoCompactMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	override := func() *protocol.AutoCompactSetting {
		if ag := app.SelectedAgent(); ag != nil {
			return ag.AutoCompact
		}
		return nil
	}
	set := func(setting *protocol.AutoCompactSetting) {
		open.Set(false)
		app.SetAgentAutoCompact(app.SelectedAgentID.GetUntracked(), setting)
	}
	items := []core.Node{
		ui.MenuItem{
			TestID:   "auto-compact-now",
			Icon:     lucide.FoldVertical,
			TextFunc: func() string { return locales.ContextCompactNow(cx) },
			OnSelect: func() {
				open.Set(false)
				app.CompactAgent(app.SelectedAgentID.GetUntracked(), "")
			},
		},
		ui.MenuSeparator{},
		ui.MenuItem{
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
		ui.MenuItem{
			TestID:   "auto-compact-off",
			TextFunc: func() string { return locales.AutoCompactOff(cx) },
			Checked:  func() bool { o := override(); return o != nil && !o.Enabled },
			OnSelect: func() { set(&protocol.AutoCompactSetting{}) },
		},
	}
	for _, percent := range autoCompactThresholds {
		items = append(items, ui.MenuItem{
			TestID:   "auto-compact-" + strconv.Itoa(percent),
			TextFunc: func() string { return locales.AutoCompactAt(cx, strconv.Itoa(percent)) },
			Checked: func() bool {
				o := override()
				if o == nil || !o.Enabled {
					return false
				}
				_, threshold := app.AutoCompactOf(app.SelectedAgent())
				return threshold == percent
			},
			OnSelect: func() { set(&protocol.AutoCompactSetting{Enabled: true, ThresholdPercent: percent}) },
		})
	}
	return ui.Menu{
		TestID:       "btn-auto-compact",
		Open:         open.Get,
		OnOpenChange: func(isOpen bool, _ base.Reason) { open.Set(isOpen) },
		LabelFunc:    func() string { return locales.AutoCompactMenu(cx) },
		Trigger: ui.Button{
			Icon:    lucide.FoldVertical,
			Variant: ui.ButtonGhost,
			Size:    ui.SizeSmall,
		},
		Children: items,
	}
}

// compactHandoffCard is the attention slot's card that offers a fresh session seeded with the chat history when /compact found agent agentID's provider unable to compact natively.
func compactHandoffCard(cx *core.Scope, app *state.AppState, agentID string) core.Node {
	colors := ui.ColorsOf(cx)
	offer := app.Compaction.HandoffOffer
	return core.View{
		TestID: "compact-handoff-card",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					ui.Icon(lucide.FoldVertical, 15, colors.Accent),
					ui.Textf(func() string { return locales.CompactUnsupportedTitle(cx) }, 13, ui.Medium, colors.Text),
				},
			},
			ui.Textf(func() string { return locales.CompactUnsupportedMessage(cx) }, 12.5, ui.Regular, colors.Muted),
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
				Children: []core.Node{
					ui.Button{
						TestID:   "compact-handoff-cancel",
						TextFunc: func() string { return locales.ActionCancel(cx) },
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress:  func() { offer.Set("") },
					},
					ui.Button{
						TestID:   "compact-handoff-confirm",
						TextFunc: func() string { return locales.CompactStartFresh(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress: func() {
							offer.Set("")
							app.StartFreshWithHandoff(agentID)
						},
					},
				},
			},
		},
	}
}
