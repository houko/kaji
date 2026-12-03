package workspace

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// detachRef names the child agent a detach confirmation is about.
type detachRef struct {
	ID    string
	Title string
}

const (
	trackTasks      = "tasks"
	trackBackground = "background"
	trackSubagents  = "subagents"
	trackSideChats  = "side_chats"
)

// latestTodos returns the most recent todo list the agent reported.
func latestTodos(rows []protocol.TimelineRow) []protocol.TodoItem {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineTodo && len(rows[i].Item.Todos) > 0 {
			return rows[i].Item.Todos
		}
	}
	return nil
}

// childAgents lists the agents parentID delegated to; its side chats have their own track.
func childAgents(app *state.AppState, parentID string) []protocol.AgentSnapshot {
	var out []protocol.AgentSnapshot
	for _, a := range app.Agents.Get() {
		if a.ParentAgentID == parentID && !a.Archived && a.SideChatOf == "" {
			out = append(out, a)
		}
	}
	return out
}

func visibleProviderSubagents(ag *protocol.AgentSnapshot) []protocol.ProviderSubagent {
	if ag == nil {
		return nil
	}
	var out []protocol.ProviderSubagent
	for _, s := range ag.ProviderSubagents {
		if !s.Dismissed {
			out = append(out, s)
		}
	}
	return out
}

func childIsRunning(a protocol.AgentSnapshot) bool {
	if a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing {
		return true
	}
	for _, it := range a.BackgroundWork {
		if !it.Idle {
			return true
		}
	}
	return false
}

// childIsFinished mirrors the daemon's archive-finished rule: settled, nothing queued, no background work keeping it busy.
func childIsFinished(a protocol.AgentSnapshot) bool {
	switch a.Status {
	case protocol.AgentStatusIdle, protocol.AgentStatusError, protocol.AgentStatusClosed:
	default:
		return false
	}
	return len(a.QueuedMessages) == 0 && !childIsRunning(a)
}

func backgroundKindLabel(cx *core.Scope, kind string) string {
	switch kind {
	case protocol.BackgroundWorkKindShell:
		return locales.BackgroundWorkShell(cx)
	case protocol.BackgroundWorkKindMonitor:
		return locales.BackgroundWorkMonitor(cx)
	case protocol.BackgroundWorkKindHeartbeat:
		return locales.BackgroundWorkHeartbeat(cx)
	default:
		return locales.BackgroundWorkOther(cx)
	}
}

func backgroundKindIcon(kind string) func() *core.SVG {
	switch kind {
	case protocol.BackgroundWorkKindShell:
		return lucide.SquareTerminal
	case protocol.BackgroundWorkKindMonitor:
		return lucide.MonitorDot
	case protocol.BackgroundWorkKindHeartbeat:
		return lucide.HeartPulse
	default:
		return lucide.Activity
	}
}

func subagentStatusLabel(cx *core.Scope, status protocol.ProviderSubagentStatus) string {
	switch status {
	case protocol.ProviderSubagentRunning:
		return locales.SubagentStatusRunning(cx)
	case protocol.ProviderSubagentCompleted:
		return locales.SubagentStatusCompleted(cx)
	case protocol.ProviderSubagentFailed:
		return locales.SubagentStatusFailed(cx)
	default:
		return locales.SubagentStatusCanceled(cx)
	}
}

func subagentStatusVariant(status protocol.ProviderSubagentStatus) ui.BadgeVariant {
	switch status {
	case protocol.ProviderSubagentRunning:
		return ui.BadgeAccent
	case protocol.ProviderSubagentCompleted:
		return ui.BadgeSuccess
	case protocol.ProviderSubagentFailed:
		return ui.BadgeDanger
	default:
		return ui.BadgeNeutral
	}
}

func childStatusLabel(cx *core.Scope, a protocol.AgentSnapshot) string {
	switch {
	case protocol.AgentNeedsInput(a):
		return locales.SubagentStatusAwaitingApproval(cx)
	case childIsRunning(a):
		return locales.SubagentStatusRunning(cx)
	case protocol.AgentStateBucket(a) == protocol.BucketWaitingReset:
		return locales.SubagentStatusWaitingReset(cx)
	case a.Status == protocol.AgentStatusError:
		return locales.SubagentStatusFailed(cx)
	default:
		return locales.SubagentStatusIdle(cx)
	}
}

