package screens

import (
	"fmt"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// settingsLocalDaemon reports whether this app can run a daemon of its own (tracked), which the rows for its service, command-line tool, quitting and updates are about.
func settingsLocalDaemon(cx *core.Scope) bool {
	return localdaemon.Supported() && !settingsOnTouch(cx)
}

// daemonPID is the process id in a daemon's status. JSON numbers decode as float64, which fmt would print as 1.881694e+06 from a million on, an ordinary PID on Linux.
func daemonPID(st map[string]any) string {
	pid, ok := st["pid"].(float64)
	if !ok {
		return "—"
	}
	return strconv.FormatFloat(pid, 'f', 0, 64)
}

// settingsDaemonSection shows the connected daemon and Paseo's desktop daemon controls: status, restart, stop/start, the kaji CLI, keep-running-after-quit, built-in daemon management, the quit guard, keep-awake, the work that holds an update restart and the daily restart cap, logs and diagnostics.
func settingsDaemonSection(cx *core.Scope, app *state.AppState) core.Node {
	lc := app.Lifecycle
	cx.Effect(func() {
		_ = app.ConnGen.Get()
		// The handshake can publish ServerInfo before Connect installs the client.
		if app.ConnStatus.Get() == "connected" {
			cx.Untrack(app.RefreshDaemonStatus)
		} else {
			cx.Untrack(func() { lc.Status.Set(nil) })
		}
	})
	desktop := settingsLocalDaemon(cx)
	isLocal := func() bool { return app.ActiveHostID.Get() == "local" }
	statusText := func() string {
		if lc.Mode.Get() == "stopped" {
			return locales.DaemonStopped(cx)
		}
		st := lc.Status.Get()
		if st == nil {
			return "—"
		}
		running := locales.DaemonRunning(cx, daemonPID(st))
		mode := ""
		switch {
		case !isLocal():
			mode = locales.DaemonModeRemote(cx)
		case lc.Mode.Get() == string(localdaemon.ModeManaged):
			mode = locales.DaemonModeManaged(cx)
		case st["serviceManaged"] == true:
			mode = locales.DaemonModeService(cx)
		case lc.Mode.Get() == string(localdaemon.ModeExternal):
			mode = locales.DaemonModeExternal(cx)
		}
		if mode == "" {
			return running
		}
		return running + " · " + mode
	}
	stopped := func() bool { return lc.Mode.Get() == "stopped" }
	busy := func() bool { return lc.Busy.Get() != "" }

	rows := []core.Node{
		settingItem(cx, app, "daemon.server-id", motion.FormRow{
			TitleFunc: func() string { return locales.DaemonServerId(cx) },
			Value:     func() string { return app.ServerInfo.Get().ServerID },
		}),
		settingItem(cx, app, "daemon.version", motion.FormRow{
			TitleFunc: func() string { return locales.DaemonVersionLabel(cx) },
			Value:     func() string { return app.ServerInfo.Get().Version },
		}),
		settingItem(cx, app, "daemon.host-machine", motion.FormRow{
			TitleFunc: func() string { return locales.DaemonHostMachine(cx) },
			Value: func() string {
				info := app.ServerInfo.Get()
				if info.Hostname == "" {
					return "—"
				}
				return fmt.Sprintf("%s (%s/%s)", info.Hostname, info.OS, info.Arch)
			},
		}),
		settingItem(cx, app, "daemon.status", motion.FormRow{
			TitleFunc: func() string { return locales.DaemonStatus(cx) },
			Value:     statusText,
			TestID:    "settings-daemon-status",
			Control: core.View{
				Style: core.Style{Direction: core.Row, Gap: 6},
				Children: []core.Node{
					core.Show{
						When: func() bool { return !stopped() },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TestID: "settings-daemon-restart",
								TextFunc: func() string {
									if lc.Busy.Get() == "restart" {
										return locales.DaemonRestarting(cx)
									}
									return locales.DaemonRestart(cx)
								},
								Icon:     lucide.RotateCw,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return busy() || app.ConnStatus.Get() != "connected" },
								OnPress:  app.RestartDaemon,
							}
						},
					},
					core.Show{
						When: func() bool {
							switch lc.Mode.Get() {
							case string(localdaemon.ModeManaged), "stopped":
								return desktop && isLocal()
							}
							return false
						},
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TestID: "settings-daemon-stop-start",
								TextFunc: func() string {
									if stopped() {
										return locales.DaemonStart(cx)
									}
									return locales.DaemonStop(cx)
								},
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								Disabled: busy,
								OnPress: func() {
									if stopped() {
										app.StartLocalDaemon()
									} else {
										app.StopLocalDaemon()
									}
								},
							}
						},
					},
				},
			},
		}),
	}
	if desktop {
		app.RefreshDaemonService()
		rows = append(rows,
			daemonHomeRow(cx, app),
			cliToolRow(cx, app),
			settingItem(cx, app, "daemon.service", motion.FormRow{
				TitleFunc:  func() string { return locales.DaemonRunAsService(cx) },
				DetailFunc: func() string { return locales.DaemonRunAsServiceDetail(cx) },
				Control: motion.Switch{
					TestID:    "settings-daemon-service",
					Checked:   func() bool { return lc.Service.Get().Installed },
					OnChange:  app.SetDaemonService,
					LabelFunc: func() string { return locales.DaemonRunAsService(cx) },
					Disabled: func() bool {
						return !lc.Service.Get().Supported || lc.Service.Get().Elsewhere || busy() || !isLocal()
					},
				},
			}),
			settingItem(cx, app, "daemon.keep-running", motion.FormRow{
				TitleFunc:  func() string { return locales.DaemonKeepRunning(cx) },
				DetailFunc: func() string { return locales.DaemonKeepRunningDetail(cx) },
				Control: motion.Switch{
					TestID:   "settings-daemon-keep-running",
					Checked:  lc.KeepRunning.Get,
					OnChange: app.SetKeepDaemonRunning,
					Disabled: func() bool { return !localdaemon.ManagedSupported() || !lc.ManageBuiltIn.Get() },
				},
			}),
			settingItem(cx, app, "daemon.manage-built-in", motion.FormRow{
				TitleFunc:  func() string { return locales.DaemonManageBuiltIn(cx) },
				DetailFunc: func() string { return locales.DaemonManageBuiltInDetail(cx) },
				Control: motion.Switch{
					TestID:   "settings-daemon-manage",
					Checked:  lc.ManageBuiltIn.Get,
					OnChange: app.SetManageBuiltInDaemon,
				},
			}),
			quitGuardRow(cx, app),
			hostValues{app, []core.Node{keepAwakeRow(cx, app)}},
		)
		rows = append(rows, daemonUpdateRows(cx, app)...)
	}
	rows = append(rows,
		hostValues{app, []core.Node{settingItem(cx, app, "daemon.resource-warnings", motion.FormRow{
			TitleFunc:  func() string { return locales.SettingsHostPressure(cx) },
			DetailFunc: func() string { return locales.SettingsHostPressureDetail(cx) },
			Control: motion.Switch{
				TestID:   "settings-host-pressure",
				Checked:  func() bool { return app.DaemonConfig.Get().HostPressureWarnings },
				OnChange: app.SetHostPressureWarnings,
			},
		})}},
		core.Show{When: func() bool { return app.ServerInfo.Get().Features.Storage }, Then: func(cx *core.Scope) core.Node {
			return settingItem(cx, app, "daemon.storage", motion.FormRow{
				TitleFunc: func() string { return locales.DaemonStorage(cx) },
				Control: motion.Action{
					TestID:   "settings-daemon-storage",
					TextFunc: func() string { return locales.DaemonStorageShow(cx) },
					Icon:     lucide.HardDrive,
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					Disabled: func() bool { return app.ConnStatus.Get() != "connected" },
					OnPress:  app.OpenDaemonStorage,
				},
			})
		}},
		settingItem(cx, app, "daemon.logs", motion.FormRow{
			TitleFunc: func() string { return locales.DaemonLogs(cx) },
			Control: motion.Action{
				TestID:   "settings-daemon-logs",
				TextFunc: func() string { return locales.DaemonViewLogs(cx) },
				Icon:     lucide.ScrollText,
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				Disabled: func() bool { return app.ConnStatus.Get() != "connected" },
				OnPress: func() {
					lc.LogsOpen.Set(true)
					app.LoadDaemonLogs()
				},
			},
		}),
		settingItem(cx, app, "daemon.diagnostics", motion.FormRow{
			TitleFunc: func() string { return locales.DiagnosticsTitle(cx) },
			Control: motion.Action{
				TestID:   "settings-open-diagnostics",
				TextFunc: func() string { return locales.DiagnosticsOpen(cx) },
				Icon:     lucide.Activity,
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress:  func() { app.DiagnosticsOpen.Set(true) },
			},
		}),
	)
	return core.Group{
		motion.FormSection{TitleFunc: sectionTitle(cx, locales.SettingsDaemon), Children: rows},
		proxySection(cx, app),
		daemonPlacementSection(cx, app),
		daemonClusterSection(cx, app),
	}
}

