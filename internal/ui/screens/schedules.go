package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// SchedulesScreen manages cron-based scheduled coding agents and their execution logs.
func SchedulesScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	showForm := core.NewSignal(cx, false)
	nameVal := core.NewSignal(cx, "")
	cronVal := core.NewSignal(cx, "0 9 * * 1-5")
	cwdVal := core.NewSignal(cx, "")
	providerVal := core.NewSignal(cx, "demo")
	promptVal := core.NewSignal(cx, "")

	createSchedule := func() {
		cl := app.Client()
		if cl == nil {
			return
		}
		sc := protocol.Schedule{
			Name:     strings.TrimSpace(nameVal.GetUntracked()),
			Cron:     strings.TrimSpace(cronVal.GetUntracked()),
			Cwd:      strings.TrimSpace(cwdVal.GetUntracked()),
			Provider: providerVal.GetUntracked(),
			Prompt:   strings.TrimSpace(promptVal.GetUntracked()),
		}
		if sc.Name == "" || sc.Prompt == "" {
			app.NotifyError("Name and prompt are required")
			return
		}
		if sc.Cwd == "" {
			if ws := app.SelectedWorkspace(); ws != nil {
				sc.Cwd = ws.Cwd
				sc.WorkspaceID = ws.ID
			}
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := cl.CreateSchedule(ctx, sc); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				showForm.Set(false)
				nameVal.Set("")
				promptVal.Set("")
				app.NotifyInfo("Created schedule")
			})
			app.RefreshAll()
		}()
	}

	return core.View{
		TestID: "screen-schedules",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Clock, func() string { return locales.SchedulesTitle(cx) },
				ui.Button{
					TestID:   "schedules-new-btn",
					TextFunc: func() string { return locales.SchedulesCreate(cx) },
					Icon:     lucide.Plus,
					Variant:  ui.ButtonSecondary,
					Size:     ui.SizeSmall,
					OnPress:  func() { showForm.Update(func(v bool) bool { return !v }) },
				}),
			core.Scroll{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720), Gap: 20},
								Children: []core.Node{
									// Inline create schedule card
									core.Show{
										When: showForm.Get,
										Then: func(cx *core.Scope) core.Node {
											return ui.FormSection{
												TitleFunc: func() string { return locales.SchedulesCreate(cx) },
												Children: []core.Node{
													ui.FormRow{
														TitleFunc: func() string { return locales.ProjectsName(cx) },
														Control: core.View{
															Style: core.Style{Width: core.Pt(280)},
															Children: []core.Node{
																ui.Input{TestID: "sched-name", Value: nameVal.Get, OnChange: nameVal.Set, Placeholder: "Daily security review", Label: "Schedule name"},
															},
														},
													},
													ui.FormRow{
														TitleFunc: func() string { return locales.SchedulesCron(cx) },
														Control: core.View{
															Style: core.Style{Width: core.Pt(280)},
															Children: []core.Node{
																ui.Input{TestID: "sched-cron", Value: cronVal.Get, OnChange: cronVal.Set, Placeholder: "0 9 * * 1-5", Label: "Cron expression"},
															},
														},
													},
													ui.FormRow{
														TitleFunc: func() string { return locales.SchedulesPrompt(cx) },
														Control: core.View{
															Style: core.Style{Width: core.Pt(280)},
															Children: []core.Node{
																ui.Input{TestID: "sched-prompt", Value: promptVal.Get, OnChange: promptVal.Set, Multiline: true, Placeholder: "Run tests and report regressions", Label: "Prompt"},
															},
														},
													},
													core.View{
														Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
														Children: []core.Node{
															ui.Button{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { showForm.Set(false) }},
															ui.Button{TestID: "sched-create-submit", TextFunc: func() string { return locales.ActionCreate(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: createSchedule},
														},
													},
												},
											}
										},
									},

									core.Show{
										When: func() bool { return len(app.Schedules.Get()) == 0 && !showForm.Get() },
										Then: func(cx *core.Scope) core.Node {
											return centeredEmpty(cx, lucide.Clock, func() string { return locales.SchedulesEmpty(cx) },
												ui.Button{
													TextFunc: func() string { return locales.SchedulesCreate(cx) },
													Variant:  ui.ButtonGhost,
													OnPress:  func() { showForm.Set(true) },
												})
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Gap: 10},
												Children: []core.Node{
													core.Each(app.Schedules.Get, func(sc protocol.Schedule) string { return sc.ID },
														func(cx *core.Scope, item func() protocol.Schedule, _ func() int) core.Node {
															return core.View{
																Style: core.Style{Padding: core.All(14), CornerRadius: 10, BorderWidth: 1, Gap: 8},
																StyleFunc: func() core.Style {
																	return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
																},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Gap: 2, FlexGrow: 1},
																				Children: []core.Node{
																					core.View{
																						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
																						Children: []core.Node{
																							ui.Textf(func() string { return item().Name }, 14, ui.Medium, colors.Text),
																							ui.Badge{TextFunc: func() string { return item().Cron }},
																						},
																					},
																					core.Text{
																						ContentFunc: func() string { return item().Prompt },
																						MaxLines:    2,
																						Style:       core.Style{FontSize: 12.5},
																						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
																					},
																				},
																			},
																			core.View{
																				Style: core.Style{Direction: core.Row, Gap: 6, FlexShrink: core.NoShrink},
																				Children: []core.Node{
																					ui.Button{
																						TextFunc: func() string { return locales.NavSessions(cx) },
																						Icon:     lucide.ClockFading,
																						Variant:  ui.ButtonGhost,
																						Size:     ui.SizeSmall,
																						OnPress: func() {
																							app.LoadScheduleRuns(item().ID)
																						},
																					},
																					ui.Button{
																						TextFunc: func() string { return locales.SchedulesRunNow(cx) },
																						Icon:     lucide.Play,
																						Variant:  ui.ButtonSecondary,
																						Size:     ui.SizeSmall,
																						OnPress: func() {
																							cl := app.Client()
																							if cl == nil {
																								return
																							}
																							id := item().ID
																							go func() {
																								ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
																								defer cancel()
																								if _, err := cl.RunScheduleOnce(ctx, id); err != nil {
																									app.Scope.Post(func() { app.NotifyError(err.Error()) })
																									return
																								}
																								app.LoadScheduleRuns(id)
																								app.Scope.Post(func() { app.NotifyInfo("Triggered schedule") })
																							}()
																						},
																					},
																					ui.Button{
																						TextFunc: func() string {
																							if item().Paused {
																								return locales.SchedulesResume(cx)
																							}
																							return locales.SchedulesPause(cx)
																						},
																						Variant: ui.ButtonOutline,
																						Size:    ui.SizeSmall,
																						OnPress: func() {
																							cl := app.Client()
																							if cl == nil {
																								return
																							}
																							sc := item()
																							sc.Paused = !sc.Paused
																							go func() {
																								ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
																								defer cancel()
																								_, _ = cl.UpdateSchedule(ctx, sc)
																								app.RefreshAll()
																							}()
																						},
																					},
																					ui.IconButton{
																						Icon:      lucide.Trash,
																						Size:      28,
																						LabelFunc: func() string { return locales.SchedulesDelete(cx) },
																						OnPress: func() {
																							cl := app.Client()
																							if cl == nil {
																								return
																							}
																							id := item().ID
																							go func() {
																								ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
																								defer cancel()
																								_ = cl.DeleteSchedule(ctx, id)
																								app.RefreshAll()
																							}()
																						},
																					},
																				},
																			},
																		},
																	},
																},
															}
														}),
													core.Show{
														When: func() bool { return len(app.ScheduleRuns.Get()) > 0 },
														Then: func(cx *core.Scope) core.Node {
															return ui.FormSection{
																TitleFunc: func() string { return locales.NavSessions(cx) },
																Children: []core.Node{
																	core.Each(app.ScheduleRuns.Get, func(r protocol.ScheduleRun) string { return r.ID },
																		func(cx *core.Scope, rItem func() protocol.ScheduleRun, _ func() int) core.Node {
																			r := rItem()
																			return ui.FormRow{
																				Title:  r.StartedAt.Format("2006-01-02 15:04:05"),
																				Detail: r.Error,
																				Control: ui.Badge{
																					Text: r.Status,
																				},
																			}
																		}),
																},
															}
														},
													},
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
