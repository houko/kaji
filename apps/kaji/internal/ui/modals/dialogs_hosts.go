package modals

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// parsePortField reads an optional port field: empty means the default (0) and unparsable text becomes -1 so validation reports the allowed range.
func parsePortField(v string) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return -1
	}
	return n
}

// sshHostFields are the add-host inputs for a daemon reached over SSH (Paseo add-remote-ssh-host-modal.tsx), with the ~/.ssh/config host picker and the step that installs and starts kaji on the host.
func sshHostFields(cx *core.Scope, app *state.AppState, errVal, target, sshPort, daemonPort, daemonPassword *core.Signal[string]) core.Node {
	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			sshAliasPicker(cx, app, target, sshPort),
			modalFieldErr(cx, func() string { return locales.HostSSHTarget(cx) }, errVal.Get,
				motion.Input{
					TestID:      "add-host-ssh-target",
					Value:       target.Get,
					OnChange:    target.Set,
					Placeholder: "user@host",
					LabelFunc:   func() string { return locales.HostSSHTarget(cx) },
				}),
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 10},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
						Children: []core.Node{
							modalField(cx, func() string { return locales.HostSSHPort(cx) }, "",
								motion.Input{
									TestID:      "add-host-ssh-port",
									Value:       sshPort.Get,
									OnChange:    sshPort.Set,
									Placeholder: "22",
									LabelFunc:   func() string { return locales.HostSSHPort(cx) },
								}),
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
						Children: []core.Node{
							modalField(cx, func() string { return locales.HostDaemonPort(cx) }, "",
								motion.Input{
									TestID:      "add-host-daemon-port",
									Value:       daemonPort.Get,
									OnChange:    daemonPort.Set,
									Placeholder: "6767",
									LabelFunc:   func() string { return locales.HostDaemonPort(cx) },
								}),
						},
					},
				},
			},
			modalField(cx, func() string { return locales.HostDaemonPassword(cx) }, "", daemonPasswordInput(cx, daemonPassword)),
			sshSetupPanel(cx, app, func() {
				app.SetupSSHHost(target.GetUntracked(), parsePortField(sshPort.GetUntracked()), parsePortField(daemonPort.GetUntracked()))
			}),
		},
	}
}

// anyTLSForm holds what the AnyTLS tab of the add computer dialog asks for. The phone's sheet uses the last two for a pasted anytls:// link.
type anyTLSForm struct {
	server, password, fingerprint, daemon, credential *core.Signal[string]
}

func newAnyTLSForm(cx *core.Scope) anyTLSForm {
	field := func() *core.Signal[string] { return core.NewSignal(cx, "") }
	return anyTLSForm{field(), field(), field(), field(), field()}
}

func (f anyTLSForm) reset() {
	for _, v := range []*core.Signal[string]{f.server, f.password, f.fingerprint, f.daemon, f.credential} {
		v.Set("")
	}
}

func (f anyTLSForm) host(name string) state.AnyTLSHost {
	return state.AnyTLSHost{Name: name, Server: f.server.GetUntracked(), Password: f.password.GetUntracked(), Fingerprint: f.fingerprint.GetUntracked(), Daemon: f.daemon.GetUntracked(), Credential: f.credential.GetUntracked()}
}

// anyTLSHostFields asks for a computer behind an AnyTLS server. A complete anytls:// link in the first field is enough by itself.
func anyTLSHostFields(cx *core.Scope, f anyTLSForm, errVal *core.Signal[string]) core.Node {
	input := func(id, placeholder string, label func() string, value *core.Signal[string]) core.Node {
		return motion.Input{TestID: id, Value: value.Get, OnChange: value.Set, Placeholder: placeholder, NoAutoCorrect: true, LabelFunc: label}
	}
	server := func() string { return locales.HostAnyTLSServer(cx) }
	password := func() string { return locales.HostAnyTLSPassword(cx) }
	fingerprint := func() string { return locales.HostAnyTLSFingerprint(cx) }
	daemon := func() string { return locales.HostAnyTLSDaemon(cx) }
	credential := func() string { return locales.HostAnyTLSCredential(cx) }
	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			modalFieldErr(cx, server, errVal.Get, input("add-host-anytls-server", "home.example.com:8443", server, f.server)),
			modalField(cx, password, "", maskedInput(cx, "add-host-anytls-password", password, f.password)),
			modalField(cx, fingerprint, "", input("add-host-anytls-fingerprint", "SHA-256", fingerprint, f.fingerprint)),
			modalField(cx, daemon, "", input("add-host-anytls-daemon", "192.168.1.10:6767", daemon, f.daemon)),
			modalField(cx, credential, "", maskedInput(cx, "add-host-anytls-credential", credential, f.credential)),
		},
	}
}

