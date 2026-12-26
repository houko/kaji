package screens

import (
	"cmp"
	"slices"
	"strconv"
	"time"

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

// UsageDialog shows over the current destination of a wide window while UsageOpen is on: multi-provider quota utilization windows, token totals, and USD spend, and on its Resources tab the memory and CPU of every session, terminal and script. Closing it leaves the user where they were. The compact layout has a page of it (PhoneUsage).
func UsageDialog(cx *core.Scope, app *state.AppState) core.Node {
	compact := phoneLayout(cx, app)
	cx.Effect(func() {
		if app.UsageOpen.Get() {
			cx.Untrack(func() { app.RefreshUsage(false) })
		}
	})
	return core.Show{When: func() bool { return !compact.Get() }, Then: func(cx *core.Scope) core.Node { return usageDialog(cx, app, func() { refreshUsage(app) }) }}
}

// refreshUsage reads what the open tab shows again.
func refreshUsage(app *state.AppState) {
	switch app.Resources.UsageTab.GetUntracked() {
	case state.UsageTabResources:
		app.Resources.RefreshSnapshot()
	case state.UsageTabHistory:
		app.Resources.History.Refresh()
	default:
		app.RefreshUsage(true)
	}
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
						switch tab.Get() {
						case state.UsageTabResources:
							label = locales.UsageTabResources(cx)
						case state.UsageTabHistory:
							label = locales.UsageTabHistory(cx)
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
										{Value: state.UsageTabHistory, Label: locales.UsageTabHistory(cx), TestID: "usage-tab-history"},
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
								Else: func(cx *core.Scope) core.Node {
									return motion.Reveal{
										When: func() bool { return tab.Get() == state.UsageTabHistory },
										Then: func(cx *core.Scope) core.Node { return usageview.History(cx, app) },
										Else: func(cx *core.Scope) core.Node { return usageQuotas(cx, app) },
									}
								},
							},
						},
					},
				},
			},
		},
	}
}

// usageQuotas is the Quotas tab: provider quota windows, token totals and recorded spend.
func usageQuotas(cx *core.Scope, app *state.AppState) core.Node {
	colors, compact := ui.ColorsOf(cx), compactMemo(cx)
	now := usageview.MinuteClock(cx)
	app.KeepUsageFresh(cx, now)
	type usageTotals struct {
		sessions int
		tokens   int64
		costUSD  float64
		empty    bool
	}
	totals := core.NewMemo(cx, func() usageTotals {
		snaps := app.UsageSnapshots.Get()
		t := usageTotals{empty: len(snaps) == 0}
		for i := range snaps {
			s := &snaps[i]
			t.sessions += s.Sessions
			t.tokens += s.InputTokens + s.OutputToken
			t.costUSD += s.CostUSD
		}
		return t
	})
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
					usageStatCard(colors, compact.Get, func() string { return locales.UsageTotalSessions(cx) }, func() string {
						return strconv.Itoa(totals.Get().sessions)
					}),
					usageStatCard(colors, compact.Get, func() string { return locales.UsageTotalTokens(cx) }, func() string {
						return usageview.CompactTokens(totals.Get().tokens)
					}),
					usageStatCard(colors, compact.Get, func() string { return locales.UsageRecordedSpend(cx) }, func() string {
						return usageview.Spend(totals.Get().costUSD)
					}),
				},
			},
			core.Show{
				When: func() bool { return totals.Get().empty },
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
							core.EachFunc(app.UsageSnapshots.Get, func(u protocol.UsageSnapshot) string { return u.Provider }, equalUsageSnapshot,
								func(cx *core.Scope, item func() protocol.UsageSnapshot, _ func() int) core.Node {
									return usageCardWith(cx, app, colors, compact.Get, item, now.Get)
								}),
						},
					}
				},
			},
		},
	}
}

func usageStatCard(colors ui.Colors, compact func() bool, label, value func() string) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow: 1,
			Gap:      4,
		},
		StyleFunc: func() core.Style {
			if compact() {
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

func usageCard(cx *core.Scope, app *state.AppState, colors ui.Colors, item func() protocol.UsageSnapshot, now func() time.Time) core.Node {
	return usageCardWith(cx, app, colors, compactMemo(cx).Get, item, now)
}

func usageCardWith(cx *core.Scope, app *state.AppState, colors ui.Colors, compact func() bool, item func() protocol.UsageSnapshot, now func() time.Time) core.Node {
	u := core.Untracked(cx, item)
	chipMetrics := core.NewMemoFunc(cx, func() []protocol.UsageMetric { return usageChipMetrics(item()) }, slices.Equal)
	statusColor := func() core.Color {
		snap := item()
		switch snap.Status {
		case "ok":
			if snap.UsedPercent >= 90 {
				return theme.StatusDanger(cx.Dark())
			}
			if snap.UsedPercent >= 70 {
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
			if compact() {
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
									return theme.Textf(func() string { return usageview.Spend(item().CostUSD) }, 12.5, ui.Medium, colors.Text)
								},
							},
							core.Show{When: compact, Then: func(cx *core.Scope) core.Node {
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
					total := func() protocol.UsageMetric {
						snap := item()
						return protocol.UsageMetric{UsedPercent: snap.UsedPercent, ResetAt: snap.ResetAt}
					}
					return core.View{
						Style:     core.Style{Gap: 4},
						StyleFunc: func() core.Style { return usageview.KeptStyle(item()) },
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									theme.Textf(func() string {
										return cmp.Or(usageview.ResetLabel(cx, item().ResetAt, now()), locales.UsageTitle(cx))
									}, 12, ui.Regular, colors.Muted),
									theme.Textf(func() string { return usageview.ShareText(cx, total(), now()) }, 12, ui.Medium, colors.Text),
								},
							},
							ui.Progress{
								TestID: "usage-total-" + u.Provider,
								Value:  func() float32 { return float32(usageview.Share(total(), now())) },
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return len(chipMetrics.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style:     core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8},
						StyleFunc: func() core.Style { return usageview.KeptStyle(item()) },
						Children: []core.Node{
							core.Each(chipMetrics.Get, func(m protocol.UsageMetric) string { return m.Label },
								func(cx *core.Scope, mFn func() protocol.UsageMetric, _ func() int) core.Node {
									return core.View{
										StyleFunc: func() core.Style {
											if compact() {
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
					return theme.Textf(func() string { return usageview.FailureNote(cx, item(), now()) }, 12, ui.Regular, colors.Muted)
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
