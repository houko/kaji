package workspace

import (
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// workerMenuItem shows in the chat's ⋯ menu what the open agent's worker does, and opens its details. It is absent on hosts whose sessions run in the daemon.
func workerMenuItem(cx *core.Scope, app *state.AppState, open func()) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return app.ServerInfo.Get().Features.AgentWorker },
		Then: func(cx *core.Scope) core.Node {
			return core.Group{
				motion.MenuItem{
					TestID:   "chat-more-worker",
					Icon:     lucide.Cpu,
					TextFunc: func() string { return locales.WorkerTitle(cx) },
					Trailing: theme.Textf(func() string {
						w, known := app.SelectedAgentWorker()
						switch {
						case !known:
							return ""
						case w == nil:
							return locales.WorkerNone(cx)
						}
						return workerStateName(cx, w.State) + " · v" + w.Version
					}, 11.5, ui.Regular, colors.Muted),
					OnSelect: open,
				},
				ui.MenuSeparator{},
			}
		},
	}
}

func workerStateName(cx *core.Scope, st string) string {
	switch st {
	case protocol.WorkerRunning:
		return locales.WorkerRunning(cx)
	case protocol.WorkerBackground:
		return locales.WorkerBackground(cx)
	}
	return locales.WorkerIdle(cx)
}

// workerDialog describes the open agent's worker and follows it: which build it runs, what it does since when, and the daemon it is attached to.
func workerDialog(cx *core.Scope, app *state.AppState, open *core.Signal[bool]) core.Node {
	return motion.Dialog{
		TestID:       "session-worker-dialog",
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		TitleFunc:    func() string { return locales.WorkerTitle(cx) },
		Style:        core.Style{Width: core.Pt(440)},
		Children: []core.Node{core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
			colors, now := ui.ColorsOf(cx), workspace.EverySecond(cx)
			worker := func() protocol.AgentWorker {
				if w, _ := app.SelectedAgentWorker(); w != nil {
					return *w
				}
				return protocol.AgentWorker{}
			}
			exists := func() bool { w, _ := app.SelectedAgentWorker(); return w != nil }
			ago := func(at *time.Time) string {
				if at == nil {
					return ""
				}
				return workspace.FormatElapsed(app.HostTime(now()).Sub(*at))
			}
			join := func(a, b string) string {
				if b == "" {
					return a
				}
				return a + " · " + b
			}
			row := func(testID string, label, value func() string) core.Node {
				return core.View{
					TestID:    testID,
					Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16, Padding: core.Symmetric(6, 4), Borders: core.Edges{Bottom: 1}},
					StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
					Children: []core.Node{
						theme.Textf(label, 12.5, ui.Regular, colors.Muted),
						theme.Textf(value, 12.5, ui.Semibold, colors.Text),
					},
				}
			}
			note := func(text func() string) core.Node { return theme.Textf(text, 12, ui.Regular, colors.Muted) }
			return core.View{Style: core.Style{Gap: 10, Width: core.Pct(100)}, Children: []core.Node{
				note(func() string {
					if !exists() {
						return locales.WorkerNoneDetail(cx)
					}
					return locales.WorkerDetail(cx)
				}),
				core.Show{When: exists, Then: func(cx *core.Scope) core.Node {
					return core.View{Children: []core.Node{
						row("worker-state", func() string { return locales.WorkerState(cx) }, func() string {
							w := worker()
							if w.State == protocol.WorkerIdle {
								return join(workerStateName(cx, w.State), ago(w.IdleSince))
							}
							return workerStateName(cx, w.State)
						}),
						row("worker-turn", func() string { return locales.WorkerTurn(cx) }, func() string {
							w := worker()
							if w.TurnID == "" {
								return "—"
							}
							return join(w.TurnID, ago(w.TurnStartedAt))
						}),
						row("worker-version", func() string { return locales.WorkerVersion(cx) }, func() string { return "v" + worker().Version }),
						row("worker-process", func() string { return locales.WorkerProcess(cx) }, func() string {
							w, up := worker(), ""
							if t := ago(w.StartedAt); t != "" {
								up = locales.ClusterUptime(cx, t)
							}
							return join("PID "+strconv.Itoa(w.PID), up)
						}),
						row("worker-daemon", func() string { return locales.WorkerDaemon(cx) }, func() string {
							w := worker()
							return "v" + w.DaemonVersion + " · PID " + strconv.Itoa(w.DaemonPID)
						}),
					}}
				}},
				core.Show{When: func() bool { return worker().Outdated }, Then: func(cx *core.Scope) core.Node {
					return note(func() string { return locales.WorkerOutdated(cx) })
				}},
			}}
		}}},
	}
}
