package workspace

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/diagram"
	"github.com/nsgo-dev/nsgo/base/formula"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// chatPane renders the Paseo agent conversation surface with multi-agent tabs,
// streaming Markdown/Mermaid/Math timeline, collapsible reasoning, tool cards,
// interactive permission prompts, and the full-featured composer.
func chatPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	convState := chat.NewConversationState(cx)

	workspaceAgents := core.NewMemoFunc(cx, func() []protocol.AgentSnapshot {
		wsID := app.SelectedWorkspaceID.Get()
		var out []protocol.AgentSnapshot
		for _, a := range app.Agents.Get() {
			if a.WorkspaceID == wsID && !a.Archived {
				out = append(out, a)
			}
		}
		return out
	}, nil)

	activeTimeline := core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		agID := app.SelectedAgentID.Get()
		if agID == "" {
			return nil
		}
		return app.TimelineSignal(agID).Get()
	}, nil)

	isRunning := func() bool {
		ag := app.SelectedAgent()
		return ag != nil && (ag.Status == protocol.AgentStatusRunning || ag.Status == protocol.AgentStatusInitializing)
	}

	return core.View{
		TestID: "pane-chat",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Sub-header: agent selector pills + New Agent / Fork / Rewind
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 12),
					Borders:        core.Edges{Bottom: 1},
					Gap:            8,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.Scroll{
						Horizontal: true,
						Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Each(workspaceAgents.Get, func(a protocol.AgentSnapshot) string { return a.ID },
										func(cx *core.Scope, item func() protocol.AgentSnapshot, _ func() int) core.Node {
											selected := func() bool { return app.SelectedAgentID.Get() == item().ID }
											dotCol := func() core.Color {
												a := item()
												if a.AttentionRequired {
													return theme.DotWarning(cx.Dark())
												}
												switch a.Status {
												case protocol.AgentStatusRunning, protocol.AgentStatusInitializing:
													return theme.DotRunning(cx.Dark())
												case protocol.AgentStatusError:
													return theme.DotDanger(cx.Dark())
												default:
													return theme.DotSuccess(cx.Dark())
												}
											}
											return base.Button{
												TestID:    "agent-tab-" + item().ID,
												LabelFunc: func() string { return item().Title },
												OnPress:   func(core.PressEvent) { app.SelectAgent(item().ID) },
												Style: core.Style{
													Direction:    core.Row,
													AlignItems:   core.AlignCenter,
													Gap:          6,
													Padding:      core.Symmetric(4, 10),
													CornerRadius: 999,
													BorderWidth:  1,
												},
												StyleFunc: func() core.Style {
													if selected() {
														return core.Style{Background: colors.Raised(), BorderColor: colors.Border(), Color: colors.Text()}
													}
													return core.Style{BorderColor: colors.Line(), Color: colors.Muted()}
												},
												Children: []core.Node{
													core.View{
														Style:     core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
														StyleFunc: func() core.Style { return core.Style{Background: dotCol()} },
													},
													core.Text{
														ContentFunc: func() string { return item().Title },
														MaxLines:    1,
														Style:       core.Style{FontSize: 12},
													},
												},
											}
										}),
									ui.IconButton{
										TestID:    "btn-new-agent",
										Icon:      lucide.Plus,
										Size:      24,
										LabelFunc: func() string { return locales.AgentNew(cx) },
										OnPress:   func() { app.SelectedAgentID.Set("") },
									},
								},
							},
						},
					},
					core.Show{
						When: func() bool { return app.SelectedAgent() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
								Children: []core.Node{
									ui.IconButton{
										TestID:    "btn-fork-agent",
										Icon:      lucide.GitFork,
										Size:      26,
										LabelFunc: func() string { return locales.AgentFork(cx) },
										OnPress: func() {
											if ag := app.SelectedAgent(); ag != nil {
												app.ForkAgent(ag.ID, 0)
											}
										},
									},
									ui.IconButton{
										TestID:    "btn-rewind-agent",
										Icon:      lucide.RotateCcw,
										Size:      26,
										LabelFunc: func() string { return locales.AgentRewind(cx) },
										OnPress: func() {
											if ag := app.SelectedAgent(); ag != nil {
												rows := activeTimeline.GetUntracked()
												if len(rows) > 1 {
													app.RewindAgent(ag.ID, rows[len(rows)-2].Sequence)
												}
											}
										},
									},
								},
							}
						},
					},
				},
			},

			// Conversation viewport
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					chat.Conversation{
						TestID:       "agent-conversation",
						State:        convState,
						ContentWidth: 760,
						JumpLabel:    "Jump to latest",
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(activeTimeline.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return emptyChatState(cx, app)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 14, Padding: core.Symmetric(16, 16)},
										Children: []core.Node{
											core.Each(activeTimeline.Get, func(r protocol.TimelineRow) int64 { return r.Sequence },
												func(cx *core.Scope, item func() protocol.TimelineRow, _ func() int) core.Node {
													return timelineRowNode(cx, app, item, convState)
												}),
											// Working indicator when agent is actively running
											core.Show{
												When: isRunning,
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 2)},
														Children: []core.Node{
															ui.Spinner{Size: 14},
															ui.Textf(func() string { return locales.AgentStatusRunning(cx) }, 12.5, ui.Regular, colors.Muted),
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

			// Interactive pending permission cards (if any)
			pendingPermissionsBar(cx, app),

			// Queued messages banner
			core.Show{
				When: func() bool {
					ag := app.SelectedAgent()
					return ag != nil && len(ag.QueuedMessages) > 0
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        8,
							Padding:    core.Symmetric(6, 16),
							Borders:    core.Edges{Top: 1},
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
						},
						Children: []core.Node{
							ui.Icon(lucide.ListOrdered, 13, colors.Muted),
							ui.Textf(func() string {
								if ag := app.SelectedAgent(); ag != nil {
									return locales.ComposerQueuedCount(cx, len(ag.QueuedMessages))
								}
								return ""
							}, 12, ui.Regular, colors.Muted),
						},
					}
				},
			},

			// Composer dock
			core.View{
				Style: core.Style{
					Padding:    core.Edges{Top: 8, Right: 16, Bottom: 12, Left: 16},
					FlexShrink: core.NoShrink,
					AlignItems: core.AlignCenter,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(760)},
						Children: []core.Node{
							chat.Composer{
								TestID:          "agent-composer",
								State:           convState,
								Draft:           app.ComposerDraft.Get,
								OnDraftChange:   app.ComposerDraft.Set,
								Label:           locales.ComposerPlaceholder(cx),
								PlaceholderFunc: func() string { return locales.ComposerPlaceholder(cx) },
								SendLabel:       locales.AgentSend(cx),
								StopLabel:       locales.AgentStop(cx),
								Running:         isRunning,
								OnSend:          func() { app.SendPrompt(app.ComposerDraft.GetUntracked()) },
								OnStop:          app.StopActiveAgent,
								SuggestLabel:    "Workspace files",
								Suggest: func(query string) []chat.Suggestion {
									q := strings.ToLower(query)
									var out []chat.Suggestion
									for _, f := range app.WorkspaceFiles.GetUntracked() {
										if q == "" || strings.Contains(strings.ToLower(f.Path), q) {
											out = append(out, chat.Suggestion{
												ID:     f.Path,
												Label:  f.Name,
												Detail: f.Path,
												Insert: "@" + f.Path + " ",
												Icon:   lucide.FileText,
											})
											if len(out) >= 10 {
												break
											}
										}
									}
									return out
								},
								Accessory: func(cx *core.Scope) core.Node {
									return composerAccessories(cx, app)
								},
								Trailing: func(cx *core.Scope) core.Node {
									return composerTrailing(cx, app)
								},
							},
						},
					},
				},
			},
		},
	}
}

