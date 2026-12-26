// Package usageview renders account usage windows (meter, reset countdown, pace forecast, sidebar pin) shared by the Usage screen, the sidebar summary and the context window details.
package usageview

import (
	"math"
	"strconv"
	"strings"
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

var percentInts [101]string

func init() {
	for i := range percentInts {
		percentInts[i] = strconv.Itoa(i) + "%"
	}
}

// FormatPercent writes a used share the way the usage views do: whole numbers without decimals, others with one.
func FormatPercent(pct float64) string {
	if pct == math.Trunc(pct) {
		if pct >= 0 && pct <= 100 && !math.Signbit(pct) {
			return percentInts[int(pct)]
		}
		var buf [32]byte
		b := strconv.AppendFloat(buf[:0], pct, 'f', 0, 64)
		b = append(b, '%')
		return string(b)
	}
	var buf [32]byte
	b := strconv.AppendFloat(buf[:0], pct, 'f', 1, 64)
	b = append(b, '%')
	return string(b)
}

// FormatDuration writes a positive duration in its two largest units.
func FormatDuration(cx *core.Scope, d time.Duration) string { return formatDuration(cx, d) }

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

// ShareText is a window's used share, or that the window has reset since it was read.
func ShareText(cx *core.Scope, m protocol.UsageMetric, now time.Time) string {
	if state.UsageWindowReset(m, now) {
		return locales.UsageWindowReset(cx)
	}
	return FormatPercent(m.UsedPercent)
}

// Share is the used share a window's meter shows, none once the window has reset.
func Share(m protocol.UsageMetric, now time.Time) float64 {
	if state.UsageWindowReset(m, now) {
		return 0
	}
	return m.UsedPercent
}

// Tone is a window's tone as of now, with its pace since fetchedAt.
func Tone(m protocol.UsageMetric, fetchedAt, now time.Time) state.UsageTone {
	if state.UsageWindowReset(m, now) {
		return state.UsageToneDefault
	}
	return state.UsageWindowTone(m, state.ComputeUsagePace(m, fetchedAt, now))
}

// KeptStyle fades what was read before the last reading failed.
func KeptStyle(snap protocol.UsageSnapshot) core.Style {
	if state.UsageKept(snap) {
		return core.Style{Opacity: core.Alpha(.55)}
	}
	return core.Style{}
}

// ReadNote is when a snapshot was read, followed by why it is not newer.
func ReadNote(cx *core.Scope, snap protocol.UsageSnapshot, now time.Time) string {
	note := locales.UsageReadAt(cx, timeOrDay(cx, snap.FetchedAt, now))
	if reason := ErrorText(cx, snap); reason != "" {
		note += " · " + reason
	}
	return note
}

// timeOrDay writes a time today as a clock time, and one of another day with its weekday.
func timeOrDay(cx *core.Scope, at, now time.Time) string {
	at = at.In(now.Location())
	skeleton := "jm"
	if at.YearDay() != now.YearDay() || at.Year() != now.Year() {
		skeleton = "Ejm"
	}
	return i18n.FormatDate(i18n.WithHourCycle(cx, i18n.Language(cx)), at, i18n.DateOptions{Skeleton: skeleton})
}

// parseRFC3339Instant parses an RFC 3339 timestamp into its exact instant without layout-string parsing or timezone allocation.
func parseRFC3339Instant(s string) (time.Time, bool) {
	n := len(s)
	if n < 20 {
		return time.Time{}, false
	}
	if s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' {
		t, err := time.Parse(time.RFC3339, s)
		return t, err == nil
	}
	d2 := func(i int) (int, bool) {
		a, b := s[i]-'0', s[i+1]-'0'
		if a > 9 || b > 9 {
			return 0, false
		}
		return int(a)*10 + int(b), true
	}
	yHi, ok1 := d2(0)
	yLo, ok2 := d2(2)
	month, ok3 := d2(5)
	day, ok4 := d2(8)
	hour, ok5 := d2(11)
	minute, ok6 := d2(14)
	sec, ok7 := d2(17)
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 {
		return time.Time{}, false
	}
	year := yHi*100 + yLo
	if month < 1 || month > 12 || day < 1 || hour > 23 || minute > 59 || sec > 59 {
		return time.Time{}, false
	}
	maxDay := 31
	switch month {
	case 4, 6, 9, 11:
		maxDay = 30
	case 2:
		if (year%4 == 0 && year%100 != 0) || year%400 == 0 {
			maxDay = 29
		} else {
			maxDay = 28
		}
	}
	if day > maxDay {
		return time.Time{}, false
	}
	pos := 19
	var nsec int64
	if pos < n && s[pos] == '.' {
		pos++
		start := pos
		scale := int64(100_000_000)
		for pos < n && s[pos] >= '0' && s[pos] <= '9' {
			if scale > 0 {
				nsec += int64(s[pos]-'0') * scale
				scale /= 10
			}
			pos++
		}
		if pos == start || pos-start > 9 {
			t, err := time.Parse(time.RFC3339, s)
			return t, err == nil
		}
	}
	if pos >= n {
		return time.Time{}, false
	}
	var offsetSec int64
	switch s[pos] {
	case 'Z':
		if pos+1 != n {
			return time.Time{}, false
		}
	case '+', '-':
		if pos+6 != n || s[pos+3] != ':' {
			t, err := time.Parse(time.RFC3339, s)
			return t, err == nil
		}
		oh, okH := d2(pos + 1)
		om, okM := d2(pos + 4)
		if !okH || !okM || oh > 23 || om > 59 {
			t, err := time.Parse(time.RFC3339, s)
			return t, err == nil
		}
		offsetSec = int64(oh*3600 + om*60)
		if s[pos] == '-' {
			offsetSec = -offsetSec
		}
	default:
		t, err := time.Parse(time.RFC3339, s)
		return t, err == nil
	}
	// Howard Hinnant's civil-to-days formula (exact for all proleptic Gregorian dates).
	y := int64(year)
	m := int64(month)
	if m <= 2 {
		y--
	}
	era := y / 400
	if y < 0 && y%400 != 0 {
		era--
	}
	yoe := y - era*400
	mp := m - 3
	if m <= 2 {
		mp = m + 9
	}
	doy := (153*mp+2)/5 + int64(day) - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	days := era*146097 + doe - 719468
	unixSec := days*86400 + int64(hour*3600+minute*60+sec) - offsetSec
	return time.Unix(unixSec, nsec).UTC(), true
}

