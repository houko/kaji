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

// sshHostFields are the add-host inputs for a daemon reached over SSH, with the ~/.ssh/config host picker, how the connection to the host goes and the setup of a host without kaji. The address stays as it is while the setup runs.
func sshHostFields(cx *core.Scope, app *state.AppState, errVal, target, sshPort, daemonPort, daemonPassword *core.Signal[string]) core.Node {
	installing := func() bool { return app.SSHSetup.Run.Get().Running }
	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			sshAliasPicker(cx, app, target, sshPort),
			modalFieldErr(cx, func() string { return locales.HostSSHTarget(cx) }, errVal.Get,
				motion.Input{
					TestID:      "add-host-ssh-target",
					Value:       target.Get,
					OnChange:    target.Set,
					Disabled:    installing,
					Placeholder: "user@host",
					LabelFunc:   func() string { return locales.HostSSHTarget(cx) },
				}),
			modalField(cx, func() string { return locales.HostSSHPort(cx) }, "",
				motion.Input{
					TestID:      "add-host-ssh-port",
					Value:       sshPort.Get,
					OnChange:    sshPort.Set,
					Disabled:    installing,
					Placeholder: "22",
					LabelFunc:   func() string { return locales.HostSSHPort(cx) },
				}),
			sshAdvancedFields(cx, app, daemonPort, daemonPassword),
			sshJoinResult(cx, app),
			sshSetupPanel(cx, app, core.Show{
				When: func() bool { return app.SSHSetup.Join.Get().NeedsInstall() },
				Then: func(cx *core.Scope) core.Node { return sshSetupService(cx, app) },
			}),
		},
	}
}

// sshAdvancedFields are the inputs for a daemon that does not run with its defaults, folded until one of them has a value or the daemon asks for its password.
func sshAdvancedFields(cx *core.Scope, app *state.AppState, daemonPort, daemonPassword *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	installing := func() bool { return app.SSHSetup.Run.Get().Running }
	open := core.NewSignal(cx, daemonPort.GetUntracked() != "" || daemonPassword.GetUntracked() != "")
	cx.Effect(func() {
		if app.SSHSetup.Join.Get().PasswordRefused {
			open.Set(true)
		}
	})
	title := func() string { return locales.HostSSHAdvanced(cx) }
	return core.View{
		Style: core.Style{Gap: 8},
		Children: []core.Node{
			motion.Button{
				TestID: "add-host-ssh-advanced", LabelFunc: title, Expanded: open.Get,
				OnPress:   func(core.PressEvent) { open.Set(!open.GetUntracked()) },
				Style:     core.Style{Direction: core.Row, AlignSelf: core.AlignStart, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 6), CornerRadius: 8},
				StyleFunc: func() core.Style { return core.Style{FocusVisible: ui.FocusRing(2)} },
				Children: []core.Node{
					theme.IconOf(func() *core.SVG {
						if open.Get() {
							return lucide.ChevronDown()
						}
						return lucide.ChevronRight()
					}, 14, colors.Muted),
					theme.Textf(title, 13, ui.Regular, colors.Text),
				},
			},
			motion.Reveal{
				When: open.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 12},
						Children: []core.Node{
							modalField(cx, func() string { return locales.HostDaemonPort(cx) }, "",
								motion.Input{
									TestID:      "add-host-daemon-port",
									Value:       daemonPort.Get,
									OnChange:    daemonPort.Set,
									Disabled:    installing,
									Placeholder: "6767",
									LabelFunc:   func() string { return locales.HostDaemonPort(cx) },
								}),
							modalField(cx, func() string { return locales.HostDaemonPassword(cx) }, "", daemonPasswordInput(cx, daemonPassword, installing)),
						},
					}
				},
			},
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
			modalField(cx, password, "", maskedInput(cx, "add-host-anytls-password", password, f.password, nil)),
			modalField(cx, fingerprint, "", input("add-host-anytls-fingerprint", "SHA-256", fingerprint, f.fingerprint)),
			modalField(cx, daemon, "", input("add-host-anytls-daemon", "192.168.1.10:6767", daemon, f.daemon)),
			modalField(cx, credential, "", maskedInput(cx, "add-host-anytls-credential", credential, f.credential, nil)),
		},
	}
}