// daemonHomeRow shows which Kaji home the local daemon keeps its sessions in. While that is not the home of this computer's daemon it offers to switch, and an app that switched can go back to its own.
func daemonHomeRow(cx *core.Scope, app *state.AppState) core.Node {
	lc := app.Lifecycle
	return settingItem(cx, app, "daemon.home", motion.FormRow{
		TitleFunc: func() string { return locales.DaemonHome(cx) },
		TestID:    "settings-daemon-home",
		Value:     func() string { return state.ShownHome(lc.Home.Get()) },
		DetailFunc: func() string {
			if home := lc.Elsewhere.Get(); home != "" {
				return locales.DaemonHomeElsewhere(cx, state.ShownHome(home))
			}
			if app.CanLeaveHostDaemon() {
				return locales.DaemonHomeOwnDetail(cx, state.ShownHome(""))
			}
			return ""
		},
		Control: core.Show{
			When: func() bool { return lc.Elsewhere.Get() != "" || app.CanLeaveHostDaemon() },
			Then: func(cx *core.Scope) core.Node {
				return motion.Action{
					TestID: "settings-daemon-home-switch",
					TextFunc: func() string {
						if lc.Elsewhere.Get() != "" {
							return locales.DaemonElsewhereSwitch(cx)
						}
						return locales.DaemonHomeOwn(cx)
					},
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					Disabled: func() bool { return lc.Busy.Get() != "" },
					OnPress:  func() { app.FollowHostDaemon(lc.Elsewhere.GetUntracked() != "") },
				}
			},
		},
	})
}