// daemonPasswordInput is the optional remote daemon password (Paseo add-remote-ssh-host-modal.tsx).
func daemonPasswordInput(cx *core.Scope, password *core.Signal[string]) core.Node {
	return maskedInput(cx, "add-host-ssh-daemon-password", func() string { return locales.HostDaemonPassword(cx) }, password)
}

// maskedInput is a secret, masked unless the user reveals it to check what they typed.
func maskedInput(cx *core.Scope, id string, label func() string, password *core.Signal[string]) core.Node {
	visible := core.NewSignal(cx, false)
	field := func(masked bool) core.Node {
		return motion.Input{
			TestID:        id,
			Value:         password.Get,
			OnChange:      password.Set,
			Masked:        masked,
			NoAutoCorrect: true,
			LabelFunc:     label,
		}
	}
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: visible.Get,
						Then: func(cx *core.Scope) core.Node { return field(false) },
						Else: func(cx *core.Scope) core.Node { return field(true) },
					},
				},
			},
			motion.IconButton{
				TestID: "add-host-ssh-daemon-password-toggle",
				Icon: func() *core.SVG {
					if visible.Get() {
						return lucide.EyeOff()
					}
					return lucide.Eye()
				},
				Size: 28,
				LabelFunc: func() string {
					if visible.Get() {
						return locales.HostHidePassword(cx)
					}
					return locales.HostShowPassword(cx)
				},
				OnPress: func() { visible.Set(!visible.GetUntracked()) },
			},
		},
	}
}

// agentMoveDialog is the Continue on host sheet (T3 Code "Continue on another machine", Cindy "Copy to another computer"): pick a connected host and move or copy, see what the move carries and what blocks it, then follow the transfer to its receipt.
func agentMoveDialog(cx *core.Scope, app *state.AppState) core.Node {
	mv := app.AgentMove
	move := func() *protocol.AgentMoveSnapshot {
		m := mv.Move.Get()
		if m == nil || m.AgentID != mv.AgentID.Get() {
			return nil
		}
		return m
	}
	hostName := func() string {
		if m := move(); m != nil {
			return m.HostName
		}
		for _, h := range mv.Hosts() {
			if h.ID == mv.HostID.Get() {
				return h.Name
			}
		}
		return ""
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return agentMoveSheet(cx, app, move, hostName)
	}
	return motion.Dialog{
		TestID:    "agent-move-dialog",
		Open:      func() bool { return mv.AgentID.Get() != "" },
		TitleFunc: func() string { return locales.AgentMoveTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(460), core.Pt(520)),
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				mv.Close()
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Width: core.Pct(100)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return move() != nil },
						Then: func(cx *core.Scope) core.Node { return agentMoveProgress(cx, app, move) },
						Else: func(cx *core.Scope) core.Node { return agentMoveForm(cx, app, hostName) },
					},
				},
			},
		},
		Footer: []core.Node{
			core.Show{
				When: func() bool { return move() == nil },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						motion.Action{
							TextFunc: func() string { return locales.ActionCancel(cx) },
							Variant:  ui.ButtonSecondary,
							OnPress:  mv.Close,
						},
						motion.Action{
							TestID: "agent-move-start",
							TextFunc: func() string {
								return agentMoveStartText(cx, mv.Mode.Get() == protocol.AgentMoveModeCopy, hostName())
							},
							Icon:     lucide.ArrowRightLeft,
							Variant:  ui.ButtonPrimary,
							Disabled: func() bool { return !mv.CanStart() },
							OnPress:  mv.Start,
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					m := func() protocol.AgentMoveSnapshot {
						if p := move(); p != nil {
							return *p
						}
						return protocol.AgentMoveSnapshot{}
					}
					return core.Group{
						core.Show{
							When: func() bool { return m().Cancelable() },
							Then: func(cx *core.Scope) core.Node {
								return motion.Action{
									TestID:   "agent-move-cancel",
									TextFunc: func() string { return locales.AgentMoveCancel(cx) },
									Variant:  ui.ButtonSecondary,
									OnPress:  mv.Cancel,
								}
							},
						},
						core.Show{
							When: func() bool { p := m().Phase; return p == protocol.AgentMoveFailed || p == protocol.AgentMoveCanceled },
							Then: func(cx *core.Scope) core.Node {
								return motion.Action{
									TestID:   "agent-move-retry",
									TextFunc: func() string { return locales.AgentMoveRetry(cx) },
									Variant:  ui.ButtonSecondary,
									OnPress:  mv.Retry,
								}
							},
						},
						core.Show{
							When: func() bool { return m().Phase == protocol.AgentMoveDone && m().Result != nil },
							Then: func(cx *core.Scope) core.Node {
								return motion.Action{
									TestID:   "agent-move-open",
									TextFunc: func() string { return locales.AgentMoveOpen(cx, m().HostName) },
									Icon:     lucide.ExternalLink,
									Variant:  ui.ButtonSecondary,
									OnPress: func() {
										if r := m().Result; r != nil {
											mv.OpenMovedAgent(r.ServerID, r.AgentID)
										}
									},
								}
							},
						},
						motion.Action{
							TestID:   "agent-move-close",
							TextFunc: func() string { return locales.ActionClose(cx) },
							Variant:  ui.ButtonPrimary,
							OnPress:  mv.Close,
						},
					}
				},
			},
		},
	}
}