// daemonPasswordInput is the optional remote daemon password (Paseo add-remote-ssh-host-modal.tsx).
func daemonPasswordInput(cx *core.Scope, password *core.Signal[string], disabled func() bool) core.Node {
	return maskedInput(cx, "add-host-ssh-daemon-password", func() string { return locales.HostDaemonPassword(cx) }, password, disabled)
}

// maskedInput is a secret, masked unless the user reveals it to check what they typed.
func maskedInput(cx *core.Scope, id string, label func() string, password *core.Signal[string], disabled func() bool) core.Node {
	visible := core.NewSignal(cx, false)
	field := func(masked bool) core.Node {
		return motion.Input{
			TestID:        id,
			Value:         password.Get,
			OnChange:      password.Set,
			Disabled:      disabled,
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

// sessionMoveDialog is the Continue on host sheet (T3 Code "Continue on another machine", Cindy "Copy to another computer"): pick a connected host and move or copy, see what the move carries and what blocks it, then follow the transfer to its receipt.
func sessionMoveDialog(cx *core.Scope, app *state.AppState) core.Node {
	mv := app.SessionMove
	move := func() *protocol.SessionMoveSnapshot {
		m := mv.Move.Get()
		if m == nil || m.SessionID != mv.SessionID.Get() {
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
		return sessionMoveSheet(cx, app, move, hostName)
	}
	return motion.Dialog{
		TestID:    "session-move-dialog",
		Open:      func() bool { return mv.SessionID.Get() != "" },
		TitleFunc: func() string { return locales.SessionMoveTitle(cx) },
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
						Then: func(cx *core.Scope) core.Node { return sessionMoveProgress(cx, app, move) },
						Else: func(cx *core.Scope) core.Node { return sessionMoveForm(cx, app, hostName) },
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
							TestID: "session-move-start",
							TextFunc: func() string {
								return sessionMoveStartText(cx, mv.Mode.Get() == protocol.SessionMoveModeCopy, hostName())
							},
							Icon:     lucide.ArrowRightLeft,
							Variant:  ui.ButtonPrimary,
							Disabled: func() bool { return !mv.CanStart() },
							OnPress:  mv.Start,
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					m := func() protocol.SessionMoveSnapshot {
						if p := move(); p != nil {
							return *p
						}
						return protocol.SessionMoveSnapshot{}
					}
					return core.Group{
						core.Show{
							When: func() bool { return m().Cancelable() },
							Then: func(cx *core.Scope) core.Node {
								return motion.Action{
									TestID:   "session-move-cancel",
									TextFunc: func() string { return locales.SessionMoveCancel(cx) },
									Variant:  ui.ButtonSecondary,
									OnPress:  mv.Cancel,
								}
							},
						},
						core.Show{
							When: func() bool {
								p := m().Phase
								return p == protocol.SessionMoveFailed || p == protocol.SessionMoveCanceled
							},
							Then: func(cx *core.Scope) core.Node {
								return motion.Action{
									TestID:   "session-move-retry",
									TextFunc: func() string { return locales.SessionMoveRetry(cx) },
									Variant:  ui.ButtonSecondary,
									OnPress:  mv.Retry,
								}
							},
						},
						core.Show{
							When: func() bool { return m().Phase == protocol.SessionMoveDone && m().Result != nil },
							Then: func(cx *core.Scope) core.Node {
								return motion.Action{
									TestID:   "session-move-open",
									TextFunc: func() string { return locales.SessionMoveOpen(cx, m().HostName) },
									Icon:     lucide.ExternalLink,
									Variant:  ui.ButtonSecondary,
									OnPress: func() {
										if r := m().Result; r != nil {
											mv.OpenMovedSession(r.ServerID, r.SessionID)
										}
									},
								}
							},
						},
						motion.Action{
							TestID:   "session-move-close",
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

// sessionMoveStartText names the button that starts a move or a copy to host.
func sessionMoveStartText(cx *core.Scope, copies bool, host string) string {
	if copies {
		return locales.SessionMoveStartCopy(cx, host)
	}
	return locales.SessionMoveStartMove(cx, host)
}

// sessionMoveCounts reports whether e has anything to count, which a checkout that could not be read (not a repository) has not.
func sessionMoveCounts(e protocol.SessionMoveEstimate) bool {
	return e.Files > 0 || e.Bytes > 0 || len(e.Blockers) == 0
}

// sessionMoveSummary says how much a move carries.
func sessionMoveSummary(cx *core.Scope, e protocol.SessionMoveEstimate) string {
	parts := []string{locales.SessionMoveFiles(cx, e.Files), state.FormatBytes(uint64(max(e.Bytes, 0)))}
	if e.Commits > 0 {
		parts = append(parts, locales.SessionMoveCommits(cx, e.Commits))
	}
	return strings.Join(parts, " · ")
}

// sessionMoveForm picks the destination and mode and shows the estimate with what blocks the move.
func sessionMoveForm(cx *core.Scope, app *state.AppState, hostName func() string) core.Node {
	colors := ui.ColorsOf(cx)
	mv := app.SessionMove
	est := func() protocol.SessionMoveEstimate {
		if e := mv.Estimate.Get(); e != nil {
			return *e
		}
		return protocol.SessionMoveEstimate{}
	}
	return core.View{
		Style: core.Style{Gap: 14},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(mv.Hosts()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.SessionMoveNoHosts(cx) }, 12.5, ui.Regular, colors.Muted)
				},
				Else: func(cx *core.Scope) core.Node {
					return modalField(cx, func() string { return locales.SessionMoveHost(cx) }, "",
						motion.Select[string]{
							TestID:   "session-move-host",
							Value:    mv.HostID.Get,
							OnChange: mv.SetHost,
							OptionsFunc: func() []ui.Option[string] {
								var opts []ui.Option[string]
								for _, h := range mv.Hosts() {
									label := h.Name
									if h.Status != "online" {
										label = locales.SessionMoveHostOffline(cx, h.Name)
									}
									opts = append(opts, ui.Option[string]{Value: h.ID, Label: label, TestID: "session-move-host-" + h.ID})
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
						TestID:    "session-move-mode",
						LabelFunc: func() string { return locales.SessionMoveTitle(cx) },
						Equal:     true,
						Value:     mv.Mode.Get,
						OnChange:  mv.Mode.Set,
						Options: []ui.Option[string]{
							{Value: protocol.SessionMoveModeMove, LabelFunc: func() string { return locales.SessionMoveModeMove(cx) }, TestID: "session-move-mode-move"},
							{Value: protocol.SessionMoveModeCopy, LabelFunc: func() string { return locales.SessionMoveModeCopy(cx) }, TestID: "session-move-mode-copy"},
						},
					},
					theme.Textf(func() string {
						if mv.Mode.Get() == protocol.SessionMoveModeCopy {
							return locales.SessionMoveModeCopyHint(cx)
						}
						return locales.SessionMoveModeMoveHint(cx)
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
							theme.Textf(func() string { return locales.SessionMoveEstimating(cx) }, 12.5, ui.Regular, colors.Muted),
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
						TestID: "session-move-estimate",
						Style:  core.Style{Gap: 8, Padding: core.All(12), CornerRadius: 8, BorderWidth: 1},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return sessionMoveCounts(est()) },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "session-move-summary",
										ContentFunc: func() string { return sessionMoveSummary(cx, est()) },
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
													return sessionMoveFact(cx, lucide.GitBranch, func() string { return est().Branch })
												},
											},
											core.Show{
												When: func() bool { return est().Project != "" },
												Then: func(cx *core.Scope) core.Node {
													return sessionMoveFact(cx, lucide.FolderGit2, func() string { return locales.SessionMoveProject(cx, est().Project) })
												},
											},
										},
									}
								},
							},
							core.Show{
								When: func() bool { return len(est().Skipped) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return theme.Textf(func() string { return locales.SessionMoveSkipped(cx, len(est().Skipped)) }, 12, ui.Regular, colors.Muted)
								},
							},
							core.Each(func() []protocol.SessionMoveBlocker { return est().Blockers }, func(b protocol.SessionMoveBlocker) string { return b.Code },
								func(cx *core.Scope, item func() protocol.SessionMoveBlocker, _ func() int) core.Node {
									return core.View{
										TestID: "session-move-blocker-" + item().Code,
										Style:  core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 6},
										Children: []core.Node{
											theme.Icon(lucide.CircleAlert, 13, func() core.Color {
												if item().Code == protocol.SessionMoveBlockProjectMissing {
													return colors.Muted()
												}
												return colors.Danger()
											}),
											core.Text{
												ContentFunc: func() string { return sessionMoveBlockerText(cx, est(), item(), hostName()) },
												Style:       core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)},
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
											},
										},
									}
								}),
							core.Show{
								When: func() bool { return est().HasBlocker(protocol.SessionMoveBlockProjectMissing) },
								Then: func(cx *core.Scope) core.Node {
									return motion.Checkbox{
										TestID:   "session-move-add-project",
										Checked:  mv.AddProject.Get,
										OnChange: mv.AddProject.Set,
										TextFunc: func() string { return locales.SessionMoveAddProject(cx, hostName()) },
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

func sessionMoveFact(cx *core.Scope, icon func() *core.SVG, text func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
		Children: []core.Node{
			theme.Icon(icon, 12, colors.Muted),
			theme.Textf(text, 12, ui.Regular, colors.Muted),
		},
	}
}

// sessionMoveBlockerText says why a session cannot move, in the user's language.
func sessionMoveBlockerText(cx *core.Scope, est protocol.SessionMoveEstimate, b protocol.SessionMoveBlocker, host string) string {
	switch b.Code {
	case protocol.SessionMoveBlockBusy:
		return locales.SessionMoveBlockBusy(cx)
	case protocol.SessionMoveBlockMoved:
		return locales.SessionMoveBlockMoved(cx, b.Detail)
	case protocol.SessionMoveBlockNotRepo:
		return locales.SessionMoveBlockNotRepo(cx)
	case protocol.SessionMoveBlockNoRemote:
		return locales.SessionMoveBlockNoRemote(cx)
	case protocol.SessionMoveBlockLFS:
		return locales.SessionMoveBlockLFS(cx)
	case protocol.SessionMoveBlockSubmodules:
		return locales.SessionMoveBlockSubmodules(cx)
	case protocol.SessionMoveBlockConflicts:
		return locales.SessionMoveBlockConflicts(cx)
	case protocol.SessionMoveBlockTooLarge:
		return locales.SessionMoveBlockTooLarge(cx, state.FormatBytes(uint64(max(est.Bytes, 0))), state.FormatBytes(uint64(est.LimitBytes)))
	case protocol.SessionMoveBlockTooManyFiles:
		return locales.SessionMoveBlockTooManyFiles(cx, locales.SessionMoveFiles(cx, est.Files), strconv.Itoa(est.LimitFiles))
	case protocol.SessionMoveBlockHostOffline:
		return locales.SessionMoveBlockHostOffline(cx, host)
	case protocol.SessionMoveBlockProviderMissing:
		return locales.SessionMoveBlockProviderMissing(cx, b.Detail, host)
	case protocol.SessionMoveBlockProjectMissing:
		return locales.SessionMoveBlockProjectMissing(cx, host)
	case protocol.SessionMoveBlockBranchDiverged:
		return locales.SessionMoveBlockBranchDiverged(cx, b.Detail, host)
	}
	return b.Detail
}

// sessionMovePhase says what a move is doing.
func sessionMovePhase(cx *core.Scope, s protocol.SessionMoveSnapshot) string {
	switch s.Phase {
	case protocol.SessionMovePreparing:
		return locales.SessionMovePreparing(cx)
	case protocol.SessionMoveSending:
		return locales.SessionMoveSending(cx, s.HostName)
	case protocol.SessionMoveImporting:
		return locales.SessionMoveImporting(cx, s.HostName)
	case protocol.SessionMoveDone:
		return locales.SessionMoveDone(cx, s.HostName)
	case protocol.SessionMoveCanceled:
		return locales.SessionMoveCanceled(cx)
	}
	return locales.SessionMoveFailed(cx)
}

// sessionMovePercent is how much of a move has been sent.
func sessionMovePercent(s protocol.SessionMoveSnapshot) float32 {
	if s.Phase == protocol.SessionMoveDone {
		return 100
	}
	if s.TotalBytes <= 0 {
		return 0
	}
	return 100 * float32(s.SentBytes) / float32(s.TotalBytes)
}

// sessionMoveUncounted reports whether a move is in a phase whose length is not known.
func sessionMoveUncounted(s protocol.SessionMoveSnapshot) bool {
	return s.Phase == protocol.SessionMovePreparing || s.Phase == protocol.SessionMoveImporting
}

// sessionMoveSpeed says how much has been sent, and how fast.
func sessionMoveSpeed(cx *core.Scope, s protocol.SessionMoveSnapshot) string {
	return locales.SessionMoveProgress(cx, state.FormatBytes(uint64(s.SentBytes)), state.FormatBytes(uint64(s.TotalBytes)), state.FormatBytes(uint64(s.BytesPerSec)))
}

// sessionMoveProgress follows a running move ("X / Y · avg Z/s", Cindy task migration) to its receipt or failure.
func sessionMoveProgress(cx *core.Scope, app *state.AppState, move func() *protocol.SessionMoveSnapshot) core.Node {
	colors := ui.ColorsOf(cx)
	m := func() protocol.SessionMoveSnapshot {
		if p := move(); p != nil {
			return *p
		}
		return protocol.SessionMoveSnapshot{}
	}
	return core.View{
		TestID: "session-move-progress",
		Style:  core.Style{Gap: 10},
		Children: []core.Node{
			core.Text{
				TestID:      "session-move-phase",
				ContentFunc: func() string { return sessionMovePhase(cx, m()) },
				Style:       core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
			},
			ui.Progress{
				TestID:        "session-move-bar",
				Value:         func() float32 { return sessionMovePercent(m()) },
				Indeterminate: func() bool { return sessionMoveUncounted(m()) },
				LabelFunc:     func() string { return locales.SessionMoveTitle(cx) },
			},
			core.Show{
				When: func() bool { return m().TotalBytes > 0 },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return sessionMoveSpeed(cx, m()) }, 12, ui.Regular, colors.Muted)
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
					res := func() protocol.SessionImportResult {
						if r := m().Result; r != nil {
							return *r
						}
						return protocol.SessionImportResult{}
					}
					return core.View{
						TestID: "session-move-receipt",
						Style:  core.Style{Gap: 6},
						Children: []core.Node{
							sessionMoveFact(cx, lucide.GitBranch, func() string { return locales.SessionMoveDoneBranch(cx, res().Branch) }),
							core.Show{
								When: func() bool { return len(res().Skipped) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 2},
										Children: []core.Node{
											theme.Textf(func() string { return locales.SessionMoveSkipped(cx, len(res().Skipped)) }, 12, ui.Medium, colors.Muted),
											core.Each(func() []protocol.SessionMoveSkipped { return res().Skipped }, func(s protocol.SessionMoveSkipped) string { return s.Path },
												func(cx *core.Scope, item func() protocol.SessionMoveSkipped, _ func() int) core.Node {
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
