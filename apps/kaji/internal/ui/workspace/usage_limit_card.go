package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// usageLimitCard is the attention slot's card of session sessionID, whose turn stopped at its account usage limit: the reason and when the turn continues, the actions to cancel or re-arm the continuation or continue now, and the provider's raw error behind Details (Cindy's usage-limit error banner, T3 Code's UsageLimitRecoveryBanner).
func usageLimitCard(cx *core.Scope, app *state.AppState, sessionID string) core.Node {
	colors := ui.ColorsOf(cx)
	expanded := core.NewSignal(cx, false)
	limited := func() *protocol.SessionSnapshot {
		ag := app.Session(sessionID)
		if ag == nil || ag.UsageLimit == nil {
			return nil
		}
		return ag
	}
	limit := func() protocol.SessionUsageLimit {
		if ag := limited(); ag != nil {
			return *ag.UsageLimit
		}
		return protocol.SessionUsageLimit{}
	}
	act := func(autoResume *bool, now bool) {
		if ag := limited(); ag != nil {
			app.SetSessionUsageLimit(ag.ID, ag.UsageLimit.RunID, autoResume, now)
		}
	}
	summary := func() string {
		text := locales.UsageLimitBannerTitle(cx)
		lim := limit()
		if lim.ResetAt == nil {
			return text
		}
		at := UsageResetClock(cx, *lim.ResetAt, cx.WallTime())
		if lim.AutoResume {
			return text + " · " + locales.UsageLimitContinuesAt(cx, at)
		}
		return text + " · " + locales.UsageLimitResetsAt(cx, at)
	}
	return core.View{
		TestID: "usage-limit-card",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					theme.Icon(lucide.Hourglass, 16, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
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
							return motion.Action{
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
							return motion.Action{
								TestID:   "usage-limit-resume-at-reset",
								TextFunc: func() string { return locales.UsageLimitResumeAtReset(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { on := true; act(&on, false) },
							}
						},
					},
					motion.Action{
						TestID:   "usage-limit-resume-now",
						TextFunc: func() string { return locales.UsageLimitResumeNow(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  func() { act(nil, true) },
					},
					motion.Button{
						TestID:    "usage-limit-details",
						LabelFunc: func() string { return locales.UsageLimitDetails(cx) },
						OnPress:   func(core.PressEvent) { expanded.Set(!expanded.Get()) },
						Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 6), Margin: core.Edges{Left: 4}},
						Children: []core.Node{
							theme.Textf(func() string { return locales.UsageLimitDetails(cx) }, 12, ui.Regular, colors.Muted),
							core.Show{
								When: expanded.Get,
								Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronDown, 12, colors.Muted) },
								Else: func(cx *core.Scope) core.Node { return theme.Icon(lucide.ChevronRight, 12, colors.Muted) },
							},
						},
					},
				},
			},
			motion.Reveal{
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
	}
}

// usageLimitResumedRow is the activity row for a continuation the daemon sent once the usage limit reset; it is an automatic action, not a user message.
func usageLimitResumedRow(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "usage-limit-resumed-row",
		Style:  core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
		Children: []core.Node{
			theme.Icon(lucide.TimerReset, 13, colors.Muted),
			theme.Textf(func() string { return locales.UsageLimitResumed(cx) }, 11.5, ui.Regular, colors.Muted),
		},
	}
}

// UsageResetClock formats a reset time as a clock time, adding the weekday when it is not today.
func UsageResetClock(cx *core.Scope, reset, now time.Time) string {
	lang := i18n.WithHourCycle(cx, i18n.Language(cx))
	at := reset.In(now.Location())
	skeleton := "jm"
	if at.YearDay() != now.YearDay() || at.Year() != now.Year() {
		skeleton = "Ejm"
	}
	return i18n.FormatDate(lang, at, i18n.DateOptions{Skeleton: skeleton})
}
