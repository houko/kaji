package modals

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// sshAliasPicker offers the Host aliases of ~/.ssh/config and fills the SSH target with the chosen one (Cindy sshConfig.ts host discovery); conditional Includes whose aliases it could not list are named below it.
func sshAliasPicker(cx *core.Scope, app *state.AppState, target, sshPort *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	hosts := func() []sshtunnel.ConfigHost { return app.SSHSetup.ConfigHosts.Get().Hosts }
	return core.Show{
		When: func() bool { return len(hosts()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return modalField(cx, func() string { return locales.HostSSHConfigHost(cx) }, "",
				core.View{
					Style: core.Style{Gap: 4},
					Children: []core.Node{
						motion.Select[string]{
							TestID:     "add-host-ssh-alias",
							Style:      core.Style{Width: core.Pct(100)},
							Searchable: true,
							Disabled:   func() bool { return app.SSHSetup.Run.Get().Running },
							LabelFunc:  func() string { return locales.HostSSHConfigHost(cx) },
							Value: func() string {
								v := strings.TrimSpace(target.Get())
								for _, h := range hosts() {
									if h.Alias == v {
										return v
									}
								}
								return ""
							},
							Placeholder: "~/.ssh/config",
							OptionsFunc: func() []ui.Option[string] {
								list := hosts()
								opts := make([]ui.Option[string], 0, len(list))
								for _, h := range list {
									opts = append(opts, ui.Option[string]{
										Value:    h.Alias,
										Label:    h.Alias,
										TestID:   "add-host-ssh-alias-" + h.Alias,
										Trailing: theme.Text(configHostDetail(h), 11.5, ui.Regular, colors.Muted),
									})
								}
								return opts
							},
							OnChange: func(alias string) {
								target.Set(alias)
								// The alias's own Port applies through ssh's config; an explicit port would override it.
								sshPort.Set("")
							},
						},
						core.Show{
							When: func() bool { return len(app.SSHSetup.ConfigHosts.Get().Diagnostics) > 0 },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID: "add-host-ssh-config-diagnostics",
									ContentFunc: func() string {
										var lines []string
										for _, d := range app.SSHSetup.ConfigHosts.Get().Diagnostics {
											lines = append(lines, d.String())
										}
										return strings.Join(lines, "\n")
									},
									MaxLines:  3,
									Style:     core.Style{FontSize: 11.5},
									StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
								}
							},
						},
					},
				})
		},
	}
}

// configHostDetail is the user@hostname:port ssh resolves an alias to, or "" when the config changes none of ssh's defaults.
func configHostDetail(h sshtunnel.ConfigHost) string {
	if h.HostName == "" && h.User == "" && h.Port == 0 {
		return ""
	}
	host := h.HostName
	if host == "" {
		host = h.Alias
	}
	if h.User != "" {
		host = h.User + "@" + host
	}
	if h.Port != 0 && h.Port != 22 {
		host += fmt.Sprintf(":%d", h.Port)
	}
	return host
}

// sshSetupErrorText explains a typed setup failure.
func sshSetupErrorText(cx *core.Scope, run state.SSHSetupRun) string {
	switch sshtunnel.BootstrapErrorCode(run.ErrCode) {
	case sshtunnel.ErrUnsupportedPlatform:
		return locales.HostSetupErrUnsupported(cx)
	case sshtunnel.ErrNoBinaryForPlatform:
		return locales.HostSetupErrNoBinary(cx)
	case sshtunnel.ErrReleaseUnavailable:
		return locales.HostSetupErrRelease(cx)
	case sshtunnel.ErrNoDownloader, sshtunnel.ErrDownloadFailed, sshtunnel.ErrChecksumMismatch:
		return locales.HostSetupErrDownload(cx)
	case sshtunnel.ErrForwardingDisabled:
		return locales.HostSetupErrForwarding(cx)
	case sshtunnel.ErrHostKeyChanged:
		return locales.HostSetupErrHostKey(cx)
	case sshtunnel.ErrHostKeyUnverified:
		return locales.HostSetupErrHostKeyUnverified(cx)
	case sshtunnel.ErrAuthFailed:
		return locales.HostSetupErrAuth(cx)
	case sshtunnel.ErrUnreachable:
		return locales.HostSetupErrUnreachable(cx)
	case sshtunnel.ErrSessionsBlockUpdate:
		return locales.HostSetupErrBusy(cx)
	case sshtunnel.ErrDaemonNewer:
		return locales.HostSetupErrNewer(cx)
	}
	return locales.HostSetupErrFailed(cx)
}

