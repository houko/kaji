// Package usageview renders account usage windows (meter, reset countdown, pace forecast, sidebar pin) shared by the Usage screen, the sidebar summary and the context window details.
package usageview

import (
	"fmt"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"math"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MinuteClock returns a signal holding the graph clock's time, advanced every minute while cx lives, so countdowns and forecasts expire without a refresh.
func MinuteClock(cx *core.Scope) *core.Signal[time.Time] {
	now := core.NewSignal(cx, cx.Now())
	var arm func()
	arm = func() {
		cx.AfterFunc(time.Minute, func() {
			now.Set(cx.Now())
			arm()
		})
	}
	arm()
	return now
}

// ToneColor maps a usage tone to the meter fill color.
func ToneColor(cx *core.Scope, colors ui.Colors, tone state.UsageTone) core.Color {
	switch tone {
	case state.UsageToneDanger:
		return theme.StatusDanger(cx.Dark())
	case state.UsageToneWarning:
		return theme.StatusWarning(cx.Dark())
	}
	return colors.Accent()
}

// Meter is a thin horizontal bar filled to pct (0-100) in the tone's color.
func Meter(cx *core.Scope, colors ui.Colors, pct func() float64, tone func() state.UsageTone, height core.Points) core.Node {
	return core.View{
		Style:     core.Style{Height: core.Pt(height), FlexGrow: 1, CornerRadius: height / 2, Overflow: core.Hidden},
		StyleFunc: func() core.Style { return core.Style{Background: ui.Alpha(colors.Text(), 0.12)} },
		Children: []core.Node{
			core.View{
				Style: core.Style{Height: core.Pct(100), CornerRadius: height / 2},
				StyleFunc: func() core.Style {
					p := math.Max(0, math.Min(100, pct()))
					return core.Style{Width: core.Pct(float32(p)), Background: ToneColor(cx, colors, tone())}
				},
			},
		},
	}
}

// FormatPercent writes a used share the way the usage views do: whole numbers without decimals, others with one.
func FormatPercent(pct float64) string {
	if pct == math.Trunc(pct) {
		return strconv.FormatFloat(pct, 'f', 0, 64) + "%"
	}
	return strconv.FormatFloat(pct, 'f', 1, 64) + "%"
}

// formatDuration writes a positive duration in its two largest units.
func formatDuration(cx *core.Scope, d time.Duration) string {
	mins := int(math.Ceil(d.Minutes()))
	days, hours, minutes := mins/(24*60), (mins/60)%24, mins%60
	switch {
	case days > 0:
		return locales.UsageDurationDaysHours(cx, strconv.Itoa(days), strconv.Itoa(hours))
	case hours > 0:
		return locales.UsageDurationHoursMinutes(cx, strconv.Itoa(hours), strconv.Itoa(minutes))
	}
	return locales.UsageDurationMinutes(cx, strconv.Itoa(max(minutes, 1)))
}

// resetLabel is the countdown to a window's reset, empty when it has none.
func resetLabel(cx *core.Scope, resetAt string, now time.Time) string {
	if resetAt == "" {
		return ""
	}
	reset, err := time.Parse(time.RFC3339, resetAt)
	if err != nil {
		return ""
	}
	if !reset.After(now) {
		return locales.UsageResettingNow(cx)
	}
	return locales.UsageResetsIn(cx, formatDuration(cx, reset.Sub(now)))
}

// paceLabel is the forecast text for a pace, empty when the tone alone carries it.
func paceLabel(cx *core.Scope, pace state.UsagePace, now time.Time) string {
	switch pace.Kind {
	case state.UsagePaceReached:
		return locales.UsageLimitReached(cx)
	case state.UsagePaceRunsOut:
		if !pace.At.After(now) {
			return locales.UsageMayHaveRunOut(cx)
		}
		lang := i18n.WithHourCycle(cx, i18n.Language(cx))
		at := pace.At.In(now.Location())
		// A time later today reads as a clock time; another day adds its weekday.
		skeleton := "jm"
		if at.YearDay() != now.YearDay() || at.Year() != now.Year() {
			skeleton = "Ejm"
		}
		return locales.UsageRunsOutAt(cx, i18n.FormatDate(lang, at, i18n.DateOptions{Skeleton: skeleton}))
	}
	return ""
}

// WindowRow renders one quota window: label and percent, a tone-colored meter, then the reset countdown and pace forecast. A pinnable row toggles the window in the sidebar summary.
func WindowRow(cx *core.Scope, app *state.AppState, provider func() string, providerLabel func() string, metric func() protocol.UsageMetric, fetchedAt func() time.Time, pinnable bool) core.Node {
	colors := ui.ColorsOf(cx)
	now := MinuteClock(cx)
	pace := func() state.UsagePace { return state.ComputeUsagePace(metric(), fetchedAt(), now.Get()) }
	tone := func() state.UsageTone { return state.UsageWindowTone(metric(), pace()) }
	datapoints := func() string {
		out := ""
		for _, part := range []string{resetLabel(cx, metric().ResetAt, now.Get()), paceLabel(cx, pace(), now.Get())} {
			if part == "" {
				continue
			}
			if out != "" {
				out += " · "
			}
			out += part
		}
		return out
	}
	pinned := func() bool { return app.IsUsagePinned(provider(), metric().ID) }

	header := []core.Node{
		core.Text{ContentFunc: func() string { return metric().Label }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexGrow: 1}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
		theme.Textf(func() string { return FormatPercent(metric().UsedPercent) }, 12.5, ui.Semibold, colors.Text),
	}
	if pinnable {
		header = append(header, theme.Icon(func() *core.SVG {
			if pinned() {
				return lucide.Pin()
			}
			return lucide.PinOff()
		}, 13, func() core.Color {
			if pinned() {
				return colors.Text()
			}
			return colors.Muted()
		}))
	}
	content := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: header},
		core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{Meter(cx, colors, func() float64 { return metric().UsedPercent }, tone, 6)}},
		core.Show{
			When: func() bool { return datapoints() != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.Text{ContentFunc: datapoints, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: func() core.Style {
					if tone() == state.UsageToneDanger && pace().Kind != state.UsagePaceUnknown {
						return core.Style{Color: theme.StatusDanger(cx.Dark())}
					}
					return core.Style{Color: colors.Muted()}
				}}
			},
		},
	}
	rowStyle := core.Style{Gap: 5, Padding: core.Symmetric(6, 8), CornerRadius: 8}
	if !pinnable {
		return core.View{TestID: "usage-window-" + provider() + "-" + metric().ID, Style: rowStyle, Children: content}
	}
	return motion.Button{
		TestID: "usage-window-" + provider() + "-" + metric().ID,
		LabelFunc: func() string {
			name := providerLabel() + " " + metric().Label
			if pinned() {
				return locales.UsageUnpinWindow(cx, name)
			}
			return locales.UsagePinWindow(cx, name)
		},
		OnPress: func(core.PressEvent) { app.ToggleUsagePin(provider(), metric().ID) },
		Style:   rowStyle,
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset()}
		},
		Children: content,
	}
}

