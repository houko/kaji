package workspace

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// detachRef names the child session a detach confirmation is about.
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

// latestTodos returns the most recent todo list the session reported.
func latestTodos(rows []protocol.TimelineRow) []protocol.TodoItem {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineTodo && len(rows[i].Item.Todos) > 0 {
			return rows[i].Item.Todos
		}
	}
	return nil
}

// childSessions lists the sessions parentID delegated to; its side chats have their own track.
func childSessions(app *state.AppState, parentID string) []protocol.SessionSnapshot {
	return app.ChildSessionsOf(parentID)
}

func visibleProviderSubagents(ag *protocol.SessionSnapshot) []protocol.ProviderSubagent {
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

func childIsRunning(a protocol.SessionSnapshot) bool {
	if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || a.WaitingOn != nil {
		return true
	}
	for _, it := range a.BackgroundWork {
		if !it.Idle {
			return true
		}
	}
	return false
}

// childIsFinished mirrors the daemon's archive-finished rule: settled, nothing queued, waiting for nothing, no background work keeping it busy.
func childIsFinished(a protocol.SessionSnapshot) bool {
	switch a.Status {
	case protocol.SessionStatusIdle, protocol.SessionStatusError, protocol.SessionStatusClosed:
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

func childStatusLabel(cx *core.Scope, a protocol.SessionSnapshot) string {
	switch {
	case protocol.SessionNeedsInput(a):
		return locales.SubagentStatusAwaitingApproval(cx)
	case childIsRunning(a):
		return cmp.Or(theme.ActivityLabel(cx, protocol.SessionActivity(a)), locales.SubagentStatusRunning(cx))
	case protocol.SessionStateBucket(a) == protocol.BucketWaitingReset:
		return locales.SubagentStatusWaitingReset(cx)
	case a.Status == protocol.SessionStatusError:
		return locales.SubagentStatusFailed(cx)
	default:
		return locales.SubagentStatusIdle(cx)
	}
}

func childStatusVariant(a protocol.SessionSnapshot) ui.BadgeVariant {
	switch {
	case protocol.SessionNeedsInput(a):
		return ui.BadgeWarn
	case childIsRunning(a):
		return ui.BadgeAccent
	case protocol.SessionStateBucket(a) == protocol.BucketWaitingReset:
		return ui.BadgeWarn
	case a.Status == protocol.SessionStatusError:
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
	secs := int64(d.Round(time.Second) / time.Second)
	h := secs / 3600
	m := (secs % 3600) / 60
	s := secs % 60
	var buf [24]byte
	b := buf[:0]
	switch {
	case h > 0:
		b = strconv.AppendInt(b, h, 10)
		b = append(b, 'h', ' ')
		if m < 10 {
			b = append(b, '0')
		}
		b = strconv.AppendInt(b, m, 10)
		b = append(b, 'm')
	case m > 0:
		b = strconv.AppendInt(b, m, 10)
		b = append(b, 'm', ' ')
		if s < 10 {
			b = append(b, '0')
		}
		b = strconv.AppendInt(b, s, 10)
		b = append(b, 's')
	default:
		b = strconv.AppendInt(b, s, 10)
		b = append(b, 's')
	}
	return string(b)
}

// subagentLabel names a provider subagent by its task, falling back to its type; secondary is its type, unless that is the label, and the model it runs.
func subagentLabel(s protocol.ProviderSubagent) (label, secondary string) {
	label = strings.TrimSpace(s.Description)
	kind := strings.TrimSpace(s.Title)
	model := strings.TrimSpace(s.Subtitle)
	if label == "" {
		return kind, model
	}
	if kind == "" || model == "" {
		return label, kind + model
	}
	return label, kind + " · " + model
}

// trackPill is one compact pill in the composer track row.
func trackPill(cx *core.Scope, testID string, icon func() *core.SVG, text func() string, active func() bool, running func() bool, onPress func()) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.Button{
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
				Else: func(cx *core.Scope) core.Node { return theme.Icon(icon, 12, colors.Muted) },
			},
			theme.Textf(text, 11.5, ui.Medium, colors.Text),
		},
	}
}

// composerTrackSet is the selected session's tracks the composer tray shows as pills — the latest task list, the session's background work, its subagents and its side chats — each opening its panel, plus the subagent transcript and detach dialogs.
type composerTrackSet struct {
	app          *state.AppState
	todos        func() []protocol.TodoItem
	bgItems      func() []protocol.BackgroundWorkItem
	children     func() []protocol.SessionSnapshot
	sideChats    func() []protocol.SessionSnapshot
	providerSubs func() []protocol.ProviderSubagent
	detachTarget *core.Signal[detachRef]
}

func newComposerTracks(cx *core.Scope, app *state.AppState, timeline func() []protocol.TimelineRow) *composerTrackSet {
	var (
		cachedTodoSession string
		cachedTodoApply   uint64
		cachedTodoSeq     uint64
		cachedTodos       []protocol.TodoItem
	)
	todos := core.NewMemoFunc(cx, func() []protocol.TodoItem {
		id := app.SelectedSessionID.Get()
		rows := timeline()
		if id != "" && id == cachedTodoSession {
			if applySeq, _, todoSeq, ok := app.TimelineStreamCounters(id, rows); ok && applySeq != cachedTodoApply && todoSeq == cachedTodoSeq {
				cachedTodoApply = applySeq
				return cachedTodos
			}
		}
		out := latestTodos(rows)
		cachedTodoSession = id
		cachedTodos = out
		if applySeq, _, todoSeq, ok := app.TimelineStreamCounters(id, rows); ok {
			cachedTodoApply = applySeq
			cachedTodoSeq = todoSeq
		} else {
			cachedTodoApply = 0
			cachedTodoSeq = 0
		}
		return out
	}, slices.Equal).Get
	children := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot {
		if ag := app.SelectedSession(); ag != nil {
			return childSessions(app, ag.ID)
		}
		return nil
	}, func(a, b []protocol.SessionSnapshot) bool {
		return slices.EqualFunc(a, b, equalSessionSnapshot)
	}).Get
	sideChats := core.NewMemoFunc(cx, func() []protocol.SessionSnapshot {
		if ag := app.SelectedSession(); ag != nil {
			return app.SideChatsOf(ag.ID)
		}
		return nil
	}, func(a, b []protocol.SessionSnapshot) bool {
		return slices.EqualFunc(a, b, equalSessionSnapshot)
	}).Get
	providerSubs := core.NewMemoFunc(cx, func() []protocol.ProviderSubagent {
		return visibleProviderSubagents(app.SelectedSession())
	}, func(a, b []protocol.ProviderSubagent) bool {
		return slices.EqualFunc(a, b, equalProviderSubagent)
	}).Get
	return &composerTrackSet{
		app:   app,
		todos: todos,
		bgItems: func() []protocol.BackgroundWorkItem {
			if ag := app.SelectedSession(); ag != nil {
				return ag.BackgroundWork
			}
			return nil
		},
		children:     children,
		sideChats:    sideChats,
		providerSubs: providerSubs,
		detachTarget: core.NewSignal(cx, detachRef{}),
	}
}

