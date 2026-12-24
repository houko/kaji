package modals

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// agentMoveSheet is agentMoveDialog on a phone: the computers to pick from and what the move carries, and then how far it has come.
func agentMoveSheet(cx *core.Scope, app *state.AppState, move func() *protocol.AgentMoveSnapshot, hostName func() string) core.Node {
	mv := app.AgentMove
	open := func() bool { return mv.AgentID.Get() != "" }
	shown := whileOpen(cx, open, move)
	return phone.Sheet{TestID: "agent-move-dialog", Open: open, OnClose: mv.Close, Title: func() string { return locales.AgentMoveTitle(cx) }, Children: []core.Node{
		core.Show{When: func() bool { return shown() != nil }, Then: func(cx *core.Scope) core.Node {
			return agentMoveSteps(cx, app, func() protocol.AgentMoveSnapshot {
				if m := shown(); m != nil {
					return *m
				}
				return protocol.AgentMoveSnapshot{}
			})
		}, Else: func(cx *core.Scope) core.Node { return agentMoveChoices(cx, app, open, hostName) }},
	}}
}

// agentMoveChoices picks the computer and whether the agent stays here too, over what goes along and what is in the way.
func agentMoveChoices(cx *core.Scope, app *state.AppState, open func() bool, hostName func() string) core.Node {
	mv, colors := app.AgentMove, phone.ColorsOf(cx)
	estimate := whileOpen(cx, open, mv.Estimate.Get)
	est := func() protocol.AgentMoveEstimate {
		if e := estimate(); e != nil {
			return *e
		}
		return protocol.AgentMoveEstimate{}
	}
	copies := func() bool { return mv.Mode.Get() == protocol.AgentMoveModeCopy }
	fact := func(text func() string, style core.Style) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(text, style, colors.Muted, 0) }}
	}
	return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
		core.Show{When: func() bool { return len(mv.Hosts()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Pad(0, phone.Label(func() string { return locales.AgentMoveNoHosts(cx) }, phone.TypeBody, colors.Muted, 0))
		}, Else: func(cx *core.Scope) core.Node {
			return core.View{TestID: "agent-move-host", Children: []core.Node{core.Each(mv.Hosts, func(h protocol.ConnectedHost) string { return h.ID }, func(cx *core.Scope, host func() protocol.ConnectedHost, _ func() int) core.Node {
				id := core.Untracked(cx, host).ID
				row := phone.ActionRow{TestID: "agent-move-host-" + id, Icon: lucide.Monitor, Text: func() string {
					if host().Status != "online" {
						return locales.AgentMoveHostOffline(cx, host().Name)
					}
					return host().Name
				}, Checked: func() bool { return mv.HostID.Get() == id }, OnPress: func() { mv.SetHost(id) }}
				return core.Group{row, phone.Hairline(cx, row.Edge())}
			})}}
		}},
		phone.Pad(8,
			phone.Segments(cx, "agent-move-mode-", []string{protocol.AgentMoveModeMove, protocol.AgentMoveModeCopy}, func(mode string) string {
				if mode == protocol.AgentMoveModeCopy {
					return locales.AgentMoveModeCopy(cx)
				}
				return locales.AgentMoveModeMove(cx)
			}, func(mode string) string { return mode }, mv.Mode.Get, mv.Mode.Set),
			// Moving takes the agent away from here, which its name alone does not say.
			core.Show{When: func() bool { return !copies() }, Then: func(cx *core.Scope) core.Node {
				return phone.Label(func() string { return locales.AgentMoveModeMoveHint(cx) }, phone.TypeBody, colors.Muted, 0)
			}},
		),
		core.Show{When: mv.Estimating.Get, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 22, LineWidth: 2, Tint: colors.Muted}}}
		}},
		core.Show{When: func() bool { return mv.EstimateErr.Get() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Pad(0, phone.Label(mv.EstimateErr.Get, phone.TypeBody, colors.Danger, 0))
		}},
		core.Show{When: func() bool { return estimate() != nil }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "agent-move-estimate", Style: core.Style{Gap: 8}, Children: []core.Node{
				phone.Pad(4,
					core.Show{When: func() bool { return agentMoveCounts(est()) }, Then: func(cx *core.Scope) core.Node {
						return core.Text{TestID: "agent-move-summary", ContentFunc: func() string { return agentMoveSummary(cx, est()) }, Style: phone.TypeBody, StyleFunc: theme.Colored(colors.Text)}
					}},
					fact(func() string { return est().Branch }, phone.TypeMonoName),
					fact(func() string {
						if p := est().Project; p != "" {
							return locales.AgentMoveProject(cx, p)
						}
						return ""
					}, phone.TypeBody),
					fact(func() string {
						if n := len(est().Skipped); n > 0 {
							return locales.AgentMoveSkipped(cx, n)
						}
						return ""
					}, phone.TypeBody),
					core.Each(func() []protocol.AgentMoveBlocker { return est().Blockers }, func(b protocol.AgentMoveBlocker) string { return b.Code }, func(cx *core.Scope, blocker func() protocol.AgentMoveBlocker, _ func() int) core.Node {
						tint := colors.Danger
						if core.Untracked(cx, blocker).Code == protocol.AgentMoveBlockProjectMissing {
							tint = colors.Muted
						}
						return core.View{TestID: "agent-move-blocker-" + core.Untracked(cx, blocker).Code, Children: []core.Node{phone.Label(func() string { return agentMoveBlockerText(cx, est(), blocker(), hostName()) }, phone.TypeBody, tint, 0)}}
					}),
				),
				core.Show{When: func() bool { return est().HasBlocker(protocol.AgentMoveBlockProjectMissing) }, Then: func(cx *core.Scope) core.Node {
					return phone.ActionRow{TestID: "agent-move-add-project", Icon: lucide.FolderGit2, Text: func() string { return locales.AgentMoveAddProject(cx, hostName()) }, Checked: mv.AddProject.Get, OnPress: func() { mv.AddProject.Update(func(on bool) bool { return !on }) }}
				}},
			}}
		}},
		phone.Pad(0, phone.Button{TestID: "agent-move-start", Kind: phone.Primary, Text: func() string { return agentMoveStartText(cx, copies(), hostName()) }, Disabled: func() bool { return !mv.CanStart() || !phone.Online(app) }, OnPress: mv.Start}),
	}}
}