// sshSetupControls start the setup of a saved host.
func sshSetupControls(cx *core.Scope, app *state.AppState, start func()) core.Node {
	running := func() bool { return app.SSHSetup.Run.Get().Running }
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
		Children: []core.Node{
			motion.Action{
				TestID: "ssh-setup-install",
				TextFunc: func() string {
					if running() {
						return locales.HostSetupRunning(cx)
					}
					return locales.HostSetupInstall(cx)
				},
				Icon:     lucide.Download,
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				Disabled: running,
				OnPress:  start,
			},
			core.Spacer(),
			sshSetupService(cx, app),
		},
	}
}

// sshSetupService chooses whether the setup has the host run Kaji as a user service.
func sshSetupService(cx *core.Scope, app *state.AppState) core.Node {
	st := app.SSHSetup
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
		Children: []core.Node{
			motion.Switch{
				TestID:    "ssh-setup-service",
				Checked:   st.AsService.Get,
				OnChange:  st.AsService.Set,
				Disabled:  func() bool { return st.Run.Get().Running },
				Size:      ui.SizeSmall,
				LabelFunc: func() string { return locales.HostSetupAsService(cx) },
			},
			theme.Textf(func() string { return locales.HostSetupAsService(cx) }, 12.5, ui.Regular, ui.ColorsOf(cx).Muted),
		},
	}
}