// agentMoveStartText names the button that starts a move or a copy to host.
func agentMoveStartText(cx *core.Scope, copies bool, host string) string {
	if copies {
		return locales.AgentMoveStartCopy(cx, host)
	}
	return locales.AgentMoveStartMove(cx, host)
}

// agentMoveCounts reports whether e has anything to count, which a checkout that could not be read (not a repository) has not.
func agentMoveCounts(e protocol.AgentMoveEstimate) bool {
	return e.Files > 0 || e.Bytes > 0 || len(e.Blockers) == 0
}

// agentMoveSummary says how much a move carries.
func agentMoveSummary(cx *core.Scope, e protocol.AgentMoveEstimate) string {
	parts := []string{locales.AgentMoveFiles(cx, e.Files), state.FormatBytes(uint64(max(e.Bytes, 0)))}
	if e.Commits > 0 {
		parts = append(parts, locales.AgentMoveCommits(cx, e.Commits))
	}
	return strings.Join(parts, " · ")
}

// agentMoveForm picks the destination and mode and shows the estimate with what blocks the move.
func agentMoveForm(cx *core.Scope, app *state.AppState, hostName func() string) core.Node {
	colors := ui.ColorsOf(cx)
	mv := app.AgentMove
	est := func() protocol.AgentMoveEstimate {
		if e := mv.Estimate.Get(); e != nil {
			return *e
		}
		return protocol.AgentMoveEstimate{}
	}
	return core.View{
		Style: core.Style{Gap: 14},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(mv.Hosts()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.AgentMoveNoHosts(cx) }, 12.5, ui.Regular, colors.Muted)
				},
				Else: func(cx *core.Scope) core.Node {
					return modalField(cx, func() string { return locales.AgentMoveHost(cx) }, "",
						motion.Select[string]{
							TestID:   "agent-move-host",
							Value:    mv.HostID.Get,
							OnChange: mv.SetHost,
							OptionsFunc: func() []ui.Option[string] {
								var opts []ui.Option[string]
								for _, h := range mv.Hosts() {
									label := h.Name
									if h.Status != "online" {
										label = locales.AgentMoveHostOffline(cx, h.Name)
									}
									opts = append(opts, ui.Option[string]{Value: h.ID, Label: label, TestID: "agent-move-host-" + h.ID})
								}
								return opts
							},
						})
				},
			},
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					motion.Tabs[string]{
						TestID:    "agent-move-mode",
						LabelFunc: func() string { return locales.AgentMoveTitle(cx) },
						Equal:     true,
						Value:     mv.Mode.Get,
						OnChange:  mv.Mode.Set,
						Options: []ui.Option[string]{
							{Value: protocol.AgentMoveModeMove, LabelFunc: func() string { return locales.AgentMoveModeMove(cx) }, TestID: "agent-move-mode-move"},
							{Value: protocol.AgentMoveModeCopy, LabelFunc: func() string { return locales.AgentMoveModeCopy(cx) }, TestID: "agent-move-mode-copy"},
						},
					},
					theme.Textf(func() string {
						if mv.Mode.Get() == protocol.AgentMoveModeCopy {
							return locales.AgentMoveModeCopyHint(cx)
						}
						return locales.AgentMoveModeMoveHint(cx)
					}, 12, ui.Regular, colors.Muted),
				},
			},
			core.Show{
				When: mv.Estimating.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							ui.Spinner{Size: 12},
							theme.Textf(func() string { return locales.AgentMoveEstimating(cx) }, 12.5, ui.Regular, colors.Muted),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return mv.EstimateErr.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(mv.EstimateErr.Get, 12.5, ui.Regular, colors.Danger)
				},
			},
			core.Show{
				When: func() bool { return mv.Estimate.Get() != nil },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "agent-move-estimate",
						Style:  core.Style{Gap: 8, Padding: core.All(12), CornerRadius: 8, BorderWidth: 1},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return agentMoveCounts(est()) },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "agent-move-summary",
										ContentFunc: func() string { return agentMoveSummary(cx, est()) },
										Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
									}
								},
							},
							core.Show{
								When: func() bool { return est().Branch != "" || est().Project != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, ColumnGap: 12, RowGap: 4},
										Children: []core.Node{
											core.Show{
												When: func() bool { return est().Branch != "" },
												Then: func(cx *core.Scope) core.Node {
													return agentMoveFact(cx, lucide.GitBranch, func() string { return est().Branch })
												},
											},
											core.Show{
												When: func() bool { return est().Project != "" },
												Then: func(cx *core.Scope) core.Node {
													return agentMoveFact(cx, lucide.FolderGit2, func() string { return locales.AgentMoveProject(cx, est().Project) })
												},
											},
										},
									}
								},
							},
							core.Show{
								When: func() bool { return len(est().Skipped) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return theme.Textf(func() string { return locales.AgentMoveSkipped(cx, len(est().Skipped)) }, 12, ui.Regular, colors.Muted)
								},
							},
							core.Each(func() []protocol.AgentMoveBlocker { return est().Blockers }, func(b protocol.AgentMoveBlocker) string { return b.Code },
								func(cx *core.Scope, item func() protocol.AgentMoveBlocker, _ func() int) core.Node {
									return core.View{
										TestID: "agent-move-blocker-" + item().Code,
										Style:  core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 6},
										Children: []core.Node{
											theme.Icon(lucide.CircleAlert, 13, func() core.Color {
												if item().Code == protocol.AgentMoveBlockProjectMissing {
													return colors.Muted()
												}
												return colors.Danger()
											}),
											core.Text{
												ContentFunc: func() string { return agentMoveBlockerText(cx, est(), item(), hostName()) },
												Style:       core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)},
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
											},
										},
									}
								}),
							core.Show{
								When: func() bool { return est().HasBlocker(protocol.AgentMoveBlockProjectMissing) },
								Then: func(cx *core.Scope) core.Node {
									return motion.Checkbox{
										TestID:   "agent-move-add-project",
										Checked:  mv.AddProject.Get,
										OnChange: mv.AddProject.Set,
										TextFunc: func() string { return locales.AgentMoveAddProject(cx, hostName()) },
									}
								},
							},
						},
					}
				},
			},
		},
	}
}

