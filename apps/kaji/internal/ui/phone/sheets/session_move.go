package sheets

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionMoveSheet is sessionMoveDialog on a phone: the computers to pick from and what the move carries, and then how far it has come.
func SessionMoveSheet(cx *core.Scope, app *state.AppState, move func() *protocol.SessionMoveSnapshot, hostName func() string) core.Node {
	mv := app.SessionMove
	open := func() bool { return mv.SessionID.Get() != "" }
	shown := whileOpen(cx, open, move)
	return phone.Sheet{TestID: "session-move-dialog", Open: open, OnClose: mv.Close, Title: func() string { return locales.SessionMoveTitle(cx) }, Children: []core.Node{
		core.Show{When: func() bool { return shown() != nil }, Then: func(cx *core.Scope) core.Node {
			return sessionMoveSteps(cx, app, func() protocol.SessionMoveSnapshot {
				if m := shown(); m != nil {
					return *m
				}
				return protocol.SessionMoveSnapshot{}
			})
		}, Else: func(cx *core.Scope) core.Node { return sessionMoveChoices(cx, app, open, hostName) }},
	}}
}

// sessionMoveChoices picks the computer and whether the session stays here too, over what goes along and what is in the way.
func sessionMoveChoices(cx *core.Scope, app *state.AppState, open func() bool, hostName func() string) core.Node {
	mv, colors := app.SessionMove, phone.ColorsOf(cx)
	estimate := whileOpen(cx, open, mv.Estimate.Get)
	est := func() protocol.SessionMoveEstimate {
		if e := estimate(); e != nil {
			return *e
		}
		return protocol.SessionMoveEstimate{}
	}
	copies := func() bool { return mv.Mode.Get() == protocol.SessionMoveModeCopy }
	fact := func(text func() string, style core.Style) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(text, style, colors.Muted, 0) }}
	}
	return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
		core.Show{When: func() bool { return len(mv.Hosts()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Pad(0, phone.Label(func() string { return locales.SessionMoveNoHosts(cx) }, phone.TypeBody, colors.Muted, 0))
		}, Else: func(cx *core.Scope) core.Node {
			return core.View{TestID: "session-move-host", Children: []core.Node{core.Each(mv.Hosts, func(h protocol.ConnectedHost) string { return h.ID }, func(cx *core.Scope, host func() protocol.ConnectedHost, _ func() int) core.Node {
				id := core.Untracked(cx, host).ID
				row := phone.ActionRow{TestID: "session-move-host-" + id, Icon: lucide.Monitor, Text: func() string {
					if host().Status != "online" {
						return locales.SessionMoveHostOffline(cx, host().Name)
					}
					return host().Name
				}, Checked: func() bool { return mv.HostID.Get() == id }, OnPress: func() { mv.SetHost(id) }}
				return core.Group{row, phone.Hairline(cx, row.Edge())}
			})}}
		}},
		phone.Pad(8,
			phone.Segments(cx, "session-move-mode-", []string{protocol.SessionMoveModeMove, protocol.SessionMoveModeCopy}, func(mode string) string {
				if mode == protocol.SessionMoveModeCopy {
					return locales.SessionMoveModeCopy(cx)
				}
				return locales.SessionMoveModeMove(cx)
			}, func(mode string) string { return mode }, mv.Mode.Get, mv.Mode.Set),
			// Moving takes the session away from here, which its name alone does not say.
			core.Show{When: func() bool { return !copies() }, Then: func(cx *core.Scope) core.Node {
				return phone.Label(func() string { return locales.SessionMoveModeMoveHint(cx) }, phone.TypeBody, colors.Muted, 0)
			}},
		),
		core.Show{When: mv.Estimating.Get, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 22, LineWidth: 2, Tint: colors.Muted}}}
		}},
		core.Show{When: func() bool { return mv.EstimateErr.Get() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Pad(0, phone.Label(mv.EstimateErr.Get, phone.TypeBody, colors.Danger, 0))
		}},
		core.Show{When: func() bool { return estimate() != nil }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "session-move-estimate", Style: core.Style{Gap: 8}, Children: []core.Node{
				phone.Pad(4,
					core.Show{When: func() bool { return formdata.SessionMoveCounts(est()) }, Then: func(cx *core.Scope) core.Node {
						return core.Text{TestID: "session-move-summary", ContentFunc: func() string { return formdata.SessionMoveSummary(cx, est()) }, Style: phone.TypeBody, StyleFunc: theme.Colored(colors.Text)}
					}},
					fact(func() string { return est().Branch }, phone.TypeMonoName),
					fact(func() string {
						if p := est().Project; p != "" {
							return locales.SessionMoveProject(cx, p)
						}
						return ""
					}, phone.TypeBody),
					fact(func() string {
						if n := len(est().Skipped); n > 0 {
							return locales.SessionMoveSkipped(cx, n)
						}
						return ""
					}, phone.TypeBody),
					core.Each(func() []protocol.SessionMoveBlocker { return est().Blockers }, func(b protocol.SessionMoveBlocker) string { return b.Code }, func(cx *core.Scope, blocker func() protocol.SessionMoveBlocker, _ func() int) core.Node {
						tint := colors.Danger
						if core.Untracked(cx, blocker).Code == protocol.SessionMoveBlockProjectMissing {
							tint = colors.Muted
						}
						return core.View{TestID: "session-move-blocker-" + core.Untracked(cx, blocker).Code, Children: []core.Node{phone.Label(func() string { return formdata.SessionMoveBlockerText(cx, est(), blocker(), hostName()) }, phone.TypeBody, tint, 0)}}
					}),
				),
				core.Show{When: func() bool { return est().HasBlocker(protocol.SessionMoveBlockProjectMissing) }, Then: func(cx *core.Scope) core.Node {
					return phone.ActionRow{TestID: "session-move-add-project", Icon: lucide.FolderGit2, Text: func() string { return locales.SessionMoveAddProject(cx, hostName()) }, Checked: mv.AddProject.Get, OnPress: func() { mv.AddProject.Update(func(on bool) bool { return !on }) }}
				}},
			}}
		}},
		phone.Pad(0, phone.Button{TestID: "session-move-start", Kind: phone.Primary, Text: func() string { return formdata.SessionMoveStartText(cx, copies(), hostName()) }, Disabled: func() bool { return !mv.CanStart() || !phone.Online(app) }, OnPress: mv.Start}),
	}}
}

