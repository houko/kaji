package screens

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/pkg/protocol"
)

// UsageScreen displays multi-provider quota utilization windows, token totals, and USD spend.
func UsageScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)

	return core.View{
		TestID: "screen-usage",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Gauge, func() string { return "Usage" },
				ui.Button{
					TestID:  "usage-refresh-btn",
					Text:    "Refresh",
					Icon:    lucide.RefreshCw,
					Variant: ui.ButtonOutline,
					Size:    ui.SizeSmall,
					OnPress: func() { app.RefreshUsage(true) },
				}),
			core.Scroll{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(780), Gap: 16},
								Children: []core.Node{
									core.Show{
										When: func() bool { return len(app.UsageSnapshots.Get()) == 0 },
										Then: func(cx *core.Scope) core.Node {
											return centeredEmpty(cx, lucide.Gauge, func() string { return "No usage data collected yet" },
												ui.Button{
													Text:    "Fetch Usage",
													Variant: ui.ButtonPrimary,
													Size:    ui.SizeSmall,
													OnPress: func() { app.RefreshUsage(true) },
												})
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Gap: 12},
												Children: []core.Node{
													core.Each(app.UsageSnapshots.Get, func(u protocol.UsageSnapshot) string { return u.Provider },
														func(cx *core.Scope, item func() protocol.UsageSnapshot, _ func() int) core.Node {
															return usageCard(cx, colors, item)
														}),
												},
											}
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func usageCard(cx *core.Scope, colors ui.Colors, item func() protocol.UsageSnapshot) core.Node {
	u := item()
	statusColor := func() core.Color {
		switch item().Status {
		case "ok":
			if item().UsedPercent >= 90 {
				return theme.StatusDanger(cx.Dark())
			}
			if item().UsedPercent >= 70 {
				return theme.StatusWarning(cx.Dark())
			}
			return theme.StatusSuccess(cx.Dark())
		case "error":
			return theme.StatusDanger(cx.Dark())
		default:
			return colors.Muted()
		}
	}

	return core.View{
		TestID: "usage-card-" + u.Provider,
		Style: core.Style{
			Padding:      core.All(14),
			CornerRadius: 10,
			BorderWidth:  1,
			Gap:          10,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
		},
		Children: []core.Node{
			// Header row
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.View{
								Style:     core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4},
								StyleFunc: func() core.Style { return core.Style{Background: statusColor()} },
							},
							ui.Textf(func() string { return item().Label }, 14, ui.Semibold, colors.Text),
							core.Show{
								When: func() bool { return item().Plan != "" },
								Then: func(cx *core.Scope) core.Node {
									return ui.Badge{TextFunc: func() string { return item().Plan }}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.Show{
								When: func() bool { return item().CostUSD > 0 },
								Then: func(cx *core.Scope) core.Node {
									return ui.Textf(func() string { return fmt.Sprintf("$%.4f", item().CostUSD) }, 12.5, ui.Medium, colors.Text)
								},
							},
							ui.Badge{TextFunc: func() string { return item().Status }},
						},
					},
				},
			},

			// Utilization bar when percentage is reported
			core.Show{
				When: func() bool { return item().UsedPercent > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									ui.Text("Window utilization", 12, ui.Regular, colors.Muted),
									ui.Textf(func() string { return fmt.Sprintf("%.1f%%", item().UsedPercent) }, 12, ui.Medium, colors.Text),
								},
							},
							ui.Progress{
								Value: func() float32 { return float32(item().UsedPercent / 100.0) },
							},
						},
					}
				},
			},

			// Metrics chips
			core.Show{
				When: func() bool { return len(item().Metrics) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8},
						Children: []core.Node{
							core.Each(func() []protocol.UsageMetric { return item().Metrics }, func(m protocol.UsageMetric) string { return m.Label },
								func(cx *core.Scope, mFn func() protocol.UsageMetric, _ func() int) core.Node {
									return core.View{
										Style: core.Style{Padding: core.Symmetric(4, 8), CornerRadius: 6, BorderWidth: 1},
										StyleFunc: func() core.Style {
											return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
										},
										Children: []core.Node{
											ui.Textf(func() string {
												m := mFn()
												if m.UsedPercent > 0 {
													return fmt.Sprintf("%s: %.1f%%", m.Label, m.UsedPercent)
												}
												if m.Unit == "usd" {
													return fmt.Sprintf("%s: $%.4f", m.Label, m.Used)
												}
												return fmt.Sprintf("%s: %.0f %s", m.Label, m.Used, m.Unit)
											}, 11.5, ui.Regular, colors.Text),
										},
									}
								}),
						},
					}
				},
			},

			// Error / hint line when unavailable
			core.Show{
				When: func() bool { return item().Error != "" },
				Then: func(cx *core.Scope) core.Node {
					return ui.Textf(func() string { return item().Error }, 12, ui.Regular, colors.Muted)
				},
			},
		},
	}
}