// agentMoveSteps follows a move to its end, and offers what can be done about it.
func agentMoveSteps(cx *core.Scope, app *state.AppState, m func() protocol.AgentMoveSnapshot) core.Node {
	mv, colors := app.AgentMove, phone.ColorsOf(cx)
	result := func() protocol.AgentImportResult {
		if r := m().Result; r != nil {
			return *r
		}
		return protocol.AgentImportResult{}
	}
	return core.View{TestID: "agent-move-progress", Children: []core.Node{phone.Pad(12,
		core.Text{TestID: "agent-move-phase", ContentFunc: func() string { return agentMovePhase(cx, m()) }, Style: phone.TypeLabel, StyleFunc: theme.Colored(colors.Text)},
		core.Show{When: func() bool { return !m().Finished() }, Then: func(cx *core.Scope) core.Node {
			return ui.Progress{TestID: "agent-move-bar", Value: func() float32 { return agentMovePercent(m()) }, Indeterminate: func() bool { return agentMoveUncounted(m()) }, LabelFunc: func() string { return locales.AgentMoveTitle(cx) }}
		}},
		core.Show{When: func() bool { return !m().Finished() && m().TotalBytes > 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Label(func() string { return agentMoveSpeed(cx, m()) }, phone.TypeMeta, colors.Muted, 1)
		}},
		core.Show{When: func() bool { return m().Error != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string { return m().Error }, phone.TypeBody, colors.Danger, 0)
		}},
		core.Show{When: func() bool { return m().Result != nil }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "agent-move-receipt", Style: core.Style{Gap: 4}, Children: []core.Node{
				phone.Label(func() string { return result().Branch }, phone.TypeMonoName, colors.Muted, 2),
				core.Show{When: func() bool { return len(result().Skipped) > 0 }, Then: func(cx *core.Scope) core.Node {
					return core.Group{
						phone.Label(func() string { return locales.AgentMoveSkipped(cx, len(result().Skipped)) }, phone.TypeBody, colors.Muted, 0),
						core.Each(func() []protocol.AgentMoveSkipped { return result().Skipped }, func(s protocol.AgentMoveSkipped) string { return s.Path }, func(cx *core.Scope, s func() protocol.AgentMoveSkipped, _ func() int) core.Node {
							return phone.Label(func() string { return s().Path + " · " + s().Reason }, phone.TypeMeta, colors.Faint, 2)
						}),
					}
				}},
			}}
		}},
		core.Show{When: func() bool { return m().Cancelable() }, Then: func(cx *core.Scope) core.Node {
			return phone.DangerAction(cx, "agent-move-cancel", func() string { return locales.AgentMoveCancel(cx) }, nil, mv.Cancel)
		}},
		core.Show{When: func() bool {
			return m().Phase == protocol.AgentMoveFailed || m().Phase == protocol.AgentMoveCanceled
		}, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "agent-move-retry", Kind: phone.Primary, Text: func() string { return locales.AgentMoveRetry(cx) }, OnPress: mv.Retry}
		}},
		core.Show{When: func() bool { return m().Phase == protocol.AgentMoveDone && m().Result != nil }, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "agent-move-open", Kind: phone.Primary, Text: func() string { return locales.AgentMoveOpen(cx, m().HostName) }, OnPress: func() {
				r := core.Untracked(cx, result)
				mv.OpenMovedAgent(r.ServerID, r.AgentID)
			}}
		}},
	)}}
}