// Windows renders the quota windows of a snapshot, pinnable or not.
func Windows(cx *core.Scope, app *state.AppState, item func() protocol.UsageSnapshot, pinnable bool) core.Node {
	windows := func() []protocol.UsageMetric {
		var out []protocol.UsageMetric
		for _, m := range item().Metrics {
			if state.IsUsageWindow(m) {
				out = append(out, m)
			}
		}
		return out
	}
	return core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			core.Each(windows, func(m protocol.UsageMetric) string { return m.ID },
				func(cx *core.Scope, m func() protocol.UsageMetric, _ func() int) core.Node {
					return WindowRow(cx, app,
						func() string { return item().Provider },
						func() string { return item().Label },
						m,
						func() time.Time { return item().FetchedAt },
						pinnable)
				}),
		},
	}
}

// HasWindows reports whether a snapshot carries any quota window.
func HasWindows(u protocol.UsageSnapshot) bool {
	for _, m := range u.Metrics {
		if state.IsUsageWindow(m) {
			return true
		}
	}
	return false
}

// FormatMetricValue writes a non-window metric (counter, spend, balance) as a chip value.
func FormatMetricValue(m protocol.UsageMetric) string {
	if m.UsedPercent > 0 {
		return fmt.Sprintf("%s: %s", m.Label, FormatPercent(m.UsedPercent))
	}
	if m.Unit == "usd" {
		return fmt.Sprintf("%s: $%.4f", m.Label, m.Used)
	}
	if m.Used != math.Trunc(m.Used) {
		return fmt.Sprintf("%s: %.2f %s", m.Label, m.Used, m.Unit)
	}
	return fmt.Sprintf("%s: %.0f %s", m.Label, m.Used, m.Unit)
}