func emptyChatState(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	suggestions := []struct {
		label  string
		prompt string
	}{
		{"Inspect project structure", "Inspect the files in this workspace and summarize the architecture."},
		{"Review git diff", "Review the current git changes and call out any risks or missing tests."},
		{"Test permission flow", "Run shell verification check with permission."},
	}
	chips := make([]core.Node, 0, len(suggestions))
	for _, sg := range suggestions {
		s := sg
		chips = append(chips, ui.Button{
			Text:    s.label,
			Variant: ui.ButtonOutline,
			Size:    ui.SizeSmall,
			OnPress: func() { app.SendPrompt(s.prompt) },
		})
	}
	return core.View{
		Style: core.Style{
			Padding:        core.Symmetric(48, 24),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            10,
		},
		Children: []core.Node{
			ui.Icon(lucide.Sparkles, 24, colors.Muted),
			ui.Textf(func() string { return locales.AgentNoMessages(cx) }, 16, ui.Medium, colors.Text),
			ui.Textf(func() string { return locales.AgentNoMessagesHint(cx) }, 13, ui.Regular, colors.Muted),
			core.View{
				Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 8, Margin: core.Edges{Top: 8}},
				Children: chips,
			},
		},
	}
}

func timelineRowNode(cx *core.Scope, app *state.AppState, itemFn func() protocol.TimelineRow, conv *chat.ConversationState) core.Node {
	colors := ui.ColorsOf(cx)
	row := itemFn()
	switch row.Item.Type {
	case protocol.TimelineUserMessage:
		return chat.Message{
			Outgoing: true,
			Children: []core.Node{
				chat.Bubble{
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return itemFn().Item.Text },
							Style:       core.Style{FontSize: 14},
						},
					},
				},
			},
		}

	case protocol.TimelineReasoning:
		return chat.Reasoning{
			Conversation: conv,
			Text:         func() string { return itemFn().Item.Text },
			Status: func() chat.Status {
				if itemFn().Item.Streaming {
					return chat.Running
				}
				return chat.Completed
			},
			Label:   func() string { return locales.AgentReasoning(cx) },
			Summary: func() string { return locales.AgentReasoning(cx) },
		}

	case protocol.TimelineAssistantMessage:
		return chat.Message{
			Children: []core.Node{
				ui.TextView{
					MarkdownFunc:  func() string { return itemFn().Item.Text },
					Options:       textview.Options{Streaming: row.Item.Streaming},
					FadeIn:        140 * time.Millisecond,
					Selectable:    true,
					RenderDiagram: diagram.RenderDiagram,
					RenderMath:    formula.RenderMath,
				},
				core.View{
					Style: core.Style{Direction: core.Row, Gap: 4, Margin: core.Edges{Top: 4}},
					Children: []core.Node{
						ui.IconButton{
							Icon:      lucide.Copy,
							Size:      24,
							LabelFunc: func() string { return locales.AgentCopyMessage(cx) },
							OnPress: func() {
								cx.SetClipboard(itemFn().Item.Text)
								app.NotifyInfo("Copied response")
							},
						},
					},
				},
			},
		}

	case protocol.TimelineToolCall:
		expanded := core.NewSignal(cx, false)
		return core.View{
			Style: core.Style{
				CornerRadius: 8,
				BorderWidth:  1,
				Overflow:     core.Hidden,
			},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				base.Button{
					LabelFunc: func() string { return itemFn().Item.ToolName },
					OnPress:   func(core.PressEvent) { expanded.Update(func(v bool) bool { return !v }) },
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Symmetric(8, 10),
						Gap:            8,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								ui.Icon(toolIcon(row.Item.Detail), 14, colors.Muted),
								core.Text{
									ContentFunc: func() string { return itemFn().Item.ToolName },
									Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
								},
								core.Text{
									ContentFunc: func() string { return toolSummary(itemFn().Item.Detail) },
									MaxLines:    1,
									Style:       core.Style{FontSize: 12, FontFamily: ui.Mono, FlexShrink: core.Shrink(1)},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
								},
							},
						},
						ui.Badge{
							TextFunc: func() string { return string(itemFn().Item.ToolStatus) },
						},
					},
				},
				core.Show{
					When: expanded.Get,
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{
								Padding: core.All(10),
								Borders: core.Edges{Top: 1},
							},
							StyleFunc: func() core.Style {
								return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string {
										if d := itemFn().Item.Detail; d != nil {
											if d.Output != "" {
												return d.Output
											}
											if d.Command != "" {
												return "$ " + d.Command
											}
											if d.FilePath != "" {
												return d.FilePath
											}
										}
										return "(no output)"
									},
									Style:     core.Style{FontFamily: ui.Mono, FontSize: 11.5},
									StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
								},
							},
						}
					},
				},
			},
		}

	case protocol.TimelineTodo:
		return core.View{
			Style: core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				core.Each(func() []protocol.TodoItem { return itemFn().Item.Todos }, func(t protocol.TodoItem) string { return t.ID },
					func(cx *core.Scope, tItem func() protocol.TodoItem, _ func() int) core.Node {
						return core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
							Children: []core.Node{
								ui.IconOf(func() *core.SVG {
									if tItem().Status == "completed" {
										return lucide.CircleCheck()
									}
									return lucide.Circle()
								}, 14, func() core.Color {
									if tItem().Status == "completed" {
										return theme.StatusSuccess(cx.Dark())
									}
									return colors.Muted()
								}),
								core.Text{
									ContentFunc: func() string { return tItem().Content },
									Style:       core.Style{FontSize: 12.5},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
								},
							},
						}
					}),
			},
		}

	case protocol.TimelineError:
		return core.View{
			Style: core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			StyleFunc: func() core.Style {
				return core.Style{BorderColor: theme.StatusDanger(cx.Dark())}
			},
			Children: []core.Node{
				ui.Icon(lucide.CircleAlert, 15, func() core.Color { return theme.StatusDanger(cx.Dark()) }),
				core.Text{
					ContentFunc: func() string { return itemFn().Item.Text },
					Style:       core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)},
					StyleFunc:   func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
				},
			},
		}

	default:
		return core.View{
			Style: core.Style{Padding: core.Symmetric(4, 8), AlignItems: core.AlignCenter},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return itemFn().Item.Text },
					Style:       core.Style{FontSize: 11.5},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
				},
			},
		}
	}
}

func pendingPermissionsBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	perms := func() []protocol.AgentPermissionRequest {
		ag := app.SelectedAgent()
		if ag == nil {
			return nil
		}
		return ag.PendingPermissions
	}
	return core.Show{
		When: func() bool { return len(perms()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "permission-bar",
				Style:  core.Style{Padding: core.Symmetric(8, 16), Gap: 8, FlexShrink: core.NoShrink, AlignItems: core.AlignCenter},
				Children: []core.Node{
					core.Each(perms, func(p protocol.AgentPermissionRequest) string { return p.ID },
						func(cx *core.Scope, item func() protocol.AgentPermissionRequest, _ func() int) core.Node {
							p := item()
							return core.View{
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
											ui.Icon(lucide.ShieldAlert, 16, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
											ui.Textf(func() string { return locales.PermissionTitle(cx) + " · " + p.ToolName }, 13, ui.Medium, colors.Text),
										},
									},
									core.Text{
										Content:   nonEmpty(p.Command, p.Description),
										Style:     core.Style{FontFamily: ui.Mono, FontSize: 12},
										StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
									},
									core.View{
										Style: core.Style{Direction: core.Row, Gap: 8},
										Children: []core.Node{
											ui.Button{
												TestID:   "perm-allow-once",
												TextFunc: func() string { return locales.PermissionAllowOnce(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.ResolvePermission(p.AgentID, p.ID, protocol.PermissionAllowOnce) },
											},
											ui.Button{
												TestID:   "perm-allow-always",
												TextFunc: func() string { return locales.PermissionAllowAlways(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.ResolvePermission(p.AgentID, p.ID, protocol.PermissionAllowAlways) },
											},
											ui.Button{
												TestID:   "perm-deny",
												TextFunc: func() string { return locales.PermissionDeny(cx) },
												Variant:  ui.ButtonOutline,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.ResolvePermission(p.AgentID, p.ID, protocol.PermissionDeny) },
											},
										},
									},
								},
							}
						}),
				},
			}
		},
	}
}