func agentMoveFact(cx *core.Scope, icon func() *core.SVG, text func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
		Children: []core.Node{
			theme.Icon(icon, 12, colors.Muted),
			theme.Textf(text, 12, ui.Regular, colors.Muted),
		},
	}
}

// agentMoveBlockerText says why an agent cannot move, in the user's language.
func agentMoveBlockerText(cx *core.Scope, est protocol.AgentMoveEstimate, b protocol.AgentMoveBlocker, host string) string {
	switch b.Code {
	case protocol.AgentMoveBlockBusy:
		return locales.AgentMoveBlockBusy(cx)
	case protocol.AgentMoveBlockMoved:
		return locales.AgentMoveBlockMoved(cx, b.Detail)
	case protocol.AgentMoveBlockNotRepo:
		return locales.AgentMoveBlockNotRepo(cx)
	case protocol.AgentMoveBlockNoRemote:
		return locales.AgentMoveBlockNoRemote(cx)
	case protocol.AgentMoveBlockLFS:
		return locales.AgentMoveBlockLFS(cx)
	case protocol.AgentMoveBlockSubmodules:
		return locales.AgentMoveBlockSubmodules(cx)
	case protocol.AgentMoveBlockConflicts:
		return locales.AgentMoveBlockConflicts(cx)
	case protocol.AgentMoveBlockTooLarge:
		return locales.AgentMoveBlockTooLarge(cx, state.FormatBytes(uint64(max(est.Bytes, 0))), state.FormatBytes(uint64(est.LimitBytes)))
	case protocol.AgentMoveBlockTooManyFiles:
		return locales.AgentMoveBlockTooManyFiles(cx, locales.AgentMoveFiles(cx, est.Files), strconv.Itoa(est.LimitFiles))
	case protocol.AgentMoveBlockHostOffline:
		return locales.AgentMoveBlockHostOffline(cx, host)
	case protocol.AgentMoveBlockProviderMissing:
		return locales.AgentMoveBlockProviderMissing(cx, b.Detail, host)
	case protocol.AgentMoveBlockProjectMissing:
		return locales.AgentMoveBlockProjectMissing(cx, host)
	case protocol.AgentMoveBlockBranchDiverged:
		return locales.AgentMoveBlockBranchDiverged(cx, b.Detail, host)
	}
	return b.Detail
}

