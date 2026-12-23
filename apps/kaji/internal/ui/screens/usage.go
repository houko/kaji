package screens

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// UsageDialog shows over the current destination while UsageOpen is on: multi-provider quota utilization windows, token totals, and USD spend, and on its Resources tab the memory and CPU of every agent, terminal and script. Closing it leaves the user where they were.
func UsageDialog(cx *core.Scope, app *state.AppState) core.Node {
	tab := app.Resources.UsageTab
	compact := compactMemo(cx)
	refresh := func() {
		if tab.GetUntracked() == state.UsageTabResources {
			app.Resources.RefreshSnapshot()
			return
		}
		app.RefreshUsage(true)
	}
	cx.Effect(func() {
		if app.UsageOpen.Get() {
			cx.Untrack(func() { app.RefreshUsage(false) })
		}
	})

	return core.Show{When: compact.Get, Then: func(cx *core.Scope) core.Node { return usageSheet(cx, app, refresh) }, Else: func(cx *core.Scope) core.Node { return usageDialog(cx, app, refresh) }}
}

func usageDialog(cx *core.Scope, app *state.AppState, refresh func()) core.Node {
	tab := app.Resources.UsageTab
	return motion.Dialog{
		TestID:       "usage-modal",
		Open:         app.UsageOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) { app.UsageOpen.Set(open) },
		TitleFunc:    func() string { return locales.UsageTitle(cx) },
		// Wider than a dialog's default, for the quota cards.
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 {
				return core.Style{Width: core.Pt(min(820, w-40))}
			}
			return core.Style{}
		},
		Children: []core.Node{
			core.View{
				TestID: "screen-usage",
				Style:  core.Style{Gap: 16, Width: core.Pct(100)},
				Children: []core.Node{
					shellkit.MissionHeading("resource-ledger", lucide.Gauge, func() string { return locales.CampusEnergy(cx) }, func() string {
						label := locales.UsageTabQuotas(cx)
						if tab.Get() == state.UsageTabResources {
							label = locales.UsageTabResources(cx)
						}
						return app.ActiveHostName() + "  ·  " + label
					}),
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							motion.Tabs[string]{
								TestID: "usage-tabs",
								OptionsFunc: func() []ui.Option[string] {
									return []ui.Option[string]{
										{Value: state.UsageTabQuotas, Label: locales.UsageTabQuotas(cx), TestID: "usage-tab-quotas"},
										{Value: state.UsageTabResources, Label: locales.UsageTabResources(cx), TestID: "usage-tab-resources"},
									}
								},
								Value:    tab.Get,
								OnChange: tab.Set,
							},
							motion.IconButton{
								TestID:    "usage-refresh-btn",
								Icon:      lucide.RefreshCw,
								Size:      28,
								LabelFunc: func() string { return locales.UsageRefresh(cx) },
								OnPress:   refresh,
							},
						},
					},
					core.Scroll{
						StyleFunc: func() core.Style {
							return core.Style{MaxHeight: core.Pt(max(240, cx.Env().Window().Height-240))}
						},
						Children: []core.Node{
							motion.Reveal{
								When: func() bool { return tab.Get() == state.UsageTabResources },
								Then: func(cx *core.Scope) core.Node { return usageview.Resources(cx, app) },
								Else: func(cx *core.Scope) core.Node { return usageQuotas(cx, app) },
							},
						},
					},
				},
			},
		},
	}
}