// pinnedGroup is one provider's pinned windows in the sidebar summary.
type pinnedGroup struct {
	provider string
	label    string
	windows  []state.PinnedUsageWindow
}

func groupPinned(windows []state.PinnedUsageWindow) []pinnedGroup {
	var groups []pinnedGroup
	for _, w := range windows {
		if n := len(groups); n > 0 && groups[n-1].provider == w.Provider {
			groups[n-1].windows = append(groups[n-1].windows, w)
			continue
		}
		groups = append(groups, pinnedGroup{provider: w.Provider, label: w.ProviderLabel, windows: []state.PinnedUsageWindow{w}})
	}
	return groups
}

// SidebarSummary is the sidebar's usage bar: Usage, then each pinned window with data, one line per provider marked by its brand mark: short label, expanding meter and percent. Pressing it opens Usage.
func SidebarSummary(cx *core.Scope, app *state.AppState, open func()) core.Node {
	colors := ui.ColorsOf(cx)
	now := MinuteClock(cx)
	groups := core.NewMemoFunc(cx, func() []pinnedGroup { return groupPinned(app.PinnedUsage()) }, nil)
	hasGroups := func() bool { return len(groups.Get()) > 0 }
	return motion.Button{
		TestID: "sidebar-usage-summary",
		LabelFunc: func() string {
			text := locales.NavUsage(cx)
			for _, w := range app.PinnedUsage() {
				text += ", " + w.Label + " " + FormatPercent(w.Metric.UsedPercent)
			}
			return text
		},
		OnPress: func(core.PressEvent) { open() },
		Style: core.Style{
			MinWidth: core.Pt(0),
		},
		StyleFunc: func() core.Style {
			var s core.Style
			if hasGroups() {
				s.Gap = 6
				s.Padding = core.Symmetric(7, 9)
				s.Margin = core.Symmetric(2, 0)
				s.CornerRadius = 8
				s.BorderWidth = 1
				s.BorderColor = colors.Line()
				s.Background = colors.Surface()
			} else {
				s.Padding = core.Symmetric(5, 8)
				s.CornerRadius = 7
			}
			s.Hover = &core.Style{Background: colors.Now().Selection}
			if app.UsageOpen.Get() {
				s.Background = colors.Now().Selection
			}
			return s
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Icon{
						SVGFunc: lucide.Gauge,
						Style:   core.Style{FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							size := core.Points(15)
							if hasGroups() {
								size = 13
							}
							return core.Style{Width: core.Pt(size), Height: core.Pt(size), Color: colors.Muted()}
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.NavUsage(cx) },
						MaxLines:    1,
						Style:       core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc: func() core.Style {
							if hasGroups() {
								return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: colors.Muted()}
							}
							return core.Style{FontSize: 13, Color: colors.Muted()}
						},
					},
					core.Show{
						When: hasGroups,
						Then: func(cx *core.Scope) core.Node {
							return theme.Icon(lucide.ChevronRight, 12, colors.Faint)
						},
					},
				},
			},
			core.Show{
				When: hasGroups,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 5, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Each(groups.Get, func(g pinnedGroup) string { return g.provider },
								func(cx *core.Scope, g func() pinnedGroup, _ func() int) core.Node {
									return core.View{
										TestID: "sidebar-usage-group-" + g().provider,
										Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
										Children: []core.Node{
											providerBadge(app, func() string { return g().provider }, func() string { return g().label }),
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
												Children: []core.Node{
													core.Each(func() []state.PinnedUsageWindow { return g().windows }, func(w state.PinnedUsageWindow) string { return w.Key },
														func(cx *core.Scope, w func() state.PinnedUsageWindow, _ func() int) core.Node {
															return pinnedWindowChip(cx, colors, now, w)
														}),
												},
											},
										},
									}
								}),
						},
					}
				},
			},
		},
	}
}

