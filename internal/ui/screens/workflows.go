package screens

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uieditor "github.com/nsgo-dev/nsgo/ui/editor"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/pkg/protocol"
)

const starterWorkflowYAML = `name: Review & Test Pipeline
description: Run tests in shell, then ask an agent to summarize any issues.
variables:
  branch: main
steps:
  - id: test
    name: Run Tests
    kind: shell
    command: echo "Checking workspace on {{branch}}"
  - id: summarize
    name: Agent Summary
    kind: agent
    provider: demo
    prompt: "Summarize this build output: {{steps.test.output}}"
`

// WorkflowsScreen provides a full YAML workflow authoring studio, one-click runner, and live run history.
func WorkflowsScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	yamlDraft := core.NewSignal(cx, starterWorkflowYAML)
	showEditor := core.NewSignal(cx, false)

	saveWorkflow := func() {
		cl := app.Client()
		src := strings.TrimSpace(yamlDraft.GetUntracked())
		if cl == nil || src == "" {
			return
		}
		cwd := ""
		if ws := app.SelectedWorkspace(); ws != nil {
			cwd = ws.Cwd
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{YAMLSource: src, Cwd: cwd})
			app.Scope.Post(func() {
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				showEditor.Set(false)
				app.NotifyInfo("Saved workflow: " + wf.Name)
			})
			app.RefreshWorkflows()
		}()
	}

	runWorkflow := func(wfID string) {
		cl := app.Client()
		if cl == nil {
			return
		}
		cwd := ""
		if ws := app.SelectedWorkspace(); ws != nil {
			cwd = ws.Cwd
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			run, err := cl.RunWorkflow(ctx, wfID, cwd, nil)
			app.Scope.Post(func() {
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				app.UpsertWorkflowRun(run)
				app.NotifyInfo("Started workflow run " + run.ID)
			})
		}()
	}

	return core.View{
		TestID: "screen-workflows",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Workflow, func() string { return "Workflows" },
				ui.Button{
					TestID:  "workflow-new-btn",
					Text:    "New YAML Workflow",
					Icon:    lucide.Plus,
					Variant: ui.ButtonPrimary,
					Size:    ui.SizeSmall,
					OnPress: func() { showEditor.Update(func(v bool) bool { return !v }) },
				}),
			core.Scroll{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(800), Gap: 20},
								Children: []core.Node{
									// YAML Authoring Editor
									core.Show{
										When: showEditor.Get,
										Then: func(cx *core.Scope) core.Node {
											return ui.FormSection{
												Title: "YAML Workflow Editor",
												Children: []core.Node{
													core.View{
														Style: core.Style{Padding: core.All(12), Gap: 10},
														Children: []core.Node{
															core.View{
																Style: core.Style{Height: core.Pt(240), BorderWidth: 1, CornerRadius: 8, Overflow: core.Hidden},
																StyleFunc: func() core.Style {
																	return core.Style{BorderColor: colors.Border()}
																},
																Children: []core.Node{
																	uieditor.Editor{
																		TestID:   "workflow-yaml-editor",
																		Value:    yamlDraft.Get,
																		OnChange: yamlDraft.Set,
																		Language: "yaml",
																		Label:    "Workflow YAML",
																		Style:    core.Style{FlexGrow: 1},
																	},
																},
															},
															core.View{
																Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
																Children: []core.Node{
																	ui.Button{
																		Text:    "Cancel",
																		Variant: ui.ButtonGhost,
																		Size:    ui.SizeSmall,
																		OnPress: func() { showEditor.Set(false) },
																	},
																	ui.Button{
																		TestID:  "workflow-save-btn",
																		Text:    "Save Workflow",
																		Icon:    lucide.Save,
																		Variant: ui.ButtonPrimary,
																		Size:    ui.SizeSmall,
																		OnPress: saveWorkflow,
																	},
																},
															},
														},
													},
												},
											}
										},
									},

									// Saved Workflows List
									ui.FormSection{
										Title: "Saved Workflows",
										Children: []core.Node{
											core.Show{
												When: func() bool { return len(app.Workflows.Get()) == 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Style: core.Style{Padding: core.All(20), AlignItems: core.AlignCenter, Gap: 8},
														Children: []core.Node{
															ui.Text("No YAML workflows yet. Create multi-step agent + shell pipelines.", 13, ui.Regular, colors.Muted),
															ui.Button{
																Text:    "Create Starter Workflow",
																Variant: ui.ButtonSecondary,
																Size:    ui.SizeSmall,
																OnPress: func() { showEditor.Set(true) },
															},
														},
													}
												},
												Else: func(cx *core.Scope) core.Node {
													return core.Each(app.Workflows.Get, func(w protocol.WorkflowSpec) string { return w.ID },
														func(cx *core.Scope, item func() protocol.WorkflowSpec, _ func() int) core.Node {
															wf := item()
															return ui.FormRow{
																TitleFunc: func() string { return item().Name },
																DetailFunc: func() string {
																	w := item()
																	return fmt.Sprintf("%d steps · %s", len(w.Steps), w.Description)
																},
																Control: core.View{
																	Style: core.Style{Direction: core.Row, Gap: 6},
																	Children: []core.Node{
																		ui.Button{
																			TestID:  "wf-run-" + wf.ID,
																			Text:    "Run",
																			Icon:    lucide.Play,
																			Variant: ui.ButtonPrimary,
																			Size:    ui.SizeSmall,
																			OnPress: func() { runWorkflow(wf.ID) },
																		},
																		ui.IconButton{
																			Icon:  lucide.Pencil,
																			Size:  26,
																			Label: "Edit YAML",
																			OnPress: func() {
																				if item().YAMLSource != "" {
																					yamlDraft.Set(item().YAMLSource)
																				}
																				showEditor.Set(true)
																			},
																		},
																		ui.IconButton{
																			Icon:  lucide.Trash,
																			Size:  26,
																			Label: "Delete workflow",
																			OnPress: func() {
																				cl := app.Client()
																				if cl == nil {
																					return
																				}
																				id := item().ID
																				go func() {
																					ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
																					defer cancel()
																					_ = cl.DeleteWorkflow(ctx, id)
																					app.RefreshWorkflows()
																				}()
																			},
																		},
																	},
																},
															}
														})
												},
											},
										},
									},

									// Execution Runs History
									core.Show{
										When: func() bool { return len(app.WorkflowRuns.Get()) > 0 },
										Then: func(cx *core.Scope) core.Node {
											return ui.FormSection{
												Title: "Recent Runs",
												Children: []core.Node{
													core.Each(app.WorkflowRuns.Get, func(r protocol.WorkflowRun) string { return r.ID },
														func(cx *core.Scope, item func() protocol.WorkflowRun, _ func() int) core.Node {
															return core.View{
																Style: core.Style{Padding: core.All(12), Borders: core.Edges{Bottom: 1}, Gap: 6},
																StyleFunc: func() core.Style {
																	return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
																},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
																		Children: []core.Node{
																			ui.Textf(func() string {
																				r := item()
																				return fmt.Sprintf("%s · %s", r.Name, r.StartedAt.Format("15:04:05"))
																			}, 13, ui.Medium, colors.Text),
																			ui.Badge{TextFunc: func() string { return item().Status }},
																		},
																	},
																	core.Each(func() []protocol.WorkflowStepRun { return item().Steps },
																		func(s protocol.WorkflowStepRun) string { return s.StepID },
																		func(cx *core.Scope, sFn func() protocol.WorkflowStepRun, _ func() int) core.Node {
																			return core.View{
																				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
																				Children: []core.Node{
																					core.View{
																						Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
																						StyleFunc: func() core.Style {
																							switch sFn().Status {
																							case "completed":
																								return core.Style{Background: theme.DotSuccess(cx.Dark())}
																							case "failed":
																								return core.Style{Background: theme.DotDanger(cx.Dark())}
																							case "running":
																								return core.Style{Background: theme.DotRunning(cx.Dark())}
																							default:
																								return core.Style{Background: colors.Faint()}
																							}
																						},
																					},
																					ui.Textf(func() string {
																						st := sFn()
																						out := st.Output
																						if len(out) > 80 {
																							out = out[:80] + "…"
																						}
																						if out != "" {
																							return fmt.Sprintf("%s (%s): %s", st.Name, st.Kind, out)
																						}
																						return fmt.Sprintf("%s (%s) · %s", st.Name, st.Kind, st.Status)
																					}, 12, ui.Regular, colors.Muted),
																				},
																			}
																		}),
																},
															}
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