func (t *composerTrackSet) subagentCount() int { return len(t.children()) + len(t.providerSubs()) }

func (t *composerTrackSet) runningSubagents() int {
	n := 0
	for _, c := range t.children() {
		if childIsRunning(c) {
			n++
		}
	}
	for _, s := range t.providerSubs() {
		if s.Status == protocol.ProviderSubagentRunning {
			n++
		}
	}
	return n
}

func (t *composerTrackSet) finishedSubagents() int {
	n := 0
	for _, c := range t.children() {
		if childIsFinished(c) {
			n++
		}
	}
	for _, s := range t.providerSubs() {
		if s.Status.Finished() {
			n++
		}
	}
	return n
}

// has reports whether track has anything to show (tracked).
func (t *composerTrackSet) has(track string) bool {
	switch track {
	case trackTasks:
		return len(t.todos()) > 0
	case trackBackground:
		return len(t.bgItems()) > 0
	case trackSubagents:
		return t.subagentCount() > 0
	case trackSideChats:
		return len(t.sideChats()) > 0
	}
	return false
}

// pills are the tracks' pills, each toggling its panel; active says whether a track's panel is open.
func (t *composerTrackSet) pills(cx *core.Scope, active func(track string) bool, toggle func(track string)) []core.Node {
	pill := func(track, testID string, icon func() *core.SVG, text func() string, running func() bool) core.Node {
		return core.Show{
			When: func() bool { return t.has(track) },
			Then: func(cx *core.Scope) core.Node {
				return trackPill(cx, testID, icon, text, func() bool { return active(track) }, running, func() { toggle(track) })
			},
		}
	}
	return []core.Node{
		pill(trackTasks, "track-pill-tasks", lucide.ListTodo, func() string {
			items := t.todos()
			done := 0
			for _, it := range items {
				if it.Status == "completed" {
					done++
				}
			}
			return locales.TrackTasksProgress(cx, strconv.Itoa(done), strconv.Itoa(len(items)))
		}, func() bool { return false }),
		pill(trackBackground, "track-pill-background", lucide.SquareTerminal, func() string {
			return locales.BackgroundWorkPill(cx, len(t.bgItems()))
		}, func() bool {
			for _, it := range t.bgItems() {
				if !it.Idle {
					return true
				}
			}
			return false
		}),
		pill(trackSubagents, "track-pill-subagents", lucide.Workflow, func() string {
			text := locales.SubagentsPill(cx, t.subagentCount())
			if n := t.runningSubagents(); n > 0 {
				text += " · " + locales.SubagentsRunning(cx, strconv.Itoa(n))
			}
			return text
		}, func() bool { return t.runningSubagents() > 0 }),
		pill(trackSideChats, "track-pill-side-chats", lucide.MessagesSquare, func() string {
			return locales.SideChatsPill(cx, len(t.sideChats()))
		}, func() bool {
			for _, c := range t.sideChats() {
				if childIsRunning(c) {
					return true
				}
			}
			return false
		}),
	}
}