// providerBadge is a provider's brand mark marking its group in the sidebar summary.
func providerBadge(app *state.AppState, provider, label func() string) core.Node {
	return core.View{
		LabelFunc: label,
		Style:     core.Style{Width: core.Pt(14), Height: core.Pt(14), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
		Children:  []core.Node{theme.ProviderMark{Provider: provider(), Extends: app.ProviderExtends(provider()), Size: 14}},
	}
}

func pinnedWindowChip(cx *core.Scope, colors ui.Colors, now *core.Signal[time.Time], w func() state.PinnedUsageWindow) core.Node {
	tone := func() state.UsageTone {
		p := state.ComputeUsagePace(w().Metric, w().FetchedAt, now.Get())
		return state.UsageWindowTone(w().Metric, p)
	}
	return core.View{
		TestID: "sidebar-usage-chip-" + w().Key,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(72), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return w().ShortLabel },
				MaxLines:    1,
				Style:       core.Style{FontSize: 11, FlexShrink: core.NoShrink},
				StyleFunc:   theme.Colored(colors.Muted),
			},
			core.View{
				Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(20), Direction: core.Row},
				Children: []core.Node{Meter(cx, colors, func() float64 { return w().Metric.UsedPercent }, tone, 4)},
			},
			core.Text{
				ContentFunc: func() string { return FormatPercent(w().Metric.UsedPercent) },
				MaxLines:    1,
				Style:       core.Style{FontSize: 11, FontFamily: ui.Mono, FontWeight: core.FontWeightMedium, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					if t := tone(); t != state.UsageToneDefault {
						return core.Style{Color: ToneColor(cx, colors, t)}
					}
					return core.Style{Color: colors.Text()}
				},
			},
		},
	}
}

// AgentAccountUsage shows the account usage windows of the provider an agent runs under, for the context window details; nothing when its usage source reports no windows.
func AgentAccountUsage(cx *core.Scope, app *state.AppState, provider func() string) core.Node {
	colors := ui.ColorsOf(cx)
	snap := func() protocol.UsageSnapshot {
		u, _ := app.UsageSnapshotFor(provider())
		return u
	}
	return core.Show{
		When: func() bool {
			u, ok := app.UsageSnapshotFor(provider())
			return ok && u.Status == "ok" && HasWindows(u)
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "context-account-usage",
				Style:  core.Style{Gap: 6, Padding: core.Edges{Top: 10}, Borders: core.Edges{Top: 1}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							theme.Textf(func() string { return snap().Label }, 12.5, ui.Semibold, colors.Text),
							core.Show{
								When: func() bool { return snap().Plan != "" },
								Then: func(cx *core.Scope) core.Node {
									return motion.Badge{TextFunc: func() string { return PlanLabel(cx, snap().Plan) }}
								},
							},
						},
					},
					Windows(cx, app, snap, false),
				},
			}
		},
	}
}

// StatusLabel is a usage snapshot's status in the user's language.
func StatusLabel(cx *core.Scope, status string) string {
	switch status {
	case "ok":
		return locales.UsageStatusOk(cx)
	case "unavailable":
		return locales.UsageStatusUnavailable(cx)
	case "error":
		return locales.UsageStatusError(cx)
	}
	return status
}

// PlanLabel is a snapshot's plan, with the daemon's local-history plan in the user's language.
func PlanLabel(cx *core.Scope, plan string) string {
	if plan == protocol.UsagePlanLocalHistory {
		return locales.UsagePlanLocalHistory(cx)
	}
	return plan
}

// ErrorText is why a snapshot has no quota, in the user's language when the daemon gave a known reason.
func ErrorText(cx *core.Scope, u protocol.UsageSnapshot) string {
	switch u.ErrorCode {
	case protocol.UsageErrorNoCredentials:
		return locales.UsageErrorNoCredentials(cx)
	case protocol.UsageErrorNotInstalled:
		return locales.UsageErrorNotInstalled(cx)
	case protocol.UsageErrorNoQuota:
		return locales.UsageErrorNoQuota(cx)
	}
	return u.Error
}