// usageSheet is Usage on a phone.
func usageSheet(cx *core.Scope, app *state.AppState, refresh func()) core.Node {
	colors, tab := phone.ColorsOf(cx), app.Resources.UsageTab
	title := func() string { return locales.UsageTitle(cx) }
	return phone.Sheet{TestID: "usage-modal", Open: app.UsageOpen.Get, OnClose: func() { app.UsageOpen.Set(false) }, Title: title, NoTitle: true, Children: []core.Node{
		core.View{TestID: "screen-usage", Style: core.Style{Gap: 12, Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 16}}, StyleFunc: func() core.Style {
			// The tabs stay under the finger that switches them.
			return core.Style{MinHeight: core.Pt(cx.Env().Window().Height * .75)}
		}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(phone.Target), Margin: core.Edges{Right: -12}}, Children: []core.Node{
				core.Text{Role: core.RoleHeader, ContentFunc: title, MaxLines: 1, Style: phone.TypeName.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}), StyleFunc: theme.Colored(colors.Text)},
				phone.IconButton{TestID: "usage-refresh-btn", Icon: lucide.RefreshCw, Label: func() string { return locales.UsageRefresh(cx) }, OnPress: refresh},
			}},
			core.View{TestID: "usage-tabs", Children: []core.Node{phone.Segments(cx, "usage-tab-", []string{state.UsageTabQuotas, state.UsageTabResources}, func(v string) string {
				if v == state.UsageTabResources {
					return locales.UsageTabResources(cx)
				}
				return locales.UsageTabQuotas(cx)
			}, func(v string) string { return v }, tab.Get, func(v string) { tab.Set(v) })}},
			core.Show{When: func() bool { return tab.Get() == state.UsageTabResources }, Then: func(cx *core.Scope) core.Node { return usageview.Resources(cx, app) }, Else: func(cx *core.Scope) core.Node { return usageQuotas(cx, app) }},
		}},
	}}
}

// usageQuotas is the Quotas tab: provider quota windows, token totals and recorded spend.
func usageQuotas(cx *core.Scope, app *state.AppState) core.Node {
	colors, compact := ui.ColorsOf(cx), compactMemo(cx)
	return core.View{
		Style: core.Style{Gap: 16},
		Children: []core.Node{
			core.Show{When: func() bool { return !compact.Get() }, Then: func(cx *core.Scope) core.Node {
				return theme.Textf(func() string { return locales.UsageSubtitle(cx) }, 12.5, ui.Regular, colors.Muted)
			}},
			// Summary strip
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 12},
				Children: []core.Node{
					usageStatCard(cx, colors, func() string { return locales.UsageTotalSessions(cx) }, func() string {
						tot := 0
						for _, s := range app.UsageSnapshots.Get() {
							tot += s.Sessions
						}
						return fmt.Sprintf("%d", tot)
					}),
					usageStatCard(cx, colors, func() string { return locales.UsageTotalTokens(cx) }, func() string {
						var tot int64
						for _, s := range app.UsageSnapshots.Get() {
							tot += s.InputTokens + s.OutputToken
						}
						return fmt.Sprintf("%d", tot)
					}),
					usageStatCard(cx, colors, func() string { return locales.UsageRecordedSpend(cx) }, func() string {
						var tot float64
						for _, s := range app.UsageSnapshots.Get() {
							tot += s.CostUSD
						}
						return fmt.Sprintf("$%.4f", tot)
					}),
				},
			},
			core.Show{
				When: func() bool { return len(app.UsageSnapshots.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return centeredEmpty(cx, "observatory", func() string { return locales.UsageNoSources(cx) },
						motion.Action{
							TextFunc: func() string { return locales.UsageRefresh(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							OnPress:  func() { app.RefreshUsage(true) },
						})
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 12},
						Children: []core.Node{
							core.Each(app.UsageSnapshots.Get, func(u protocol.UsageSnapshot) string { return u.Provider },
								func(cx *core.Scope, item func() protocol.UsageSnapshot, _ func() int) core.Node {
									return usageCard(cx, app, colors, item)
								}),
						},
					}
				},
			},
		},
	}
}

func usageStatCard(cx *core.Scope, colors ui.Colors, label, value func() string) core.Node {
	compact := compactMemo(cx)
	return core.View{
		Style: core.Style{
			FlexGrow: 1,
			Gap:      4,
		},
		StyleFunc: func() core.Style {
			if compact.Get() {
				return core.Style{MinWidth: core.Pt(80)}
			}
			return core.Style{MinWidth: core.Pt(160), Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Background: colors.Surface(), BorderColor: colors.Border()}
		},
		Children: []core.Node{
			theme.Textf(label, 11.5, ui.Regular, colors.Muted),
			theme.Textf(value, 18, ui.Semibold, colors.Text),
		},
	}
}