// cliToolRow installs the bundled kaji CLI into ~/.local/bin, as Paseo's desktop "Install CLI" integration does.
func cliToolRow(cx *core.Scope, app *state.AppState) core.Node {
	lc := app.Lifecycle
	app.RefreshCLIStatus()
	return settingItem(cx, app, "daemon.cli", motion.FormRow{
		TitleFunc: func() string { return locales.CliToolTitle(cx) },
		TestID:    "settings-cli-row",
		DetailFunc: func() string {
			st := lc.CLI.Get()
			switch {
			case !st.Available:
				return locales.CliUnavailable(cx)
			case st.Installed:
				return locales.CliInstalledAt(cx, tildePath(st.Target))
			default:
				return locales.CliNotInstalled(cx)
			}
		},
		Control: motion.Action{
			TestID: "settings-cli-install",
			TextFunc: func() string {
				if lc.CLI.Get().Owned {
					return locales.CliUninstall(cx)
				}
				return locales.CliInstall(cx)
			},
			Icon:     lucide.Terminal,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			Disabled: func() bool { return !lc.CLI.Get().Available },
			OnPress: func() {
				if lc.CLI.GetUntracked().Owned {
					app.UninstallCLI()
					return
				}
				app.InstallCLI(func(st state.CLIStatus) {
					app.NotifyInfo(locales.CliInstalledToast(cx))
					if st.ShellUpdated {
						app.NotifyInfo(locales.CliShellUpdated(cx, tildePath(st.RCFile)))
					}
				})
			},
		},
	})
}

// selfUpdating reports whether this copy updates itself or offers its release page, so the updater's preferences apply (tracked).
func selfUpdating(cx *core.Scope) bool {
	m := updater.CapabilityOf(cx).Managed
	return m == updater.ManagedSelf || m == updater.ManagedPage
}

// updateModeRow maps Paseo's automatic / notify / off update modes onto the NSGo updater's automatic checks and downloads.
func updateModeRow(cx *core.Scope, app *state.AppState) core.Node {
	current := func() string {
		st := updater.Status(cx)
		switch {
		case !st.AutomaticChecks:
			return "off"
		case st.AutomaticDownloads:
			return "automatic"
		default:
			return "notify"
		}
	}
	return settingItem(cx, app, "updates.mode", motion.FormRow{
		TitleFunc: func() string { return locales.UpdateMode(cx) },
		Disabled:  func() bool { return !selfUpdating(cx) },
		Control: motion.Select[string]{
			TestID:   "settings-update-mode",
			Value:    current,
			Disabled: func() bool { return !selfUpdating(cx) },
			OnChange: func(v string) {
				updater.SetAutomaticChecks(cx, v != "off")
				updater.SetAutomaticDownloads(cx, v == "automatic")
			},
			Options: []ui.Option[string]{
				{Value: "automatic", LabelFunc: func() string { return locales.UpdateModeAutomatic(cx) }},
				{Value: "notify", LabelFunc: func() string { return locales.UpdateModeNotify(cx) }},
				{Value: "off", LabelFunc: func() string { return locales.UpdateModeOff(cx) }},
			},
		},
	})
}

// updateChannelBeta is the release channel of beta releases, as nsgo build's -release-channel marks them.
const updateChannelBeta = "beta"

// updateChannelRow is Paseo's release channel: the stable releases, or beta ones too (updater.SetChannel). It applies only where this copy reads an appcast (updater.Capability.Channels), so an App Store copy, which looks the app up in the store, keeps it disabled. A phased rollout is the release's own (nsgo build's -phased-rollout), which automatic checks wait their turn for.
func updateChannelRow(cx *core.Scope, app *state.AppState) core.Node {
	return settingItem(cx, app, "updates.channel", motion.FormRow{
		TitleFunc: func() string { return locales.UpdateChannel(cx) },
		Disabled:  func() bool { return !updater.CapabilityOf(cx).Channels },
		Control: motion.Select[string]{
			TestID:   "settings-update-channel",
			Value:    func() string { return updater.Status(cx).Channel },
			Disabled: func() bool { return !updater.CapabilityOf(cx).Channels },
			OnChange: func(v string) { updater.SetChannel(cx, v) },
			Options: []ui.Option[string]{
				{Value: "", LabelFunc: func() string { return locales.UpdateChannelStable(cx) }},
				{Value: updateChannelBeta, LabelFunc: func() string { return locales.UpdateChannelBeta(cx) }},
			},
		},
	})
}

// tildePath shortens a path under the home directory to ~/..., keeping the account name off the settings screen.
func tildePath(p string) string { return shellkit.TildePath(p) }
