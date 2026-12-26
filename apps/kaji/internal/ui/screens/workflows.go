package screens

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uieditor "github.com/nsgo-dev/nsgo/ui/editor"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const starterWorkflowYAML = `name: Review & Test Pipeline
description: Run tests in shell, then ask a session to summarize any issues.
variables:
  branch: main
steps:
  - id: test
    name: Run Tests
    kind: shell
    command: echo "Checking workspace on {{branch}}"
  - id: summarize
    name: Session Summary
    kind: session
    provider: demo
    prompt: "Summarize this build output: {{steps.test.output}}"
`

const gateWorkflowYAML = `name: Release with Human Approval
description: Verify build, pause for human approval gate, then finalize release.
trigger: manual
steps:
  - id: check
    name: Build Check
    kind: shell
    command: echo "build-ok"
  - id: approval
    name: Release Gate
    kind: gate
    prompt: "Build result is '{{steps.check.output}}'. Proceed with release?"
    choices: ["Approve", "Reject"]
  - id: release
    name: Finalize Release
    kind: shell
    command: echo "Released after {{steps.approval.output}}"
`

const machineWorkflowYAML = `id: release-review
name: Release Review Loop
description: Check the build, ask for a release decision, and loop back on requested changes.
initial: check
inputs:
  version:
    type: string
    default: "1.4.0"
states:
  check:
    kind: shell
    command: echo '{"outcome":"green","tests":"128 passed"}'
    max_loops: 3
    on:
      green: review
      red: failed
      max_loops_exceeded: failed
  review:
    kind: gate
    title: "Ship ${{ inputs.version }}?"
    summary: "Tests: ${{ steps.check.outputs.tests }}"
    recommended: ship
    choices:
      - id: ship
        label: Ship
      - id: changes
        label: Request changes
    on:
      ship:
        terminal: done
        reason: "Released ${{ inputs.version }}"
      changes: check
`

// gateButtons returns a pending gate's choices with display labels, preferring the declared options of a state-machine gate.
func gateButtons(g *protocol.WorkflowGateState) []protocol.WorkflowGateChoice {
	if g == nil {
		return nil
	}
	if len(g.Options) > 0 {
		return g.Options
	}
	out := make([]protocol.WorkflowGateChoice, 0, len(g.Choices))
	for _, c := range g.Choices {
		out = append(out, protocol.WorkflowGateChoice{ID: c, Label: c})
	}
	return out
}