// agentMovePhase says what a move is doing.
func agentMovePhase(cx *core.Scope, s protocol.AgentMoveSnapshot) string {
	switch s.Phase {
	case protocol.AgentMovePreparing:
		return locales.AgentMovePreparing(cx)
	case protocol.AgentMoveSending:
		return locales.AgentMoveSending(cx, s.HostName)
	case protocol.AgentMoveImporting:
		return locales.AgentMoveImporting(cx, s.HostName)
	case protocol.AgentMoveDone:
		return locales.AgentMoveDone(cx, s.HostName)
	case protocol.AgentMoveCanceled:
		return locales.AgentMoveCanceled(cx)
	}
	return locales.AgentMoveFailed(cx)
}

// agentMovePercent is how much of a move has been sent.
func agentMovePercent(s protocol.AgentMoveSnapshot) float32 {
	if s.Phase == protocol.AgentMoveDone {
		return 100
	}
	if s.TotalBytes <= 0 {
		return 0
	}
	return 100 * float32(s.SentBytes) / float32(s.TotalBytes)
}

// agentMoveUncounted reports whether a move is in a phase whose length is not known.
func agentMoveUncounted(s protocol.AgentMoveSnapshot) bool {
	return s.Phase == protocol.AgentMovePreparing || s.Phase == protocol.AgentMoveImporting
}

// agentMoveSpeed says how much has been sent, and how fast.
func agentMoveSpeed(cx *core.Scope, s protocol.AgentMoveSnapshot) string {
	return locales.AgentMoveProgress(cx, state.FormatBytes(uint64(s.SentBytes)), state.FormatBytes(uint64(s.TotalBytes)), state.FormatBytes(uint64(s.BytesPerSec)))
}

// agentMoveProgress follows a running move ("X / Y · avg Z/s", Cindy task migration) to its receipt or failure.
func agentMoveProgress(cx *core.Scope, app *state.AppState, move func() *protocol.AgentMoveSnapshot) core.Node {
	colors := ui.ColorsOf(cx)
	m := func() protocol.AgentMoveSnapshot {
		if p := move(); p != nil {
			return *p
		}
		return protocol.AgentMoveSnapshot{}
	}
	return core.View{
		TestID: "agent-move-progress",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			core.Text{
				TestID:      "agent-move-phase",
				ContentFunc: func() string { return agentMovePhase(cx, m()) },
				Style:       core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
			},
			ui.Progress{
				TestID:        "agent-move-bar",
				Value:         func() float32 { return agentMovePercent(m()) },
				Indeterminate: func() bool { return agentMoveUncounted(m()) },
				LabelFunc:     func() string { return locales.AgentMoveTitle(cx) },
			},
			core.Show{
				When: func() bool { return m().TotalBytes > 0 },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return agentMoveSpeed(cx, m()) }, 12, ui.Regular, colors.Muted)
				},
			},
			core.Show{
				When: func() bool { return m().Error != "" },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return m().Error }, 12.5, ui.Regular, colors.Danger)
				},
			},
			core.Show{
				When: func() bool { return m().Result != nil },
				Then: func(cx *core.Scope) core.Node {
					res := func() protocol.AgentImportResult {
						if r := m().Result; r != nil {
							return *r
						}
						return protocol.AgentImportResult{}
					}
					return core.View{
						TestID: "agent-move-receipt",
						Style:  core.Style{Gap: 6},
						Children: []core.Node{
							agentMoveFact(cx, lucide.GitBranch, func() string { return locales.AgentMoveDoneBranch(cx, res().Branch) }),
							core.Show{
								When: func() bool { return len(res().Skipped) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 2},
										Children: []core.Node{
											theme.Textf(func() string { return locales.AgentMoveSkipped(cx, len(res().Skipped)) }, 12, ui.Medium, colors.Muted),
											core.Each(func() []protocol.AgentMoveSkipped { return res().Skipped }, func(s protocol.AgentMoveSkipped) string { return s.Path },
												func(cx *core.Scope, item func() protocol.AgentMoveSkipped, _ func() int) core.Node {
													return theme.Textf(func() string { return item().Path + " · " + item().Reason }, 11.5, ui.Regular, colors.Muted)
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
	}
}