func childStatusVariant(a protocol.AgentSnapshot) ui.BadgeVariant {
	switch {
	case protocol.AgentNeedsInput(a):
		return ui.BadgeWarn
	case childIsRunning(a):
		return ui.BadgeAccent
	case protocol.AgentStateBucket(a) == protocol.BucketWaitingReset:
		return ui.BadgeWarn
	case a.Status == protocol.AgentStatusError:
		return ui.BadgeDanger
	default:
		return ui.BadgeNeutral
	}
}

// formatElapsed renders a compact running time such as 42s, 3m 05s or 1h 02m.
func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case h > 0:
		return strconv.Itoa(h) + "h " + twoDigits(m) + "m"
	case m > 0:
		return strconv.Itoa(m) + "m " + twoDigits(s) + "s"
	default:
		return strconv.Itoa(s) + "s"
	}
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// subagentLabel names a provider subagent by its task, falling back to its type.
func subagentLabel(s protocol.ProviderSubagent) (label, secondary string) {
	label = strings.TrimSpace(s.Description)
	secondary = strings.TrimSpace(s.Subtitle)
	if label == "" {
		label = strings.TrimSpace(s.Title)
	} else if secondary == "" {
		secondary = strings.TrimSpace(s.Title)
	}
	return label, secondary
}

// trackPill is one compact pill in the composer track row.
func trackPill(cx *core.Scope, testID string, icon func() *core.SVG, text func() string, active func() bool, running func() bool, onPress func()) core.Node {
	colors := ui.ColorsOf(cx)
	return base.Button{
		TestID:    testID,
		LabelFunc: text,
		OnPress:   func(core.PressEvent) { onPress() },
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          6,
			Padding:      core.Symmetric(4, 10),
			CornerRadius: 999,
			BorderWidth:  1,
		},
		StyleFunc: func() core.Style {
			bg := colors.Surface()
			if active() {
				bg = colors.Inset()
			}
			return core.Style{Background: bg, BorderColor: colors.Border()}
		},
		Children: []core.Node{
			core.Show{
				When: running,
				Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 10} },
				Else: func(cx *core.Scope) core.Node { return ui.Icon(icon, 12, colors.Muted) },
			},
			ui.Textf(text, 11.5, ui.Medium, colors.Text),
		},
	}
}