// workflowsTab is Automations' Workflows tab, its actions and its body: a YAML workflow authoring studio, one-click runner, interactive approval gates, and live run history.
func workflowsTab(cx *core.Scope, app *state.AppState) (actions, body core.Node) {
	colors := ui.ColorsOf(cx)
	yamlDraft := core.NewSignal(cx, starterWorkflowYAML)
	showEditor := core.NewSignal(cx, false)
	// editingID is the saved workflow the editor holds, "" for a new one; saving keeps that id so an edit updates the workflow instead of adding a copy.
	editingID := core.NewSignal(cx, "")
	openDraft := func(src, id string) {
		yamlDraft.Set(src)
		editingID.Set(id)
	}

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
		id := editingID.GetUntracked()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{ID: id, YAMLSource: src, Cwd: cwd})
			app.Scope.Post(func() {
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				showEditor.Set(false)
				app.NotifyInfo(wf.Name)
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
				// The daemon's push events may already have delivered a newer state of the run (e.g. waiting at its gate); the reply only adds a run the list lacks.
				if !slices.ContainsFunc(app.WorkflowRuns.GetUntracked(), func(r protocol.WorkflowRun) bool { return r.ID == run.ID }) {
					app.UpsertWorkflowRun(run)
				}
			})
		}()
	}

	resolveGate := func(runID, choice, note string) {
		cl := app.Client()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := cl.ResolveWorkflowGateWithNote(ctx, runID, choice, strings.TrimSpace(note), ""); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
			}
		}()
	}

	compact := compactMemo(cx)
	actions = core.View{
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 6},
		StyleFunc: func() core.Style {
			if compact.Get() {
				return core.Style{JustifyContent: core.JustifyStart}
			}
			return core.Style{}
		},
		Children: []core.Node{
			motion.Action{
				TestID:   "workflow-machine-sample-btn",
				TextFunc: func() string { return locales.WorkflowsNewMachineSample(cx) },
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress: func() {
					openDraft(machineWorkflowYAML, "")
					showEditor.Set(true)
				},
			},
			motion.Action{
				TestID:   "workflow-gate-sample-btn",
				TextFunc: func() string { return locales.WorkflowsNewGateSample(cx) },
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress: func() {
					openDraft(gateWorkflowYAML, "")
					showEditor.Set(true)
				},
			},
			motion.Action{
				TestID:   "workflow-new-btn",
				TextFunc: func() string { return locales.WorkflowsNewSample(cx) },
				Icon:     lucide.Plus,
				Variant:  ui.ButtonPrimary,
				Size:     ui.SizeSmall,
				OnPress: func() {
					openDraft(starterWorkflowYAML, "")
					showEditor.Update(func(v bool) bool { return !v })
				},
			},
		},
	}
	return actions, core.View{
		TestID: "screen-workflows",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style:     core.Style{AlignItems: core.AlignCenter},
						StyleFunc: compactPadding(compact, core.All(24)),
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(800), Gap: 20},
								Children: []core.Node{
									theme.Textf(func() string { return locales.WorkflowsSubtitle(cx) }, 12.5, ui.Regular, colors.Muted),
									// YAML Authoring Editor
									motion.Reveal{
										When: showEditor.Get,
										Then: func(cx *core.Scope) core.Node {
											return motion.FormSection{
												TitleFunc: func() string { return locales.WorkflowsEditorTitle(cx) },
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
																		TestID:     "workflow-yaml-editor",
																		Value:      yamlDraft.Get,
																		OnChange:   yamlDraft.Set,
																		Language:   "yaml",
																		Label:      locales.WorkflowsEditorTitle(cx),
																		FontFamily: app.CodeFamily(),
																		Style:      core.Style{FlexGrow: 1},
																	},
																},
															},
															core.View{
																Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
																Children: []core.Node{
																	motion.Action{
																		TextFunc: func() string { return locales.ActionCancel(cx) },
																		Variant:  ui.ButtonGhost,
																		Size:     ui.SizeSmall,
																		OnPress:  func() { showEditor.Set(false) },
																	},
																	motion.Action{
																		TestID:   "workflow-save-btn",
																		TextFunc: func() string { return locales.WorkflowsSave(cx) },
																		Icon:     lucide.Save,
																		Variant:  ui.ButtonPrimary,
																		Size:     ui.SizeSmall,
																		OnPress:  saveWorkflow,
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
									motion.FormSection{
										TitleFunc: func() string { return locales.WorkflowsSaved(cx) },
										Children: []core.Node{
											core.Show{
												When: func() bool { return len(app.Workflows.Get()) == 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Style: core.Style{Padding: core.All(20), AlignItems: core.AlignCenter, Gap: 8},
														Children: []core.Node{
															core.Show{When: func() bool { return !compact.Get() }, Then: func(*core.Scope) core.Node { return motion.Miniature("pane-scripts", 128, 128) }},
															theme.Textf(func() string { return locales.WorkflowsEmpty(cx) }, 13, ui.Regular, colors.Muted),
															motion.Action{
																TextFunc: func() string { return locales.WorkflowsNewSample(cx) },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																OnPress: func() {
																	openDraft(starterWorkflowYAML, "")
																	showEditor.Set(true)
																},
															},
														},
													}
												},
												Else: func(cx *core.Scope) core.Node {
													return core.Each(app.Workflows.Get, func(w protocol.WorkflowSpec) string { return w.ID },
														func(cx *core.Scope, item func() protocol.WorkflowSpec, _ func() int) core.Node {
															wf := item()
															return motion.FormRow{
																TitleFunc: func() string { return item().Name },
																DetailFunc: func() string {
																	w := item()
																	trig := w.Trigger
																	if trig == "" {
																		trig = "manual"
																	}
																	if len(w.States) > 0 {
																		return fmt.Sprintf("%s · %s · %s", locales.WorkflowsStatesCount(cx, len(w.States)), trig, w.Description)
																	}
																	return fmt.Sprintf("%d steps · %s · %s", len(w.Steps), trig, w.Description)
																},
																Control: motion.Under{Node: core.View{
																	Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
																	Children: []core.Node{
																		motion.Action{
																			TestID:   "wf-run-" + wf.ID,
																			TextFunc: func() string { return locales.WorkflowsRunNow(cx) },
																			Icon:     lucide.Play,
																			Variant:  ui.ButtonPrimary,
																			Size:     ui.SizeSmall,
																			OnPress:  func() { runWorkflow(wf.ID) },
																		},
																		motion.IconButton{
																			Icon:      lucide.Pencil,
																			Size:      26,
																			LabelFunc: func() string { return locales.WorkflowsEditorTitle(cx) },
																			OnPress: func() {
																				// A workflow saved without YAML (e.g. steps over MCP) has no source to edit; binding its id would overwrite it with the unrelated draft.
																				if item().YAMLSource != "" {
																					openDraft(item().YAMLSource, item().ID)
																				}
																				showEditor.Set(true)
																			},
																		},
																		motion.IconButton{
																			Icon:      lucide.Trash,
																			Size:      26,
																			LabelFunc: func() string { return locales.ActionDelete(cx) },
																			OnPress: func() {
																				cl := app.Client()
																				if cl == nil {
																					return
																				}
																				id := item().ID
																				go func() {
																					ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
																					defer cancel()
																					if err := cl.DeleteWorkflow(ctx, id); err != nil {
																						app.Scope.Post(func() { app.NotifyError(err.Error()) })
																					}
																					app.RefreshWorkflows()
																				}()
																			},
																		},
																	},
																}},
															}
														})
												},
											},
										},
									},

									// Execution Runs History (with live human approval gate controls!)
									core.Show{
										When: func() bool { return len(app.WorkflowRuns.Get()) > 0 },
										Then: func(cx *core.Scope) core.Node {
											return motion.FormSection{
												TitleFunc: func() string { return locales.WorkflowsRunsTitle(cx) },
												Children: []core.Node{
													core.Each(app.WorkflowRuns.Get, func(r protocol.WorkflowRun) string { return r.ID },
														func(cx *core.Scope, item func() protocol.WorkflowRun, _ func() int) core.Node {
															gateNote := core.NewSignal(cx, "")
															return core.View{
																Style: core.Style{Padding: core.All(12), Borders: core.Edges{Bottom: 1}, Gap: 8},
																StyleFunc: func() core.Style {
																	return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
																},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
																		Children: []core.Node{
																			theme.Textf(func() string {
																				r := item()
																				return fmt.Sprintf("%s · %s", r.Name, r.StartedAt.Local().Format("15:04:05"))
																			}, 13, ui.Medium, colors.Text),
																			core.View{
																				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
																				Children: []core.Node{
																					core.Show{
																						When: func() bool { return item().CurrentState != "" && item().FinishedAt == nil },
																						Then: func(cx *core.Scope) core.Node {
																							return motion.Badge{TextFunc: func() string { return item().CurrentState }, Variant: ui.BadgeAccent}
																						},
																					},
																					motion.Badge{TextFunc: func() string { return item().Status }},
																					core.Show{
																						When: func() bool {
																							st := item().Status
																							return st == "running" || st == "waiting_gate"
																						},
																						Then: func(cx *core.Scope) core.Node {
																							return motion.Action{
																								TextFunc: func() string { return locales.WorkflowsCancel(cx) },
																								Variant:  ui.ButtonGhost,
																								Size:     ui.SizeSmall,
																								OnPress: func() {
																									cl := app.Client()
																									if cl == nil {
																										return
																									}
																									runID := item().ID
																									go func() {
																										ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
																										defer cancel()
																										_ = cl.CancelWorkflowRun(ctx, runID)
																									}()
																								},
																							}
																						},
																					},
																				},
																			},
																		},
																	},
																	// Pending human approval gate prompt + choice buttons
																	core.Show{
																		When: func() bool { return item().PendingGate != nil },
																		Then: func(cx *core.Scope) core.Node {
																			return core.View{
																				TestID: "workflow-gate-card",
																				Style: core.Style{
																					Padding:      core.All(10),
																					CornerRadius: 8,
																					BorderWidth:  1,
																					Gap:          8,
																				},
																				StyleFunc: func() core.Style {
																					return core.Style{Background: colors.Inset(), BorderColor: theme.StatusWarning(cx.Dark())}
																				},
																				Children: []core.Node{
																					theme.Textf(func() string {
																						if g := item().PendingGate; g != nil {
																							return locales.WorkflowsGateWaiting(cx) + ": " + g.Prompt
																						}
																						return ""
																					}, 12.5, ui.Medium, colors.Text),
																					core.Show{
																						When: func() bool { g := item().PendingGate; return g != nil && g.Summary != "" },
																						Then: func(cx *core.Scope) core.Node {
																							return theme.Textf(func() string {
																								if g := item().PendingGate; g != nil {
																									return g.Summary
																								}
																								return ""
																							}, 12, ui.Regular, colors.Muted)
																						},
																					},
																					core.View{
																						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
																						Children: []core.Node{
																							core.Each(func() []protocol.WorkflowGateChoice { return gateButtons(item().PendingGate) }, func(c protocol.WorkflowGateChoice) string { return c.ID },
																								func(cx *core.Scope, cFn func() protocol.WorkflowGateChoice, _ func() int) core.Node {
																									choice := cFn()
																									variant := ui.ButtonOutline
																									g := item().PendingGate
																									low := strings.ToLower(choice.ID)
																									switch {
																									case g != nil && g.Recommended != "":
																										if g.Recommended == choice.ID {
																											variant = ui.ButtonPrimary
																										}
																									case low != "reject" && low != "deny" && low != "cancel":
																										variant = ui.ButtonPrimary
																									}
																									return motion.Action{
																										TestID:  "wf-gate-choice-" + low,
																										Text:    choice.Label,
																										Variant: variant,
																										Size:    ui.SizeSmall,
																										OnPress: func() { resolveGate(item().ID, choice.ID, gateNote.GetUntracked()) },
																									}
																								}),
																							core.View{
																								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(120)},
																								Children: []core.Node{motion.Input{
																									TestID:          "wf-gate-note",
																									Value:           gateNote.Get,
																									OnChange:        gateNote.Set,
																									PlaceholderFunc: func() string { return locales.WorkflowsGateNote(cx) },
																									LabelFunc:       func() string { return locales.WorkflowsGateNote(cx) },
																								}},
																							},
																						},
																					},
																				},
																			}
																		},
																	},
																	core.Each(func() []protocol.WorkflowStepRun { return item().Steps },
																		func(s protocol.WorkflowStepRun) string { return fmt.Sprintf("%s@%d", s.StepID, s.StartedAt.UnixNano()) },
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
																							case "running", "waiting":
																								return core.Style{Background: theme.DotRunning(cx.Dark())}
																							default:
																								return core.Style{Background: colors.Faint()}
																							}
																						},
																					},
																					theme.Textf(func() string {
																						st := sFn()
																						name := st.Name
																						if st.Attempt > 1 {
																							name = fmt.Sprintf("%s #%d", st.Name, st.Attempt)
																						}
																						if st.Outcome != "" {
																							name += " → " + st.Outcome
																						}
																						// One line per step: a multi-line output (a session's Markdown reply) would otherwise wrap the row around its status dot.
																						out := strings.Join(strings.Fields(st.Output), " ")
																						if r := []rune(out); len(r) > 80 {
																							out = string(r[:80]) + "…"
																						}
																						if out != "" {
																							return fmt.Sprintf("%s (%s): %s", name, st.Kind, out)
																						}
																						return fmt.Sprintf("%s (%s) · %s", name, st.Kind, st.Status)
																					}, 12, ui.Regular, colors.Muted),
																				},
																			}
																		}),
																	// Terminal reason, failure, and published outputs of a finished run.
																	core.Show{
																		When: func() bool { return runFooter(item()) != "" },
																		Then: func(cx *core.Scope) core.Node {
																			return theme.Textf(func() string { return runFooter(item()) }, 12, ui.Regular, func() core.Color {
																				if item().Status == "failed" {
																					return theme.StatusDanger(cx.Dark())
																				}
																				return colors.Muted()
																			})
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
							},
						},
					},
				},
			},
		},
	}
}

// runFooter summarizes a finished run: its terminal reason or error, then its published outputs.
func runFooter(r protocol.WorkflowRun) string {
	if r.FinishedAt == nil {
		return ""
	}
	var parts []string
	switch {
	case r.TerminalReason != "":
		parts = append(parts, r.TerminalReason)
	case r.Error != "":
		parts = append(parts, r.Error)
	}
	keys := make([]string, 0, len(r.Outputs))
	for k := range r.Outputs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s: %v", k, r.Outputs[k]))
	}
	return strings.Join(parts, " · ")
}
