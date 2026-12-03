package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// usageLimitBar is the banner above the composer for an agent whose turn stopped at its account usage limit: the reason and when the turn continues, the actions to cancel or re-arm the continuation or continue now, and the provider's raw error behind Details (Cindy's usage-limit error banner, T3 Code's UsageLimitRecoveryBanner).
func usageLimitBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	limited := func() *protocol.AgentSnapshot {
		ag := app.SelectedAgent()
		if ag == nil || ag.UsageLimit == nil || ag.Status != protocol.AgentStatusError {
			return nil
		}
		return ag
	}
	return core.Show{
		When: func() bool { return limited() != nil },
		Then: func(cx *core.Scope) core.Node {
			expanded := core.NewSignal(cx, false)
			limit := func() protocol.AgentUsageLimit {
				if ag := limited(); ag != nil {
					return *ag.UsageLimit
				}
				return protocol.AgentUsageLimit{}
			}
			act := func(autoResume *bool, now bool) {
				if ag := limited(); ag != nil {
					app.SetAgentUsageLimit(ag.ID, ag.UsageLimit.RunID, autoResume, now)
				}
			}
			summary := func() string {
				text := locales.UsageLimitBannerTitle(cx)
				lim := limit()
				if lim.ResetAt == nil {
					return text
				}
				at := usageResetClock(cx, *lim.ResetAt, cx.WallTime())
				if lim.AutoResume {
					return text + " · " + locales.UsageLimitContinuesAt(cx, at)
				}
				return text + " · " + locales.UsageLimitResetsAt(cx, at)
			}
			return core.View{
				TestID: "usage-limit-bar",
				Style:  core.Style{Padding: core.Symmetric(8, 16), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:        core.Pct(100),
							MaxWidth:     core.Pt(760),
							Padding:      core.All(12),
							CornerRadius: 10,
							BorderWidth:  1,
							Gap:          8,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Raised(), BorderColor: theme.StatusWarning(cx.Dark())}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									ui.Icon(lucide.Hourglass, 16, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
									core.Text{
										TestID:      "usage-limit-summary",
										ContentFunc: summary,
										Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap},
								Children: []core.Node{
									core.Show{
										When: func() bool { l := limit(); return l.WaitingForReset() },
										Then: func(cx *core.Scope) core.Node {
											return ui.Button{
												TestID:   "usage-limit-cancel",
												TextFunc: func() string { return locales.UsageLimitCancelResume(cx) },
												Variant:  ui.ButtonOutline,
												Size:     ui.SizeSmall,
												OnPress:  func() { off := false; act(&off, false) },
											}
										},
									},
									core.Show{
										When: func() bool { l := limit(); return l.ResetAt != nil && !l.AutoResume },
										Then: func(cx *core.Scope) core.Node {
											return ui.Button{
												TestID:   "usage-limit-resume-at-reset",
												TextFunc: func() string { return locales.UsageLimitResumeAtReset(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress:  func() { on := true; act(&on, false) },
											}
										},
									},
									ui.Button{
										TestID:   "usage-limit-resume-now",
										TextFunc: func() string { return locales.UsageLimitResumeNow(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress:  func() { act(nil, true) },
									},
									base.Button{
										TestID:    "usage-limit-details",
										LabelFunc: func() string { return locales.UsageLimitDetails(cx) },
										OnPress:   func(core.PressEvent) { expanded.Set(!expanded.Get()) },
										Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 6), Margin: core.Edges{Left: 4}},
										Children: []core.Node{
											ui.Textf(func() string { return locales.UsageLimitDetails(cx) }, 12, ui.Regular, colors.Muted),
											core.Show{
												When: expanded.Get,
												Then: func(cx *core.Scope) core.Node { return ui.Icon(lucide.ChevronDown, 12, colors.Muted) },
												Else: func(cx *core.Scope) core.Node { return ui.Icon(lucide.ChevronRight, 12, colors.Muted) },
											},
										},
									},
								},
							},
							core.Show{
								When: expanded.Get,
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID: "usage-limit-detail",
										ContentFunc: func() string {
											if ag := limited(); ag != nil {
												return ag.LastError
											}
											return ""
										},
										Style:     core.Style{FontFamily: ui.Mono, FontSize: 12},
										StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
									}
								},
							},
						},
					},
				},
			}
		},
	}
}

// usageLimitResumedRow is the activity row for a continuation the daemon sent once the usage limit reset; it is an automatic action, not a user message.
func usageLimitResumedRow(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "usage-limit-resumed-row",
		Style:  core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
		Children: []core.Node{
			ui.Icon(lucide.TimerReset, 13, colors.Muted),
			ui.Textf(func() string { return locales.UsageLimitResumed(cx) }, 11.5, ui.Regular, colors.Muted),
		},
	}
}

// usageResetClock formats a reset time as a clock time, adding the weekday when it is not today.
func usageResetClock(cx *core.Scope, reset, now time.Time) string {
	lang := i18n.WithHourCycle(cx, i18n.Language(cx))
	at := reset.In(now.Location())
	skeleton := "jm"
	if at.YearDay() != now.YearDay() || at.Year() != now.Year() {
		skeleton = "Ejm"
	}
	return i18n.FormatDate(lang, at, i18n.DateOptions{Skeleton: skeleton})
}