// composerTracks renders the pills above the composer — the latest task list, the agent's background work, its subagents and its side chats — with one expandable panel at a time, plus the subagent transcript and detach dialogs.
func composerTracks(cx *core.Scope, app *state.AppState, timeline func() []protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, "")
	detachTarget := core.NewSignal(cx, detachRef{})

	todos := func() []protocol.TodoItem { return latestTodos(timeline()) }
	bgItems := func() []protocol.BackgroundWorkItem {
		if ag := app.SelectedAgent(); ag != nil {
			return ag.BackgroundWork
		}
		return nil
	}
	children := func() []protocol.AgentSnapshot {
		if ag := app.SelectedAgent(); ag != nil {
			return childAgents(app, ag.ID)
		}
		return nil
	}
	sideChats := func() []protocol.AgentSnapshot {
		if ag := app.SelectedAgent(); ag != nil {
			return app.SideChatsOf(ag.ID)
		}
		return nil
	}
	providerSubs := func() []protocol.ProviderSubagent { return visibleProviderSubagents(app.SelectedAgent()) }
	subagentCount := func() int { return len(children()) + len(providerSubs()) }
	runningSubagents := func() int {
		n := 0
		for _, c := range children() {
			if childIsRunning(c) {
				n++
			}
		}
		for _, s := range providerSubs() {
			if s.Status == protocol.ProviderSubagentRunning {
				n++
			}
		}
		return n
	}
	finishedSubagents := func() int {
		n := 0
		for _, c := range children() {
			if childIsFinished(c) {
				n++
			}
		}
		for _, s := range providerSubs() {
			if s.Status.Finished() {
				n++
			}
		}
		return n
	}
	toggle := func(track string) {
		open.Update(func(cur string) string {
			if cur == track {
				return ""
			}
			return track
		})
	}
	hasAny := func() bool {
		return len(todos()) > 0 || len(bgItems()) > 0 || subagentCount() > 0 || len(sideChats()) > 0
	}

	// A pill whose content disappears closes its panel.
	cx.Effect(func() {
		switch open.Get() {
		case trackTasks:
			if len(todos()) == 0 {
				open.Set("")
			}
		case trackBackground:
			if len(bgItems()) == 0 {
				open.Set("")
			}
		case trackSubagents:
			if subagentCount() == 0 {
				open.Set("")
			}
		case trackSideChats:
			if len(sideChats()) == 0 {
				open.Set("")
			}
		}
	})
	cx.Effect(func() {
		app.SelectedAgentID.Get()
		open.Set("")
	})

	return core.Group{
		core.Show{
			When: hasAny,
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					TestID: "composer-tracks",
					Style:  core.Style{Width: core.Pct(100), MaxWidth: core.Pt(760), Gap: 6},
					Children: []core.Node{
						core.Show{
							When: func() bool { return open.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									TestID: "composer-track-panel",
									Style:  core.Style{CornerRadius: 10, BorderWidth: 1, Padding: core.Symmetric(8, 10), Gap: 6},
									StyleFunc: func() core.Style {
										return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
									},
									Children: []core.Node{
										core.Show{When: func() bool { return open.Get() == trackTasks }, Then: func(cx *core.Scope) core.Node { return taskListPanel(cx, todos) }},
										core.Show{When: func() bool { return open.Get() == trackBackground }, Then: func(cx *core.Scope) core.Node { return backgroundWorkPanel(cx, app, bgItems) }},
										core.Show{When: func() bool { return open.Get() == trackSubagents }, Then: func(cx *core.Scope) core.Node {
											return subagentsPanel(cx, app, children, providerSubs, finishedSubagents, detachTarget)
										}},
										core.Show{When: func() bool { return open.Get() == trackSideChats }, Then: func(cx *core.Scope) core.Node { return sideChatsPanel(cx, app, sideChats) }},
									},
								}
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap},
							Children: []core.Node{
								core.Show{
									When: func() bool { return len(todos()) > 0 },
									Then: func(cx *core.Scope) core.Node {
										return trackPill(cx, "track-pill-tasks", lucide.ListTodo, func() string {
											items := todos()
											done := 0
											for _, t := range items {
												if t.Status == "completed" {
													done++
												}
											}
											return locales.TrackTasksProgress(cx, strconv.Itoa(done), strconv.Itoa(len(items)))
										}, func() bool { return open.Get() == trackTasks }, func() bool { return false }, func() { toggle(trackTasks) })
									},
								},
								core.Show{
									When: func() bool { return len(bgItems()) > 0 },
									Then: func(cx *core.Scope) core.Node {
										return trackPill(cx, "track-pill-background", lucide.SquareTerminal, func() string {
											return locales.BackgroundWorkPill(cx, len(bgItems()))
										}, func() bool { return open.Get() == trackBackground }, func() bool {
											for _, it := range bgItems() {
												if !it.Idle {
													return true
												}
											}
											return false
										}, func() { toggle(trackBackground) })
									},
								},
								core.Show{
									When: func() bool { return subagentCount() > 0 },
									Then: func(cx *core.Scope) core.Node {
										return trackPill(cx, "track-pill-subagents", lucide.Workflow, func() string {
											text := locales.SubagentsPill(cx, subagentCount())
											if n := runningSubagents(); n > 0 {
												text += " · " + locales.SubagentsRunning(cx, strconv.Itoa(n))
											}
											return text
										}, func() bool { return open.Get() == trackSubagents }, func() bool { return runningSubagents() > 0 }, func() { toggle(trackSubagents) })
									},
								},
								core.Show{
									When: func() bool { return len(sideChats()) > 0 },
									Then: func(cx *core.Scope) core.Node {
										return trackPill(cx, "track-pill-side-chats", lucide.MessagesSquare, func() string {
											return locales.SideChatsPill(cx, len(sideChats()))
										}, func() bool { return open.Get() == trackSideChats }, func() bool {
											for _, c := range sideChats() {
												if childIsRunning(c) {
													return true
												}
											}
											return false
										}, func() { toggle(trackSideChats) })
									},
								},
							},
						},
					},
				}
			},
		},
		subagentTranscriptDialog(cx, app),
		ui.AlertDialog{
			TestID:    "subagent-detach-dialog",
			Open:      func() bool { return detachTarget.Get().ID != "" },
			TitleFunc: func() string { return locales.SubagentDetachTitle(cx) },
			DescriptionFunc: func() string {
				title := strings.TrimSpace(detachTarget.Get().Title)
				if title == "" || strings.EqualFold(title, "new agent") {
					title = locales.SubagentsTitle(cx)
				}
				return locales.SubagentDetachMessage(cx, title)
			},
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					detachTarget.Set(detachRef{})
				}
			},
			Actions: []ui.AlertAction{
				{
					TextFunc: func() string { return locales.ActionCancel(cx) },
					Role:     core.AlertCancel,
					OnPress:  func() { detachTarget.Set(detachRef{}) },
				},
				{
					TestID:   "subagent-detach-confirm",
					TextFunc: func() string { return locales.SubagentDetach(cx) },
					Default:  true,
					OnPress: func() {
						id := detachTarget.GetUntracked().ID
						detachTarget.Set(detachRef{})
						if id != "" {
							app.DetachSubagent(id)
						}
					},
				},
			},
		},
	}
}