func composerAccessories(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap},
		Children: []core.Node{
			ui.Select[string]{
				TestID: "composer-provider",
				Value:  app.ComposerProvider.Get,
				OnChange: func(v string) {
					app.ComposerProvider.Set(v)
					if ag := app.SelectedAgent(); ag != nil {
						app.UpdateActiveAgent(protocol.UpdateAgentRequest{AgentID: ag.ID, Provider: v})
					}
				},
				OptionsFunc: func() []ui.Option[string] {
					provs := app.Providers.Get()
					if len(provs) == 0 {
						return []ui.Option[string]{{Value: "demo", Label: "Demo"}}
					}
					out := make([]ui.Option[string], 0, len(provs))
					for _, p := range provs {
						lbl := p.Label
						if lbl == "" {
							lbl = p.Provider
						}
						out = append(out, ui.Option[string]{Value: p.Provider, Label: lbl})
					}
					return out
				},
			},
			ui.Select[string]{
				TestID: "composer-mode",
				Value:  app.ComposerMode.Get,
				OnChange: func(v string) {
					app.ComposerMode.Set(v)
					if ag := app.SelectedAgent(); ag != nil {
						app.UpdateActiveAgent(protocol.UpdateAgentRequest{AgentID: ag.ID, Mode: v})
					}
				},
				Options: []ui.Option[string]{
					{Value: "default", Label: "Default"},
					{Value: "plan", Label: "Plan"},
					{Value: "full-access", Label: "Full access"},
				},
			},
		},
	}
}