// panel is the open track's panel, nil for anything else.
func (t *composerTrackSet) panel(cx *core.Scope, open func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return t.has(open()) },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "composer-track-panel",
				Style:  core.Style{CornerRadius: 10, BorderWidth: 1, Padding: core.Symmetric(8, 10), Gap: 6},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
				},
				Children: []core.Node{
					motion.Reveal{When: func() bool { return open() == trackTasks }, Then: func(cx *core.Scope) core.Node { return taskListPanel(cx, t.todos) }},
					motion.Reveal{When: func() bool { return open() == trackBackground }, Then: func(cx *core.Scope) core.Node { return backgroundWorkPanel(cx, t.app, t.bgItems) }},
					motion.Reveal{When: func() bool { return open() == trackSubagents }, Then: func(cx *core.Scope) core.Node {
						return subagentsPanel(cx, t.app, t.children, t.providerSubs, t.finishedSubagents, t.detachTarget)
					}},
					motion.Reveal{When: func() bool { return open() == trackSideChats }, Then: func(cx *core.Scope) core.Node { return sideChatsPanel(cx, t.app, t.sideChats) }},
				},
			}
		},
	}
}

// dialogs are the subagent transcript and the detach confirmation the subagents panel opens.
func (t *composerTrackSet) dialogs(cx *core.Scope) core.Node {
	detachTarget, app := t.detachTarget, t.app
	return core.Group{
		subagentTranscriptDialog(cx, app),
		motion.AlertDialog{
			TestID:    "subagent-detach-dialog",
			Open:      func() bool { return detachTarget.Get().ID != "" },
			TitleFunc: func() string { return locales.SubagentDetachTitle(cx) },
			DescriptionFunc: func() string {
				title := strings.TrimSpace(detachTarget.Get().Title)
				if title == "" || protocol.IsDefaultSessionTitle(title) {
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
					Variant:  ui.ButtonGhost,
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
			theme.Textf(title, 12, ui.Semibold, colors.Muted),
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
							theme.Icon(func() *core.SVG {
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
							core.EachFunc(items, func(it protocol.BackgroundWorkItem) string { return it.ID + it.StopToken }, equalBackgroundWorkItem,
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
											theme.Icon(backgroundKindIcon(it.Kind), 14, colors.Muted),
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
													theme.Textf(func() string {
														return backgroundKindLabel(cx, item().Kind) + " · " + formatElapsed(now.Get().Sub(item().StartedAt))
													}, 11, ui.Regular, colors.Muted),
												},
											},
											core.Show{
												When: func() bool { return item().CanStop },
												Then: func(cx *core.Scope) core.Node {
													return motion.Action{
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
															if ag := app.SelectedSession(); ag != nil {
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

func subagentsPanel(cx *core.Scope, app *state.AppState, children func() []protocol.SessionSnapshot, providerSubs func() []protocol.ProviderSubagent, finished func() int, detachTarget *core.Signal[detachRef]) core.Node {
	colors := ui.ColorsOf(cx)
	row := func(icon func() *core.SVG, label, secondary func() string, badge core.Node, actions ...core.Node) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
			Children: []core.Node{
				theme.Icon(icon, 14, colors.Muted),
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
						return motion.Action{
							TestID:   "subagents-archive-finished",
							TextFunc: func() string { return locales.SubagentsArchiveFinished(cx) },
							Icon:     lucide.Archive,
							Variant:  ui.ButtonGhost,
							Size:     ui.SizeSmall,
							OnPress: func() {
								if ag := app.SelectedSession(); ag != nil {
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
							core.EachFunc(children, func(a protocol.SessionSnapshot) string { return a.ID }, equalSessionSnapshot,
								func(cx *core.Scope, item func() protocol.SessionSnapshot, _ func() int) core.Node {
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
											motion.Badge{TextFunc: func() string { return childStatusLabel(cx, item()) }, VariantFunc: func() ui.BadgeVariant { return childStatusVariant(item()) }},
											motion.IconButton{TestID: "subagent-open-" + id, Icon: lucide.ExternalLink, Size: 22, LabelFunc: func() string { return locales.SubagentOpen(cx) }, OnPress: func() { app.SelectSession(id) }},
											core.Show{
												When: func() bool { return childIsFinished(item()) },
												Then: func(cx *core.Scope) core.Node {
													return motion.IconButton{TestID: "subagent-archive-" + id, Icon: lucide.Archive, Size: 22, LabelFunc: func() string { return locales.SubagentArchive(cx) }, OnPress: func() { app.ArchiveSubagent(id) }}
												},
											},
											motion.IconButton{TestID: "subagent-detach-" + id, Icon: lucide.Unlink, Size: 22, LabelFunc: func() string { return locales.SubagentDetach(cx) }, OnPress: func() { detachTarget.Set(detachRef{ID: item().ID, Title: item().Title}) }},
										)},
									}
								}),
							core.EachFunc(providerSubs, func(s protocol.ProviderSubagent) string { return s.ID }, equalProviderSubagent,
								func(cx *core.Scope, item func() protocol.ProviderSubagent, _ func() int) core.Node {
									sub := item()
									return core.View{
										TestID: "provider-subagent-row-" + sub.ID,
										Children: []core.Node{row(lucide.Workflow,
											func() string { l, _ := subagentLabel(item()); return l },
											func() string { _, s := subagentLabel(item()); return s },
											motion.Badge{TextFunc: func() string { return subagentStatusLabel(cx, item().Status) }, VariantFunc: func() ui.BadgeVariant { return subagentStatusVariant(item().Status) }},
											motion.IconButton{TestID: "provider-subagent-open-" + sub.ID, Icon: lucide.ExternalLink, Size: 22, LabelFunc: func() string { return locales.SubagentOpen(cx) }, OnPress: func() {
												app.OpenSubagentTranscript(sub.ParentSessionID, sub.ID)
											}},
											core.Show{
												When: func() bool { return item().Status.Finished() },
												Then: func(cx *core.Scope) core.Node {
													return motion.IconButton{TestID: "provider-subagent-dismiss-" + sub.ID, Icon: lucide.X, Size: 22, LabelFunc: func() string { return locales.SubagentDismiss(cx) }, OnPress: func() {
														app.DismissProviderSubagent(sub.ParentSessionID, sub.ID)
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

// subagentParentCallout links a child session back to its parent and lets it detach into a standalone session.
func subagentParentCallout(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	confirm := core.NewSignal(cx, false)
	parentTitle := func() string {
		ag := app.SelectedSession()
		if ag == nil {
			return ""
		}
		for _, a := range app.Sessions.Get() {
			if a.ID == ag.ParentSessionID {
				return a.Title
			}
		}
		return ""
	}
	return core.Group{
		core.Show{
			When: func() bool {
				ag := app.SelectedSession()
				return ag != nil && ag.ParentSessionID != ""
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
						motion.Button{
							TestID:    "subagent-parent-open",
							LabelFunc: func() string { return nonEmpty(parentTitle(), locales.SubagentParent(cx)) },
							Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 6, Padding: core.Symmetric(5, 7), CornerRadius: 6},
							Children: []core.Node{
								theme.Icon(lucide.ArrowLeft, 13, colors.Muted),
								core.Text{ContentFunc: func() string { return nonEmpty(parentTitle(), locales.SubagentParent(cx)) }, MaxLines: 1,
									Style: core.Style{FontSize: 12, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
							},
							OnPress: func(core.PressEvent) {
								if ag := app.SelectedSession(); ag != nil && ag.ParentSessionID != "" {
									app.OpenTaskEntry(state.TaskEntry{SessionID: ag.ParentSessionID})
								}
							},
						},
						motion.Action{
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
		motion.AlertDialog{
			TestID:    "subagent-parent-detach-dialog",
			Open:      confirm.Get,
			TitleFunc: func() string { return locales.SubagentDetachTitle(cx) },
			DescriptionFunc: func() string {
				title := ""
				if ag := app.SelectedSession(); ag != nil {
					title = strings.TrimSpace(ag.Title)
				}
				if title == "" || protocol.IsDefaultSessionTitle(title) {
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
				{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { confirm.Set(false) }},
				{TestID: "subagent-parent-detach-confirm", TextFunc: func() string { return locales.SubagentDetach(cx) }, Default: true, OnPress: func() {
					confirm.Set(false)
					if ag := app.SelectedSession(); ag != nil {
						app.DetachSubagent(ag.ID)
					}
				}},
			},
		},
	}
}

// subagentAt is the provider subagent ref names (tracked), false when its parent does not list it.
func subagentAt(app *state.AppState, ref state.SubagentRef) (protocol.ProviderSubagent, bool) {
	if ref.SubagentID == "" {
		return protocol.ProviderSubagent{}, false
	}
	for _, a := range app.Sessions.Get() {
		if a.ID != ref.ParentSessionID {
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

// subagentTranscriptDialog shows a provider subagent's own timeline, live while it runs.
func subagentTranscriptDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	viewer := app.SubagentViewer()
	if cx.Env().Idiom() == core.IdiomPhone {
		return subagentTranscriptSheet(cx, app)
	}
	descriptor := func() (protocol.ProviderSubagent, bool) { return subagentAt(app, viewer.Get()) }
	rows := func() []protocol.TimelineRow {
		ref := viewer.Get()
		if ref.SubagentID == "" {
			return nil
		}
		return app.SubagentTimelineSignal(ref.ParentSessionID, ref.SubagentID).Get()
	}
	return motion.Dialog{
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
							motion.Badge{
								TextFunc:    func() string { s, _ := descriptor(); return subagentStatusLabel(cx, s.Status) },
								VariantFunc: func() ui.BadgeVariant { s, _ := descriptor(); return subagentStatusVariant(s.Status) },
							},
							theme.Textf(func() string {
								s, _ := descriptor()
								_, secondary := subagentLabel(s)
								return secondary
							}, 12, ui.Regular, colors.Muted),
							core.View{Style: core.Style{FlexGrow: 1}},
							motion.IconButton{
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
							return theme.Textf(func() string { return locales.SubagentTranscriptEmpty(cx) }, 12.5, ui.Regular, colors.Muted)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Scroll{
								TestID: "subagent-transcript",
								Style:  core.Style{MaxHeight: core.Pt(440)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 10, Padding: core.Edges{Right: 6}},
										Children: []core.Node{
											core.EachFunc(rows, func(r protocol.TimelineRow) int64 { return r.Sequence }, equalTimelineRow,
												func(cx *core.Scope, item func() protocol.TimelineRow, _ func() int) core.Node {
													return subagentTimelineRow(cx, app, item)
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
func subagentTimelineRow(cx *core.Scope, app *state.AppState, item func() protocol.TimelineRow) core.Node {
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
				theme.Icon(toolIcon(item().Item.Detail), 13, colors.Muted),
				core.Text{ContentFunc: func() string { return item().Item.ToolName }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
				core.Text{ContentFunc: func() string { return toolSummary(item().Item.Detail) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
				theme.ToolStatusMark(cx, func() protocol.TimelineItem { return item().Item }),
			},
		}
	default:
		return ui.TextView{
			MarkdownFunc: func() string { return item().Item.Text },
			StyleOf:      theme.CodeText(app),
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
	for _, a := range app.Sessions.Get() {
		if a.ID != row.SessionID {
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