func panelHeader(cx *core.Scope, title func() string, trailing ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
		Children: []core.Node{
			ui.Textf(title, 12, ui.Semibold, colors.Muted),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: trailing},
		},
	}
}

func taskListPanel(cx *core.Scope, todos func() []protocol.TodoItem) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "track-panel-tasks",
		Style:  core.Style{Gap: 6},
		Children: []core.Node{
			panelHeader(cx, func() string { return locales.TrackTasksTitle(cx) }),
			core.Each(todos, func(t protocol.TodoItem) string { return t.ID + t.Content },
				func(cx *core.Scope, item func() protocol.TodoItem, _ func() int) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							ui.Icon(func() *core.SVG {
								switch item().Status {
								case "completed":
									return lucide.CircleCheck()
								case "in_progress":
									return lucide.CircleDot()
								default:
									return lucide.Circle()
								}
							}, 13, func() core.Color {
								if item().Status == "in_progress" {
									return colors.Accent()
								}
								return colors.Muted()
							}),
							core.Text{
								ContentFunc: func() string { return item().Content },
								MaxLines:    2,
								Style:       core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)},
								StyleFunc: func() core.Style {
									if item().Status == "completed" {
										return core.Style{Color: colors.Muted()}
									}
									return core.Style{Color: colors.Text()}
								},
							},
						},
					}
				}),
		},
	}
}

func backgroundWorkPanel(cx *core.Scope, app *state.AppState, items func() []protocol.BackgroundWorkItem) core.Node {
	colors := ui.ColorsOf(cx)
	now := core.NewSignal(cx, time.Now())
	stopping := core.NewSignalFunc(cx, map[string]bool{}, nil)
	ticker := time.NewTicker(time.Second)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case t := <-ticker.C:
				cx.Post(func() { now.Set(t) })
			case <-done:
				return
			}
		}
	}()
	cx.Cleanup(func() {
		ticker.Stop()
		close(done)
	})
	return core.View{
		TestID: "track-panel-background",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			panelHeader(cx, func() string { return locales.BackgroundWorkTitle(cx) }),
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(220)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 8},
						Children: []core.Node{
							core.Each(items, func(it protocol.BackgroundWorkItem) string { return it.ID + it.StopToken },
								func(cx *core.Scope, item func() protocol.BackgroundWorkItem, _ func() int) core.Node {
									it := item()
									title := nonEmpty(it.Description, it.Command, backgroundKindLabel(cx, it.Kind))
									command := ""
									if it.Command != "" && it.Command != title {
										command = it.Command
									}
									return core.View{
										TestID: "background-work-item-" + it.ID,
										Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
										Children: []core.Node{
											ui.Icon(backgroundKindIcon(it.Kind), 14, colors.Muted),
											core.View{
												Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
												Children: []core.Node{
													core.Text{Content: title, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
													core.Show{
														When: func() bool { return command != "" },
														Then: func(cx *core.Scope) core.Node {
															return core.Text{Content: command, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontFamily: ui.Mono}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }}
														},
													},
													ui.Textf(func() string {
														return backgroundKindLabel(cx, item().Kind) + " · " + formatElapsed(now.Get().Sub(item().StartedAt))
													}, 11, ui.Regular, colors.Muted),
												},
											},
											core.Show{
												When: func() bool { return item().CanStop },
												Then: func(cx *core.Scope) core.Node {
													return ui.Button{
														TestID: "background-work-stop-" + it.ID,
														TextFunc: func() string {
															if stopping.Get()[item().StopToken] {
																return locales.BackgroundWorkStopping(cx)
															}
															return locales.BackgroundWorkStop(cx)
														},
														LabelFunc: func() string { return locales.BackgroundWorkStop(cx) + " " + title },
														Icon:      lucide.Square,
														Variant:   ui.ButtonGhost,
														Size:      ui.SizeSmall,
														Disabled:  func() bool { return stopping.Get()[item().StopToken] },
														OnPress: func() {
															cur := item()
															stopping.Update(func(m map[string]bool) map[string]bool {
																next := make(map[string]bool, len(m)+1)
																for k, v := range m {
																	next[k] = v
																}
																next[cur.StopToken] = true
																return next
															})
															if ag := app.SelectedAgent(); ag != nil {
																app.StopBackgroundWork(ag.ID, cur, func() {
																	stopping.Update(func(m map[string]bool) map[string]bool {
																		next := make(map[string]bool, len(m))
																		for k, v := range m {
																			if k != cur.StopToken {
																				next[k] = v
																			}
																		}
																		return next
																	})
																})
															}
														},
													}
												},
											},
										},
									}
								}),
						},
					},
				},
			},
		},
	}
}