// sshSetupPanel is the "Install / start Kaji on host" step, started by controls, with its live log (Cindy InstallProgressEvent log, Orca setup failure reasons).
func sshSetupPanel(cx *core.Scope, app *state.AppState, controls core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	st := app.SSHSetup
	return core.View{
		Style: core.Style{Gap: 8},
		Children: []core.Node{
			controls,
			core.Show{
				When: func() bool { return st.Run.Get().Target != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 6},
						Children: []core.Node{
							core.Scroll{
								TestID:    "ssh-setup-log",
								Style:     core.Style{MaxHeight: core.Pt(150), Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
								StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											var b strings.Builder
											for _, l := range st.Run.Get().Lines {
												switch l.Kind {
												case "progress":
													b.WriteString("› " + l.Text + "\n")
												case "log":
													b.WriteString("  " + l.Text + "\n")
												}
											}
											return strings.TrimRight(b.String(), "\n")
										},
										Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5},
									},
								},
							},
							core.Show{
								When: func() bool { return st.Run.Get().Version != "" && st.Run.Get().Err == "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "ssh-setup-ready",
										ContentFunc: func() string { return "✓ " + locales.HostSetupReady(cx, st.Run.Get().Version) },
										Style:       core.Style{FontSize: 12.5},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Up()} },
									}
								},
							},
							core.Show{
								When: func() bool { return st.Run.Get().Err != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "ssh-setup-error",
										Style:  core.Style{Gap: 2},
										Children: []core.Node{
											func() core.Node {
												t := theme.Textf(func() string { return sshSetupErrorText(cx, st.Run.Get()) }, 12.5, ui.Medium, colors.Danger)
												t.TestID = "ssh-setup-error-summary"
												return t
											}(),
											core.Text{
												ContentFunc: func() string { return st.Run.Get().Err },
												MaxLines:    3,
												Style:       core.Style{FontFamily: ui.Mono, FontSize: 11},
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
											},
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

// sshSetupDialog installs or starts kaji on a saved SSH host, opened from its settings row or from the toast after a failed connection.
func sshSetupDialog(cx *core.Scope, app *state.AppState) core.Node {
	st := app.SSHSetup
	host := func() state.HostEntry {
		id := st.HostID.Get()
		for _, h := range app.Hosts.Get() {
			if h.ID == id {
				return h
			}
		}
		return state.HostEntry{}
	}
	closeDialog := func() {
		st.HostID.Set("")
		app.ResetSSHSetup()
	}
	return motion.Dialog{
		TestID: "ssh-setup-dialog",
		Open:   func() bool { return st.HostID.Get() != "" },
		TitleFunc: func() string {
			return locales.HostSetupTitle(cx, host().Name)
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, MinWidth: core.Pt(380)},
				Children: []core.Node{
					theme.Textf(func() string { return host().SSHTarget }, 12.5, ui.Regular, ui.ColorsOf(cx).Muted),
					sshSetupPanel(cx, app, sshSetupControls(cx, app, func() { app.SetupSSHHostByID(st.HostID.GetUntracked()) })),
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TestID: "ssh-setup-close",
				TextFunc: func() string {
					if st.Run.Get().Running {
						return locales.ActionCancel(cx)
					}
					return locales.HostSetupDone(cx)
				},
				Variant: ui.ButtonSecondary,
				OnPress: closeDialog,
			},
		},
	}
}

// sshJoinText says why the connection to the host the add dialog has saved did not come about.
func sshJoinText(cx *core.Scope, j state.SSHJoin) string {
	switch {
	case j.NeedsInstall():
		return locales.HostSetupNotRunning(cx, j.Name)
	case j.ErrCode != "":
		return sshSetupErrorText(cx, state.SSHSetupRun{ErrCode: j.ErrCode})
	case j.Help != "":
		return j.Help
	case j.PasswordRefused:
		return locales.HostSSHPasswordRefused(cx)
	}
	return locales.HostError(cx)
}

// sshJoinResult is how the connection to the host the add dialog has saved goes, and what the user can do about it when it failed. The setup takes its place while it runs and when it failed.
func sshJoinResult(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	join := app.SSHSetup.Join.Get
	return core.Show{
		When: func() bool { return join().Connecting },
		Then: func(cx *core.Scope) core.Node {
			return theme.Textf(func() string { return locales.HostConnecting(cx) }, 12.5, ui.Regular, colors.Muted)
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool {
					run := app.SSHSetup.Run.Get()
					return join().Failed() && !run.Running && run.Err == ""
				},
				Then: func(cx *core.Scope) core.Node {
					reason := theme.Textf(func() string { return sshJoinText(cx, join()) }, 12.5, ui.Medium, colors.Danger)
					reason.TestID = "add-host-ssh-reason"
					return core.View{
						TestID: "add-host-ssh-failed",
						Style:  core.Style{Gap: 2},
						Children: []core.Node{
							reason,
							core.Text{
								ContentFunc: func() string { return join().Err },
								MaxLines:    3,
								Style:       core.Style{FontFamily: ui.Mono, FontSize: 11},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
							core.Show{When: func() bool { return join().Command != "" }, Then: func(cx *core.Scope) core.Node { return sshKeyCommand(cx, app) }},
						},
					}
				},
			}
		},
	}
}

// sshKeyCommand offers the command that lets ssh sign in to the host.
func sshKeyCommand(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	command := func() string { return app.SSHSetup.Join.Get().Command }
	return core.View{
		Style: core.Style{Gap: 6, Padding: core.Edges{Top: 6}},
		Children: []core.Node{
			theme.Textf(func() string {
				if app.SSHSetup.Join.Get().KeyMissing {
					return locales.HostSSHNoPublicKey(cx)
				}
				return locales.HostSSHInstallKey(cx)
			}, 12.5, ui.Regular, colors.Text),
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.Text{
						TestID:      "add-host-ssh-command",
						ContentFunc: command,
						Selectable:  core.SelectableOn,
						Style:       core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), FontFamily: ui.Mono, FontSize: 11.5},
					},
					motion.IconButton{
						TestID:    "add-host-ssh-command-copy",
						Icon:      lucide.Copy,
						Size:      28,
						LabelFunc: func() string { return locales.ActionCopy(cx) },
						OnPress: func() {
							cx.SetClipboard(app.SSHSetup.Join.GetUntracked().Command)
							app.NotifyInfo(locales.AccessMCPCopied(cx))
						},
					},
				},
			},
		},
	}
}