// ResetLabel is the countdown to a window's reset, empty when it has none or it is over.
func ResetLabel(cx *core.Scope, resetAt string, now time.Time) string {
	if resetAt == "" {
		return ""
	}
	reset, ok := parseRFC3339Instant(resetAt)
	if !ok || !reset.After(now) {
		return ""
	}
	return locales.UsageResetsIn(cx, formatDuration(cx, reset.Sub(now)))
}

// PaceLabel is the forecast text for a pace, empty when the tone alone carries it.
func PaceLabel(cx *core.Scope, pace state.UsagePace, now time.Time) string {
	switch pace.Kind {
	case state.UsagePaceReached:
		return locales.UsageLimitReached(cx)
	case state.UsagePaceRunsOut:
		if !pace.At.After(now) {
			return locales.UsageMayHaveRunOut(cx)
		}
		return locales.UsageRunsOutAt(cx, timeOrDay(cx, pace.At, now))
	}
	return ""
}

// WindowRow renders one quota window: label and percent, a tone-colored meter, then the reset countdown and pace forecast. A pinnable row toggles the window in the sidebar summary.
func WindowRow(cx *core.Scope, app *state.AppState, provider func() string, providerLabel func() string, metric func() protocol.UsageMetric, fetchedAt func() time.Time, pinnable bool) core.Node {
	return windowRow(cx, app, MinuteClock(cx), provider, providerLabel, metric, fetchedAt, pinnable)
}