// sessionMoveSteps follows a move to its end, and offers what can be done about it.
func sessionMoveSteps(cx *core.Scope, app *state.AppState, m func() protocol.SessionMoveSnapshot) core.Node {
	mv, colors := app.SessionMove, phone.ColorsOf(cx)
	result := func() protocol.SessionImportResult {
		if r := m().Result; r != nil {
			return *r
		}
		return protocol.SessionImportResult{}
	}
	return core.View{TestID: "session-move-progress", Children: []core.Node{phone.Pad(12,
		core.Text{TestID: "session-move-phase", ContentFunc: func() string { return formdata.SessionMovePhase(cx, m()) }, Style: phone.TypeLabel, StyleFunc: theme.Colored(colors.Text)},
		core.Show{When: func() bool { return !m().Finished() }, Then: func(cx *core.Scope) core.Node {
			return ui.Progress{TestID: "session-move-bar", Value: func() float32 { return formdata.SessionMovePercent(m()) }, Indeterminate: func() bool { return formdata.SessionMoveUncounted(m()) }, LabelFunc: func() string { return locales.SessionMoveTitle(cx) }}
		}},
		core.Show{When: func() bool { return !m().Finished() && m().TotalBytes > 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Label(func() string { return formdata.SessionMoveSpeed(cx, m()) }, phone.TypeMeta, colors.Muted, 1)
		}},
		core.Show{When: func() bool { return m().Error != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string { return m().Error }, phone.TypeBody, colors.Danger, 0)
		}},
		core.Show{When: func() bool { return m().Result != nil }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "session-move-receipt", Style: core.Style{Gap: 4}, Children: []core.Node{
				phone.Label(func() string { return result().Branch }, phone.TypeMonoName, colors.Muted, 2),
				core.Show{When: func() bool { return len(result().Skipped) > 0 }, Then: func(cx *core.Scope) core.Node {
					return core.Group{
						phone.Label(func() string { return locales.SessionMoveSkipped(cx, len(result().Skipped)) }, phone.TypeBody, colors.Muted, 0),
						core.Each(func() []protocol.SessionMoveSkipped { return result().Skipped }, func(s protocol.SessionMoveSkipped) string { return s.Path }, func(cx *core.Scope, s func() protocol.SessionMoveSkipped, _ func() int) core.Node {
							return phone.Label(func() string { return s().Path + " · " + s().Reason }, phone.TypeMeta, colors.Faint, 2)
						}),
					}
				}},
			}}
		}},
		core.Show{When: func() bool { return m().Cancelable() }, Then: func(cx *core.Scope) core.Node {
			return phone.DangerAction(cx, "session-move-cancel", func() string { return locales.SessionMoveCancel(cx) }, nil, mv.Cancel)
		}},
		core.Show{When: func() bool {
			return m().Phase == protocol.SessionMoveFailed || m().Phase == protocol.SessionMoveCanceled
		}, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "session-move-retry", Kind: phone.Primary, Text: func() string { return locales.SessionMoveRetry(cx) }, OnPress: mv.Retry}
		}},
		core.Show{When: func() bool { return m().Phase == protocol.SessionMoveDone && m().Result != nil }, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "session-move-open", Kind: phone.Primary, Text: func() string { return locales.SessionMoveOpen(cx, m().HostName) }, OnPress: func() {
				r := core.Untracked(cx, result)
				mv.OpenMovedSession(r.ServerID, r.SessionID)
			}}
		}},
	)}}
}