func composerTrailing(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
		Children: []core.Node{
			chat.ContextMeter{
				Label: "Context window",
				Title: "Context window",
				Fraction: func() float64 {
					ag := app.SelectedAgent()
					if ag == nil || ag.Usage == nil || ag.Usage.ContextWindowMaxTokens <= 0 {
						return -1
					}
					return float64(ag.Usage.ContextWindowUsed) / float64(ag.Usage.ContextWindowMaxTokens)
				},
				Value: func() string {
					ag := app.SelectedAgent()
					if ag == nil || ag.Usage == nil || ag.Usage.ContextWindowMaxTokens <= 0 {
						return "—"
					}
					pct := int(100 * float64(ag.Usage.ContextWindowUsed) / float64(ag.Usage.ContextWindowMaxTokens))
					return fmt.Sprintf("%d / %d (%d%%)", ag.Usage.ContextWindowUsed, ag.Usage.ContextWindowMaxTokens, pct)
				},
			},
			ui.IconButton{
				TestID: "btn-voice-dictate",
				Icon: func() *core.SVG {
					if app.VoiceRecording.Get() {
						return lucide.MicOff()
					}
					return lucide.Mic()
				},
				LabelFunc: func() string {
					if app.VoiceRecording.Get() {
						return locales.ComposerVoiceStop(cx)
					}
					return locales.ComposerVoice(cx)
				},
				OnPress: func() {
					if !app.VoiceRecording.GetUntracked() {
						app.VoiceRecording.Set(true)
						app.NotifyInfo("Voice dictation active")
					} else {
						app.VoiceRecording.Set(false)
					}
				},
			},
		},
	}
}

func toolIcon(d *protocol.ToolCallDetail) func() *core.SVG {
	if d == nil {
		return lucide.Wrench
	}
	switch d.Type {
	case protocol.ToolDetailShell:
		return lucide.SquareTerminal
	case protocol.ToolDetailRead:
		return lucide.Eye
	case protocol.ToolDetailEdit, protocol.ToolDetailWrite:
		return lucide.Pencil
	case protocol.ToolDetailSearch:
		return lucide.Search
	case protocol.ToolDetailFetch:
		return lucide.Globe
	case protocol.ToolDetailSubAgent:
		return lucide.Bot
	default:
		return lucide.Wrench
	}
}

func toolSummary(d *protocol.ToolCallDetail) string {
	if d == nil {
		return ""
	}
	if d.Command != "" {
		return d.Command
	}
	if d.FilePath != "" {
		return d.FilePath
	}
	if d.Query != "" {
		return d.Query
	}
	if d.URL != "" {
		return d.URL
	}
	return d.Description
}

func nonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