func windowRow(cx *core.Scope, app *state.AppState, now *core.Signal[time.Time], provider func() string, providerLabel func() string, metric func() protocol.UsageMetric, fetchedAt func() time.Time, pinnable bool) core.Node {
	colors := ui.ColorsOf(cx)
	pace := core.NewMemo(cx, func() state.UsagePace { return state.ComputeUsagePace(metric(), fetchedAt(), now.Get()) }).Get
	tone := core.NewMemo(cx, func() state.UsageTone {
		m, n := metric(), now.Get()
		if state.UsageWindowReset(m, n) {
			return state.UsageToneDefault
		}
		return state.UsageWindowTone(m, pace())
	}).Get
	datapoints := core.NewMemo(cx, func() string {
		m, n := metric(), now.Get()
		reset := ResetLabel(cx, m.ResetAt, n)
		forecast := PaceLabel(cx, pace(), n)
		if reset == "" {
			return forecast
		}
		if forecast == "" {
			return reset
		}
		return reset + " · " + forecast
	}).Get
	pinned := func() bool { return app.IsUsagePinned(provider(), metric().ID) }

	header := []core.Node{
		core.Text{ContentFunc: func() string { return metric().Label }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexGrow: 1}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
		theme.Textf(func() string { return ShareText(cx, metric(), now.Get()) }, 12.5, ui.Semibold, colors.Text),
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
		core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{Meter(cx, colors, func() float64 { return Share(metric(), now.Get()) }, tone, 6)}},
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

// Windows renders the quota windows of a snapshot, pinnable or not, faded when they were kept from before a reading that failed.
func Windows(cx *core.Scope, app *state.AppState, item func() protocol.UsageSnapshot, pinnable bool) core.Node {
	now := MinuteClock(cx)
	windows := func() []protocol.UsageMetric {
		metrics := item().Metrics
		if len(metrics) == 0 {
			return nil
		}
		allWindows := true
		for _, m := range metrics {
			if !state.IsUsageWindow(m) {
				allWindows = false
				break
			}
		}
		if allWindows {
			return metrics
		}
		out := make([]protocol.UsageMetric, 0, len(metrics))
		for _, m := range metrics {
			if state.IsUsageWindow(m) {
				out = append(out, m)
			}
		}
		return out
	}
	return core.View{
		Style:     core.Style{Gap: 6},
		StyleFunc: func() core.Style { return KeptStyle(item()) },
		Children: []core.Node{
			core.Each(windows, func(m protocol.UsageMetric) string { return m.ID },
				func(cx *core.Scope, m func() protocol.UsageMetric, _ func() int) core.Node {
					return windowRow(cx, app, now,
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
	var buf [64]byte
	b := append(buf[:0], m.Label...)
	b = append(b, ':', ' ')
	if m.UsedPercent > 0 {
		prec := 1
		if m.UsedPercent == math.Trunc(m.UsedPercent) {
			prec = 0
		}
		b = strconv.AppendFloat(b, m.UsedPercent, 'f', prec, 64)
		b = append(b, '%')
		return string(b)
	}
	if m.Unit == "usd" {
		b = append(b, '$')
		b = strconv.AppendFloat(b, m.Used, 'f', 4, 64)
		return string(b)
	}
	prec := 0
	if m.Used != math.Trunc(m.Used) {
		prec = 2
	}
	b = strconv.AppendFloat(b, m.Used, 'f', prec, 64)
	b = append(b, ' ')
	b = append(b, m.Unit...)
	return string(b)
}

// pinnedGroup is one provider's pinned windows in the sidebar summary.
type pinnedGroup struct {
	provider string
	label    string
	snapshot protocol.UsageSnapshot
	windows  []state.PinnedUsageWindow
}

func groupPinned(windows []state.PinnedUsageWindow) []pinnedGroup {
	if len(windows) == 0 {
		return nil
	}
	nGroups := 1
	for i := 1; i < len(windows); i++ {
		if windows[i].Provider != windows[i-1].Provider {
			nGroups++
		}
	}
	groups := make([]pinnedGroup, 0, nGroups)
	start := 0
	for start < len(windows) {
		end := start + 1
		provider := windows[start].Provider
		for end < len(windows) && windows[end].Provider == provider {
			end++
		}
		w := windows[start]
		groups = append(groups, pinnedGroup{
			provider: provider,
			label:    w.ProviderLabel,
			snapshot: w.Snapshot,
			windows:  windows[start:end],
		})
		start = end
	}
	return groups
}

// SidebarSummary is the sidebar's usage bar: Usage, then each pinned window with data, one line per provider marked by its brand mark: short label, expanding meter and percent, with when it was read in a tooltip. Pressing it opens Usage.
func SidebarSummary(cx *core.Scope, app *state.AppState, open func()) core.Node {
	colors := ui.ColorsOf(cx)
	now := MinuteClock(cx)
	app.KeepUsageFresh(cx, now)
	groups := core.NewMemoFunc(cx, func() []pinnedGroup { return groupPinned(app.PinnedUsage()) }, nil)
	hasGroups := func() bool { return len(groups.Get()) > 0 }
	return motion.Button{
		TestID: "sidebar-usage-summary",
		LabelFunc: func() string {
			gs := groups.Get()
			if len(gs) == 0 {
				return locales.NavUsage(cx)
			}
			n := now.Get()
			var b strings.Builder
			b.Grow(len(gs) * 48)
			b.WriteString(locales.NavUsage(cx))
			for _, g := range gs {
				for _, w := range g.windows {
					b.WriteString(", ")
					b.WriteString(w.Label)
					b.WriteByte(' ')
					b.WriteString(ShareText(cx, w.Metric, n))
				}
				if state.UsageKept(g.snapshot) {
					b.WriteString(", ")
					b.WriteString(ReadNote(cx, g.snapshot, n))
				}
			}
			return b.String()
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
									return ui.Tooltip{TestID: "sidebar-usage-tip-" + g().provider, TextFunc: func() string { return ReadNote(cx, g().snapshot, now.Get()) }, Style: core.Style{MinWidth: core.Pt(0)}, Trigger: core.View{
										TestID:    "sidebar-usage-group-" + g().provider,
										Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
										StyleFunc: func() core.Style { return KeptStyle(g().snapshot) },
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
									}}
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
	tone := func() state.UsageTone { return Tone(w().Metric, w().Snapshot.FetchedAt, now.Get()) }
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
				Children: []core.Node{Meter(cx, colors, func() float64 { return Share(w().Metric, now.Get()) }, tone, 4)},
			},
			core.Text{
				ContentFunc: func() string { return ShareText(cx, w().Metric, now.Get()) },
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

// AgentAccountUsage shows the account usage windows of the provider a session runs under, for the context window details; nothing when its usage source reports no windows.
func AgentAccountUsage(cx *core.Scope, app *state.AppState, provider func() string) core.Node {
	colors := ui.ColorsOf(cx)
	snap := func() protocol.UsageSnapshot {
		u, _ := app.UsageSnapshotFor(provider())
		return u
	}
	return core.Show{
		When: func() bool {
			u, ok := app.UsageSnapshotFor(provider())
			return ok && u.Status != "unavailable" && HasWindows(u)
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
					core.Show{When: func() bool { return state.UsageKept(snap()) }, Then: func(cx *core.Scope) core.Node {
						now := MinuteClock(cx)
						return theme.Textf(func() string { return FailureNote(cx, snap(), now.Get()) }, 12, ui.Regular, colors.Muted)
					}},
				},
			}
		},
	}
}

// FailureNote is why the last reading failed, after when the windows still shown were read, empty when it did not fail.
func FailureNote(cx *core.Scope, snap protocol.UsageSnapshot, now time.Time) string {
	if state.UsageKept(snap) {
		return ReadNote(cx, snap, now)
	}
	return ErrorText(cx, snap)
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
	case protocol.UsageErrorExpired:
		return locales.UsageErrorExpired(cx)
	case protocol.UsageErrorRateLimited:
		return locales.UsageErrorRateLimited(cx)
	case protocol.UsageErrorUnreachable:
		return locales.UsageErrorUnreachable(cx)
	}
	return u.Error
}