func subagentsPanel(cx *core.Scope, app *state.AppState, children func() []protocol.AgentSnapshot, providerSubs func() []protocol.ProviderSubagent, finished func() int, detachTarget *core.Signal[detachRef]) core.Node {
	colors := ui.ColorsOf(cx)
	row := func(icon func() *core.SVG, label, secondary func() string, badge core.Node, actions ...core.Node) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
			Children: []core.Node{
				ui.Icon(icon, 14, colors.Muted),
				core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
						core.Show{
							When: func() bool { return secondary() != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{ContentFunc: secondary, MaxLines: 1, Style: core.Style{FontSize: 11}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }}
							},
						},
					},
				},
				badge,
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink}, Children: actions},
			},
		}
	}
	return core.View{
		TestID: "track-panel-subagents",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			panelHeader(cx, func() string { return locales.SubagentsTitle(cx) },
				core.Show{
					When: func() bool { return finished() > 0 },
					Then: func(cx *core.Scope) core.Node {
						return ui.Button{
							TestID:   "subagents-archive-finished",
							TextFunc: func() string { return locales.SubagentsArchiveFinished(cx) },
							Icon:     lucide.Archive,
							Variant:  ui.ButtonGhost,
							Size:     ui.SizeSmall,
							OnPress: func() {
								if ag := app.SelectedAgent(); ag != nil {
									app.ArchiveFinishedSubagents(ag.ID)
								}
							},
						}
					},
				},
			),
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(240)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 8},
						Children: []core.Node{
							core.Each(children, func(a protocol.AgentSnapshot) string { return a.ID },
								func(cx *core.Scope, item func() protocol.AgentSnapshot, _ func() int) core.Node {
									id := item().ID
									return core.View{
										TestID: "subagent-row-" + id,
										Children: []core.Node{row(theme.ProviderIcon(cx, item().Provider, app.ProviderExtends(item().Provider)),
											func() string { return item().Title },
											func() string {
												if a := item(); a.Model != "" {
													return a.Provider + " · " + a.Model
												}
												return item().Provider
											},
											ui.Badge{TextFunc: func() string { return childStatusLabel(cx, item()) }, VariantFunc: func() ui.BadgeVariant { return childStatusVariant(item()) }},
											ui.IconButton{TestID: "subagent-open-" + id, Icon: lucide.ExternalLink, Size: 22, LabelFunc: func() string { return locales.SubagentOpen(cx) }, OnPress: func() { app.SelectAgent(id) }},
											core.Show{
												When: func() bool { return childIsFinished(item()) },
												Then: func(cx *core.Scope) core.Node {
													return ui.IconButton{TestID: "subagent-archive-" + id, Icon: lucide.Archive, Size: 22, LabelFunc: func() string { return locales.SubagentArchive(cx) }, OnPress: func() { app.ArchiveSubagent(id) }}
												},
											},
											ui.IconButton{TestID: "subagent-detach-" + id, Icon: lucide.Unlink, Size: 22, LabelFunc: func() string { return locales.SubagentDetach(cx) }, OnPress: func() { detachTarget.Set(detachRef{ID: item().ID, Title: item().Title}) }},
										)},
									}
								}),
							core.Each(providerSubs, func(s protocol.ProviderSubagent) string { return s.ID },
								func(cx *core.Scope, item func() protocol.ProviderSubagent, _ func() int) core.Node {
									sub := item()
									return core.View{
										TestID: "provider-subagent-row-" + sub.ID,
										Children: []core.Node{row(lucide.Workflow,
											func() string { l, _ := subagentLabel(item()); return l },
											func() string { _, s := subagentLabel(item()); return s },
											ui.Badge{TextFunc: func() string { return subagentStatusLabel(cx, item().Status) }, VariantFunc: func() ui.BadgeVariant { return subagentStatusVariant(item().Status) }},
											ui.IconButton{TestID: "provider-subagent-open-" + sub.ID, Icon: lucide.ExternalLink, Size: 22, LabelFunc: func() string { return locales.SubagentOpen(cx) }, OnPress: func() {
												app.OpenSubagentTranscript(sub.ParentAgentID, sub.ID)
											}},
											core.Show{
												When: func() bool { return item().Status.Finished() },
												Then: func(cx *core.Scope) core.Node {
													return ui.IconButton{TestID: "provider-subagent-dismiss-" + sub.ID, Icon: lucide.X, Size: 22, LabelFunc: func() string { return locales.SubagentDismiss(cx) }, OnPress: func() {
														app.DismissProviderSubagent(sub.ParentAgentID, sub.ID)
													}}
												},
											},
										)},
									}
								}),
						},
					},
				},
			},
		},
	}
}