func usageCard(cx *core.Scope, app *state.AppState, colors ui.Colors, item func() protocol.UsageSnapshot) core.Node {
	compact := compactMemo(cx)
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
			Gap: 10,
		},
		StyleFunc: func() core.Style {
			if compact.Get() {
				return core.Style{Padding: core.Symmetric(12, 0), Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: colors.Line()}}
			}
			return core.Style{Padding: core.All(14), CornerRadius: 10, BorderWidth: 1, Background: colors.Surface(), BorderColor: colors.Border()}
		},
		Children: []core.Node{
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
							theme.ProviderMark{Provider: u.Provider, Extends: app.ProviderExtends(u.Provider), Size: 16},
							theme.Textf(func() string { return item().Label }, 14, ui.Semibold, colors.Text),
							core.Show{
								When: func() bool { return item().Plan != "" },
								Then: func(cx *core.Scope) core.Node {
									return motion.Badge{TextFunc: func() string { return usageview.PlanLabel(cx, item().Plan) }}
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
									return theme.Textf(func() string { return fmt.Sprintf("$%.4f", item().CostUSD) }, 12.5, ui.Medium, colors.Text)
								},
							},
							core.Show{When: compact.Get, Then: func(cx *core.Scope) core.Node {
								return phone.Label(func() string { return usageview.StatusLabel(cx, item().Status) }, phone.TypeMeta, colors.Muted, 1)
							}, Else: func(cx *core.Scope) core.Node {
								return motion.Badge{TextFunc: func() string { return usageview.StatusLabel(cx, item().Status) }}
							}},
						},
					},
				},
			},
			core.Show{
				When: func() bool { return usageview.HasWindows(item()) },
				Then: func(cx *core.Scope) core.Node { return usageview.Windows(cx, app, item, true) },
			},
			core.Show{
				When: func() bool { return item().UsedPercent > 0 && !usageview.HasWindows(item()) },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									theme.Textf(func() string {
										if item().ResetAt != "" {
											return item().ResetAt
										}
										return locales.UsageTitle(cx)
									}, 12, ui.Regular, colors.Muted),
									theme.Textf(func() string { return fmt.Sprintf("%.1f%%", item().UsedPercent) }, 12, ui.Medium, colors.Text),
								},
							},
							ui.Progress{
								Value: func() float32 { return float32(item().UsedPercent / 100.0) },
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return len(usageChipMetrics(item())) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8},
						Children: []core.Node{
							core.Each(func() []protocol.UsageMetric { return usageChipMetrics(item()) }, func(m protocol.UsageMetric) string { return m.Label },
								func(cx *core.Scope, mFn func() protocol.UsageMetric, _ func() int) core.Node {
									return core.View{
										StyleFunc: func() core.Style {
											if compact.Get() {
												return core.Style{Margin: core.Edges{Right: 6}}
											}
											return core.Style{Padding: core.Symmetric(4, 8), CornerRadius: 6, BorderWidth: 1, Background: colors.Inset(), BorderColor: colors.Line()}
										},
										Children: []core.Node{
											theme.Textf(func() string { return usageview.FormatMetricValue(mFn()) }, 11.5, ui.Regular, colors.Text),
										},
									}
								}),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return item().Error != "" },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return usageview.ErrorText(cx, item()) }, 12, ui.Regular, colors.Muted)
				},
			},
		},
	}
}

// usageChipMetrics are the metrics shown as chips: counters, spend and balances, and percent metrics of sources that do not report windows.
func usageChipMetrics(u protocol.UsageSnapshot) []protocol.UsageMetric {
	var out []protocol.UsageMetric
	for _, m := range u.Metrics {
		if !state.IsUsageWindow(m) {
			out = append(out, m)
		}
	}
	return out
}