// subagentParentCallout links a child agent back to its parent and lets it detach into a standalone agent.
func subagentParentCallout(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	confirm := core.NewSignal(cx, false)
	parentTitle := func() string {
		ag := app.SelectedAgent()
		if ag == nil {
			return ""
		}
		for _, a := range app.Agents.Get() {
			if a.ID == ag.ParentAgentID {
				return a.Title
			}
		}
		return ""
	}
	return core.Group{
		core.Show{
			When: func() bool {
				ag := app.SelectedAgent()
				return ag != nil && ag.ParentAgentID != ""
			},
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					TestID: "subagent-parent-callout",
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        6,
						Padding:    core.Symmetric(5, 12),
						Borders:    core.Edges{Bottom: 1},
						FlexShrink: core.NoShrink,
					},
					StyleFunc: func() core.Style {
						return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
					},
					Children: []core.Node{
						ui.Button{
							TestID:   "subagent-parent-open",
							TextFunc: func() string { return nonEmpty(parentTitle(), locales.SubagentParent(cx)) },
							Icon:     lucide.ArrowLeft,
							Variant:  ui.ButtonGhost,
							Size:     ui.SizeSmall,
							OnPress: func() {
								if ag := app.SelectedAgent(); ag != nil && ag.ParentAgentID != "" {
									app.SelectAgent(ag.ParentAgentID)
								}
							},
						},
						core.View{Style: core.Style{FlexGrow: 1}},
						ui.Button{
							TestID:   "subagent-parent-detach",
							TextFunc: func() string { return locales.SubagentDetach(cx) },
							Icon:     lucide.Unlink,
							Variant:  ui.ButtonGhost,
							Size:     ui.SizeSmall,
							OnPress:  func() { confirm.Set(true) },
						},
					},
				}
			},
		},
		ui.AlertDialog{
			TestID:    "subagent-parent-detach-dialog",
			Open:      confirm.Get,
			TitleFunc: func() string { return locales.SubagentDetachTitle(cx) },
			DescriptionFunc: func() string {
				title := ""
				if ag := app.SelectedAgent(); ag != nil {
					title = strings.TrimSpace(ag.Title)
				}
				if title == "" || strings.EqualFold(title, "new agent") {
					title = locales.SubagentsTitle(cx)
				}
				return locales.SubagentDetachMessage(cx, title)
			},
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					confirm.Set(false)
				}
			},
			Actions: []ui.AlertAction{
				{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, OnPress: func() { confirm.Set(false) }},
				{TestID: "subagent-parent-detach-confirm", TextFunc: func() string { return locales.SubagentDetach(cx) }, Default: true, OnPress: func() {
					confirm.Set(false)
					if ag := app.SelectedAgent(); ag != nil {
						app.DetachSubagent(ag.ID)
					}
				}},
			},
		},
	}
}

// subagentTranscriptDialog shows a provider subagent's own timeline, live while it runs.
func subagentTranscriptDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	viewer := app.SubagentViewer()
	descriptor := func() (protocol.ProviderSubagent, bool) {
		ref := viewer.Get()
		if ref.SubagentID == "" {
			return protocol.ProviderSubagent{}, false
		}
		for _, a := range app.Agents.Get() {
			if a.ID != ref.ParentAgentID {
				continue
			}
			for _, s := range a.ProviderSubagents {
				if s.ID == ref.SubagentID {
					return s, true
				}
			}
		}
		return protocol.ProviderSubagent{}, false
	}
	rows := func() []protocol.TimelineRow {
		ref := viewer.Get()
		if ref.SubagentID == "" {
			return nil
		}
		return app.SubagentTimelineSignal(ref.ParentAgentID, ref.SubagentID).Get()
	}
	return ui.Dialog{
		TestID: "subagent-transcript-dialog",
		Open:   func() bool { return viewer.Get().SubagentID != "" },
		TitleFunc: func() string {
			if s, ok := descriptor(); ok {
				l, _ := subagentLabel(s)
				return l
			}
			return locales.SubagentsTitle(cx)
		},
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w < theme.CompactBreakpoint {
				return core.Style{Width: core.Pct(100), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}
			}
			return core.Style{Width: core.Pt(640), MaxWidth: core.Pt(700)}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				viewer.Set(state.SubagentRef{})
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							ui.Badge{
								TextFunc:    func() string { s, _ := descriptor(); return subagentStatusLabel(cx, s.Status) },
								VariantFunc: func() ui.BadgeVariant { s, _ := descriptor(); return subagentStatusVariant(s.Status) },
							},
							ui.Textf(func() string {
								s, _ := descriptor()
								_, secondary := subagentLabel(s)
								return secondary
							}, 12, ui.Regular, colors.Muted),
							core.View{Style: core.Style{FlexGrow: 1}},
							ui.IconButton{
								TestID:    "subagent-transcript-close",
								Icon:      lucide.X,
								Size:      24,
								LabelFunc: func() string { return locales.ActionClose(cx) },
								OnPress:   func() { viewer.Set(state.SubagentRef{}) },
							},
						},
					},
					core.Show{
						When: func() bool { return len(rows()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return ui.Textf(func() string { return locales.SubagentTranscriptEmpty(cx) }, 12.5, ui.Regular, colors.Muted)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Scroll{
								TestID: "subagent-transcript",
								Style:  core.Style{MaxHeight: core.Pt(440)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 10, Padding: core.Edges{Right: 6}},
										Children: []core.Node{
											core.Each(rows, func(r protocol.TimelineRow) int64 { return r.Sequence },
												func(cx *core.Scope, item func() protocol.TimelineRow, _ func() int) core.Node {
													return subagentTimelineRow(cx, item)
												}),
										},
									},
								},
							}
						},
					},
				},
			},
		},
	}
}

// subagentTimelineRow renders one entry of a subagent transcript without the parent-only actions (fork, rewind) of the main timeline.
func subagentTimelineRow(cx *core.Scope, item func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	switch item().Item.Type {
	case protocol.TimelineReasoning:
		return core.View{
			Style:     core.Style{Padding: core.Edges{Left: 10}, Borders: core.Edges{Left: 2}},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}} },
			Children: []core.Node{
				core.Text{ContentFunc: func() string { return item().Item.Text }, Style: core.Style{FontSize: 12.5}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
			},
		}
	case protocol.TimelineToolCall:
		return core.View{
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Border()} },
			Children: []core.Node{
				ui.Icon(toolIcon(item().Item.Detail), 13, colors.Muted),
				core.Text{ContentFunc: func() string { return item().Item.ToolName }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
				core.Text{ContentFunc: func() string { return toolSummary(item().Item.Detail) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
				ui.Badge{TextFunc: func() string { return string(item().Item.ToolStatus) }},
			},
		}
	default:
		return ui.TextView{
			MarkdownFunc: func() string { return item().Item.Text },
			Options:      textview.Options{},
			Selectable:   true,
		}
	}
}

// providerSubagentFor returns the provider subagent a sub_agent tool card launched, when the parent tracks it.
func providerSubagentFor(app *state.AppState, row protocol.TimelineRow) string {
	d := row.Item.Detail
	if d == nil || d.Type != protocol.ToolDetailSubAgent || d.SubAgentID == "" {
		return ""
	}
	for _, a := range app.Agents.Get() {
		if a.ID != row.AgentID {
			continue
		}
		for _, s := range a.ProviderSubagents {
			if s.ID == d.SubAgentID {
				return s.ID
			}
		}
	}
	return ""
}
