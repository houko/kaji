package modals

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	qrcode "github.com/skip2/go-qrcode"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// Root mounts all global modals, dialogs, and the Command Center palette.
type Root struct {
	App *state.AppState
}

func (r Root) Render(cx *core.Scope) core.Node {
	return core.Group{
		commandCenter(cx, r.App),
		newWorkspaceDialog(cx, r.App),
		addHostDialog(cx, r.App),
		pairDeviceDialog(cx, r.App),
		archiveConfirmDialog(cx, r.App),
		chatSearchDialog(cx, r.App),
		labelManagerDialog(cx, r.App),
		toolCallDetailsDialog(cx, r.App),
		rewindModalDialog(cx, r.App),
		attachmentLightboxDialog(cx, r.App),
		modelBrowserDialog(cx, r.App),
		importSessionDialog(cx, r.App),
		realtimeVoiceOverlay(cx, r.App),
		workspaceRenameDialog(cx, r.App),
		projectEditDialog(cx, r.App),
		shortcutsDialog(cx, r.App),
		contextWindowDetailsDialog(cx, r.App),
		diagnosticsDialog(cx, r.App),
		daemonLogsDialog(cx, r.App),
		arenaLauncherDialog(cx, r.App),
	}
}

func commandCenter(cx *core.Scope, app *state.AppState) core.Node {
	items := func() []base.CommandItem {
		var out []base.CommandItem

		// Quick Actions
		out = append(out,
			base.CommandItem{ID: "action:new-workspace", Label: locales.NewWorkspace(cx), Group: "Actions", Icon: lucide.Plus()},
			base.CommandItem{ID: "action:launch-arena", Label: locales.ArenaTitle(cx), Group: "Actions", Icon: lucide.GitFork()},
			base.CommandItem{ID: "action:open-fleet", Label: locales.NavFleet(cx), Group: "Actions", Icon: lucide.LayoutGrid()},
			base.CommandItem{ID: "action:demo-workspace", Label: locales.WelcomeStartDemo(cx), Group: "Actions", Icon: lucide.Sparkles()},
			base.CommandItem{ID: "action:search-chats", Label: locales.SearchChatsTitle(cx), Group: "Actions", Icon: lucide.Search()},
			base.CommandItem{ID: "action:model-browser", Label: locales.ModelBrowserTitle(cx), Group: "Actions", Icon: lucide.Cpu()},
			base.CommandItem{ID: "action:import-session", Label: locales.ImportSessionTitle(cx), Group: "Actions", Icon: lucide.ClockFading()},
			base.CommandItem{ID: "action:voice-overlay", Label: locales.VoiceOverlayTitle(cx), Group: "Actions", Icon: lucide.AudioLines()},
			base.CommandItem{ID: "action:manage-labels", Label: locales.LabelsTitle(cx), Group: "Actions", Icon: lucide.Tag()},
			base.CommandItem{ID: "action:context-window", Label: locales.ContextWindowTitle(cx), Group: "Actions", Icon: lucide.Gauge()},
			base.CommandItem{ID: "action:diagnostics", Label: locales.DiagnosticsTitle(cx), Group: "Actions", Icon: lucide.Activity()},
			base.CommandItem{ID: "action:shortcuts", Label: locales.ShortcutsModalTitle(cx), Group: "Actions", Icon: lucide.Keyboard()},
			base.CommandItem{ID: "action:pair-device", Label: locales.HostPair(cx), Group: "Actions", Icon: lucide.QrCode()},
			base.CommandItem{ID: "action:add-host", Label: locales.HostAdd(cx), Group: "Actions", Icon: lucide.Server()},
			base.CommandItem{ID: "action:toggle-explorer", Label: locales.ExplorerToggle(cx), Group: "Actions", Icon: lucide.PanelRight()},
		)

		// Navigation
		out = append(out,
			base.CommandItem{ID: "nav:projects", Label: locales.NavProjects(cx), Group: "Navigate", Icon: lucide.FolderGit2()},
			base.CommandItem{ID: "nav:sessions", Label: locales.NavSessions(cx), Group: "Navigate", Icon: lucide.ClockFading()},
			base.CommandItem{ID: "nav:schedules", Label: locales.NavSchedules(cx), Group: "Navigate", Icon: lucide.Clock()},
			base.CommandItem{ID: "nav:workflows", Label: locales.NavWorkflows(cx), Group: "Navigate", Icon: lucide.Workflow()},
			base.CommandItem{ID: "nav:usage", Label: locales.NavUsage(cx), Group: "Navigate", Icon: lucide.Gauge()},
			base.CommandItem{ID: "nav:plugins", Label: locales.NavPlugins(cx), Group: "Navigate", Icon: lucide.Puzzle()},
			base.CommandItem{ID: "nav:settings", Label: locales.NavSettings(cx), Group: "Navigate", Icon: lucide.Settings()},
		)

		// Panes
		out = append(out,
			base.CommandItem{ID: "pane:chat", Label: locales.PaneChat(cx), Group: "Workspace panes", Icon: lucide.MessageSquare()},
			base.CommandItem{ID: "pane:terminal", Label: locales.PaneTerminal(cx), Group: "Workspace panes", Icon: lucide.Terminal()},
			base.CommandItem{ID: "pane:editor", Label: locales.PaneEditor(cx), Group: "Workspace panes", Icon: lucide.FileCode()},
			base.CommandItem{ID: "pane:diff", Label: locales.PaneDiff(cx), Group: "Workspace panes", Icon: lucide.GitCompare()},
			base.CommandItem{ID: "pane:git", Label: locales.PaneGit(cx), Group: "Workspace panes", Icon: lucide.GitBranch()},
			base.CommandItem{ID: "pane:browser", Label: locales.PaneBrowser(cx), Group: "Workspace panes", Icon: lucide.Globe()},
			base.CommandItem{ID: "pane:scripts", Label: locales.PaneScripts(cx), Group: "Workspace panes", Icon: lucide.Play()},
		)
		out = append(out, base.CommandItem{ID: "action:copy-browser-host", Label: locales.BrowserCopyHostName(cx), Description: app.Browser.HostLabel, Group: "Workspace panes", Icon: lucide.Copy()})

		// Workspaces
		for _, w := range app.Workspaces.Get() {
			if w.Archived {
				continue
			}
			out = append(out, base.CommandItem{
				ID:          "ws:" + w.ID,
				Label:       w.Title,
				Description: w.Branch,
				Group:       locales.NavWorkspaces(cx),
				Icon:        lucide.Folder(),
			})
		}

		// Agents
		for _, a := range app.Agents.Get() {
			if a.Archived {
				continue
			}
			out = append(out, base.CommandItem{
				ID:          "agent:" + a.ID,
				Label:       a.Title,
				Description: a.Provider + " · " + string(a.Status),
				Group:       locales.PaneChat(cx),
				Icon:        lucide.Bot(),
			})
		}
		return out
	}

	return ui.CommandDialog{
		TestID: "command-center-dialog",
		Open:   app.CommandOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			app.CommandOpen.Set(open)
		},
		Command: ui.Command{
			TestID:      "command-center-palette",
			Items:       items,
			Placeholder: locales.CommandSearchPlaceholder(cx),
			Empty:       locales.CommandNoResults(cx),
			AutoFocus:   true,
			OnSelect: func(id string) {
				app.CommandOpen.Set(false)
				switch {
				case id == "action:new-workspace":
					app.NewWorkspaceOpen.Set(true)
				case id == "action:launch-arena":
					app.ArenaLauncherOpen.Set(true)
				case id == "action:open-fleet":
					app.ActiveNav.Set(state.NavFleet)
				case id == "action:demo-workspace":
					app.CreateDemoWorkspace()
				case id == "action:search-chats":
					app.ChatSearchOpen.Set(true)
				case id == "action:model-browser":
					app.ModelBrowserOpen.Set(true)
				case id == "action:import-session":
					app.ImportSessionOpen.Set(true)
				case id == "action:voice-overlay":
					app.VoiceOverlayOpen.Set(true)
				case id == "action:manage-labels":
					app.LabelManagerOpen.Set(true)
				case id == "action:context-window":
					app.ContextWindowOpen.Set(true)
				case id == "action:diagnostics":
					app.DiagnosticsOpen.Set(true)
				case id == "action:shortcuts":
					app.ShortcutsDialogOpen.Set(true)
				case id == "action:pair-device":
					app.PairDialogOpen.Set(true)
				case id == "action:add-host":
					app.AddHostOpen.Set(true)
				case id == "action:toggle-explorer":
					app.ExplorerOpen.Update(func(v bool) bool { return !v })
				case id == "nav:projects":
					app.ActiveNav.Set(state.NavProjects)
				case id == "nav:sessions":
					app.ActiveNav.Set(state.NavSessions)
				case id == "nav:schedules":
					app.ActiveNav.Set(state.NavSchedules)
				case id == "nav:workflows":
					app.ActiveNav.Set(state.NavWorkflows)
				case id == "nav:usage":
					app.ActiveNav.Set(state.NavUsage)
					app.RefreshUsage(false)
				case id == "nav:plugins":
					app.ActiveNav.Set(state.NavPlugins)
				case id == "nav:settings":
					app.ActiveNav.Set(state.NavSettings)
				case id == "action:copy-browser-host":
					cx.SetClipboard(app.Browser.HostLabel)
				case strings.HasPrefix(id, "pane:"):
					app.ActiveNav.Set(state.NavWorkspace)
					app.ActivePane.Set(state.PaneKind(strings.TrimPrefix(id, "pane:")))
				case strings.HasPrefix(id, "ws:"):
					app.SelectWorkspace(strings.TrimPrefix(id, "ws:"))
				case strings.HasPrefix(id, "agent:"):
					agID := strings.TrimPrefix(id, "agent:")
					for _, a := range app.Agents.GetUntracked() {
						if a.ID == agID {
							app.SelectWorkspace(a.WorkspaceID)
							app.SelectAgent(a.ID)
							break
						}
					}
				}
			},
			OnCancel: func() { app.CommandOpen.Set(false) },
		},
	}
}

// Launch targets of the new workspace dialog.
const (
	launchChat           = "chat"
	launchTerminalPrefix = "terminal:"
)

func newWorkspaceDialog(cx *core.Scope, app *state.AppState) core.Node {
	pathVal := core.NewSignal(cx, "")
	titleVal := core.NewSignal(cx, "")
	useWorktree := core.NewSignal(cx, false)
	branchVal := core.NewSignal(cx, "")
	promptVal := core.NewSignal(cx, "")
	providerVal := core.NewSignal(cx, "demo")
	// launchVal is the launch target: chat, or a terminal from a profile, "terminal:" being the default shell (Paseo's new-workspace LaunchTarget).
	launchVal := core.NewSignal(cx, launchChat)
	launchOptions := func() []ui.Option[string] {
		opts := []ui.Option[string]{
			{Value: launchChat, Label: locales.NewWsLaunchChat(cx)},
			{Value: launchTerminalPrefix, Label: locales.NewWsLaunchTerminal(cx)},
		}
		for _, p := range app.TerminalProfiles() {
			if p.Default || p.ID == "" {
				continue
			}
			label := p.Name
			if label == "" {
				label = p.ID
			}
			opts = append(opts, ui.Option[string]{Value: launchTerminalPrefix + p.ID, Label: label})
		}
		return opts
	}
	// effectiveLaunch falls back to chat when the chosen profile was removed, as Paseo's launch target does.
	effectiveLaunch := func() string {
		v := launchVal.Get()
		for _, o := range launchOptions() {
			if o.Value == v {
				return v
			}
		}
		return launchChat
	}

	submit := func() {
		if app.WorkspaceCreation.GetUntracked() != nil {
			return
		}
		cwd := strings.TrimSpace(pathVal.GetUntracked())
		if cwd == "" {
			app.NotifyError("Enter a directory path")
			return
		}
		var initAgent *protocol.AgentConfig
		if p := strings.TrimSpace(promptVal.GetUntracked()); p != "" {
			initAgent = &protocol.AgentConfig{Provider: providerVal.GetUntracked()}
		}
		req := protocol.CreateWorkspaceRequest{
			Cwd:            cwd,
			Title:          strings.TrimSpace(titleVal.GetUntracked()),
			CreateWorktree: useWorktree.GetUntracked(),
			BranchName:     strings.TrimSpace(branchVal.GetUntracked()),
			InitialAgent:   initAgent,
			InitialPrompt:  strings.TrimSpace(promptVal.GetUntracked()),
		}
		var launch string
		cx.Untrack(func() { launch = effectiveLaunch() })
		if profileID, ok := strings.CutPrefix(launch, launchTerminalPrefix); ok {
			app.CreateWorkspaceWithTerminal(req, profileID)
		} else {
			app.CreateWorkspace(req)
		}
		pathVal.Set("")
		titleVal.Set("")
		branchVal.Set("")
		promptVal.Set("")
		useWorktree.Set(false)
		launchVal.Set(launchChat)
	}

	return ui.Dialog{
		TestID:    "new-workspace-dialog",
		Open:      app.NewWorkspaceOpen.Get,
		TitleFunc: func() string { return locales.NewWorkspace(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			app.NewWorkspaceOpen.Set(open)
		},
		OnConfirm: submit,
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, MinWidth: core.Pt(320)},
				Children: []core.Node{
					modalField(cx, func() string { return locales.ProjectsPath(cx) }, "",
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 6},
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1},
									Children: []core.Node{
										ui.Input{
											TestID:      "new-ws-path",
											Value:       pathVal.Get,
											OnChange:    pathVal.Set,
											Placeholder: "/path/to/project",
											LabelFunc:   func() string { return locales.ProjectsPath(cx) },
										},
									},
								},
								ui.Button{
									Text:    "Browse",
									Variant: ui.ButtonOutline,
									OnPress: func() {
										cx.PickDirectories(core.PickDirectoriesOptions{}, func(dirs []core.Directory, err error) {
											if err == nil && len(dirs) > 0 && dirs[0].Path != "" {
												pathVal.Set(dirs[0].Path)
											}
										})
									},
								},
							},
						}),
					modalField(cx, func() string { return locales.ProjectsName(cx) }, "",
						ui.Input{
							TestID:      "new-ws-title",
							Value:       titleVal.Get,
							OnChange:    titleVal.Set,
							Placeholder: "Optional workspace title",
							LabelFunc:   func() string { return locales.ProjectsName(cx) },
						}),
					ui.FormSection{
						Children: []core.Node{
							ui.FormRow{
								Title:  "Create isolated Git worktree",
								Detail: "Run this agent on a separate branch without touching your main checkout",
								Control: ui.Switch{
									TestID:   "new-ws-worktree-switch",
									Checked:  useWorktree.Get,
									OnChange: useWorktree.Set,
								},
							},
						},
					},
					core.Show{
						When: useWorktree.Get,
						Then: func(cx *core.Scope) core.Node {
							return modalField(cx, func() string { return locales.GitBranch(cx) }, "",
								ui.Input{
									TestID:      "new-ws-branch",
									Value:       branchVal.Get,
									OnChange:    branchVal.Set,
									Placeholder: "feat/my-task (auto-generated if blank)",
									LabelFunc:   func() string { return locales.GitBranch(cx) },
								})
						},
					},
					modalField(cx, func() string { return locales.NewWsLaunch(cx) }, "",
						ui.Select[string]{
							TestID:      "new-ws-launch",
							Value:       effectiveLaunch,
							OnChange:    launchVal.Set,
							OptionsFunc: launchOptions,
						}),
					core.Show{
						When: func() bool { return effectiveLaunch() == launchChat },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								modalField(cx, func() string { return locales.ComposerProvider(cx) }, "",
									ui.Select[string]{
										TestID: "new-ws-provider",
										Value:  providerVal.Get,
										OnChange: func(v string) {
											providerVal.Set(v)
										},
										OptionsFunc: func() []ui.Option[string] {
											provs := app.Providers.Get()
											if len(provs) == 0 {
												return []ui.Option[string]{{Value: "demo", Label: "Kaji Demo Agent"}}
											}
											out := make([]ui.Option[string], 0, len(provs))
											for _, p := range provs {
												lbl := p.Label
												if lbl == "" {
													lbl = p.Provider
												}
												if p.Status == protocol.ProviderStatusReady {
													lbl += " (Ready)"
												}
												out = append(out, ui.Option[string]{Value: p.Provider, Label: lbl})
											}
											return out
										},
									}),
								modalField(cx, func() string { return "Initial prompt (optional)" }, "",
									ui.Input{
										TestID:      "new-ws-prompt",
										Value:       promptVal.Get,
										OnChange:    promptVal.Set,
										Multiline:   true,
										Placeholder: "Describe the first task for this workspace's agent...",
										Label:       "Initial prompt",
									}),
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			ui.Button{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonSecondary,
				OnPress:  func() { app.NewWorkspaceOpen.Set(false) },
			},
			ui.Button{
				TestID:        "new-ws-submit",
				TextFunc:      func() string { return locales.ActionCreate(cx) },
				Variant:       ui.ButtonPrimary,
				Busy:          app.CreatingWorkspace,
				BusyLabelFunc: func() string { return workspaceCreationLabel(cx, app.WorkspaceCreation.Get()) },
				OnPress:       submit,
			},
		},
	}
}

// workspaceCreationLabel names the step a keyed workspace creation is running.
func workspaceCreationLabel(cx *core.Scope, snap *protocol.CreationSnapshot) string {
	if snap == nil || snap.AgentID == "" {
		return locales.CreatingWorkspace(cx)
	}
	switch snap.Phase {
	case protocol.CreationWorkspaceReady:
		return locales.StartingAgent(cx)
	case protocol.CreationAgentReady, protocol.CreationPromptStarted, protocol.CreationCompleted:
		return locales.SendingPrompt(cx)
	default:
		return locales.CreatingWorkspace(cx)
	}
}

func addHostDialog(cx *core.Scope, app *state.AppState) core.Node {
	nameVal := core.NewSignal(cx, "")
	urlVal := core.NewSignal(cx, "")
	errVal := core.NewSignal(cx, "")
	method := core.NewSignal(cx, "pairing")
	sshTarget := core.NewSignal(cx, "")
	sshPort := core.NewSignal(cx, "")
	daemonPort := core.NewSignal(cx, "")

	submit := func() {
		var err error
		if method.GetUntracked() == state.HostTransportSSH {
			err = app.AddSSHHost(strings.TrimSpace(nameVal.GetUntracked()), sshTarget.GetUntracked(), parsePortField(sshPort.GetUntracked()), parsePortField(daemonPort.GetUntracked()))
		} else {
			err = app.AddHostFromPairing(urlVal.GetUntracked(), strings.TrimSpace(nameVal.GetUntracked()))
		}
		if err != nil {
			errVal.Set(err.Error())
			return
		}
		errVal.Set("")
		nameVal.Set("")
		urlVal.Set("")
		sshTarget.Set("")
		sshPort.Set("")
		daemonPort.Set("")
		app.AddHostOpen.Set(false)
	}

	return ui.Dialog{
		TestID:    "add-host-dialog",
		Open:      app.AddHostOpen.Get,
		TitleFunc: func() string { return locales.HostAdd(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			app.AddHostOpen.Set(open)
		},
		OnConfirm: submit,
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, MinWidth: core.Pt(320)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return state.SSHHostsSupported() },
						Then: func(cx *core.Scope) core.Node {
							return ui.Tabs[string]{
								TestID:    "add-host-method",
								LabelFunc: func() string { return locales.HostAdd(cx) },
								Equal:     true,
								Value:     method.Get,
								OnChange: func(v string) {
									method.Set(v)
									errVal.Set("")
								},
								Options: []ui.Option[string]{
									{Value: "pairing", LabelFunc: func() string { return locales.HostMethodPairing(cx) }, TestID: "add-host-method-pairing"},
									{Value: state.HostTransportSSH, LabelFunc: func() string { return locales.HostMethodSSH(cx) }, TestID: "add-host-method-ssh"},
								},
							}
						},
					},
					modalField(cx, func() string { return locales.ProjectsName(cx) }, "",
						ui.Input{
							TestID:      "add-host-name",
							Value:       nameVal.Get,
							OnChange:    nameVal.Set,
							Placeholder: "Workstation",
							LabelFunc:   func() string { return locales.ProjectsName(cx) },
						}),
					core.Show{
						When: func() bool { return method.Get() == state.HostTransportSSH },
						Then: func(cx *core.Scope) core.Node { return sshHostFields(cx, errVal, sshTarget, sshPort, daemonPort) },
						Else: func(cx *core.Scope) core.Node {
							return modalFieldErr(cx, func() string { return locales.SettingsPairingCode(cx) }, errVal.Get,
								ui.Input{
									TestID:      "add-host-url",
									Value:       urlVal.Get,
									OnChange:    urlVal.Set,
									Placeholder: "kaji://pair?offer=... or ws://host:6767/ws",
									LabelFunc:   func() string { return locales.SettingsPairingCode(cx) },
								})
						},
					},
					core.Show{
						When: func() bool { return cx.Env().CanScanCode() && method.Get() != state.HostTransportSSH },
						Then: func(cx *core.Scope) core.Node {
							return ui.Button{
								TextFunc: func() string { return locales.SettingsPairingScan(cx) },
								Icon:     lucide.QrCode,
								Variant:  ui.ButtonOutline,
								OnPress: func() {
									cx.ScanCode(core.ScanOptions{}, func(code *core.ScannedCode, err error) {
										if err == nil && code != nil && code.Text != "" {
											urlVal.Set(code.Text)
										}
									})
								},
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			ui.Button{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonSecondary,
				OnPress:  func() { app.AddHostOpen.Set(false) },
			},
			ui.Button{
				TestID:   "add-host-submit",
				TextFunc: func() string { return locales.HostAdd(cx) },
				Variant:  ui.ButtonPrimary,
				OnPress:  submit,
			},
		},
	}
}

func pairDeviceDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	qrBytes := core.NewMemoFunc(cx, func() []byte {
		link := app.PairingLink.Get()
		if link == "" {
			return nil
		}
		png, err := qrcode.Encode(link, qrcode.Medium, 220)
		if err != nil {
			return nil
		}
		return png
	}, nil)

	return ui.Dialog{
		TestID:    "pair-device-dialog",
		Open:      app.PairDialogOpen.Get,
		TitleFunc: func() string { return locales.HostPair(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			app.PairDialogOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter, Gap: 12, MinWidth: core.Pt(300)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(qrBytes.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Padding:      core.All(12),
									CornerRadius: 12,
									Background:   core.RGB(0xffffff),
								},
								Children: []core.Node{
									core.Image{
										SourceFunc: func() core.ImageSource {
											return core.ImageSource{Data: qrBytes.Get()}
										},
										Style: core.Style{Width: core.Pt(196), Height: core.Pt(196)},
									},
								},
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							if o := app.PairingOffer.Get(); o != nil {
								return "Host: " + o.Hostname + " · E2EE Noise NK"
							}
							return "Waiting for daemon pairing offer..."
						},
						Style:     core.Style{FontSize: 12.5},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
					},
					core.Text{
						ContentFunc: app.PairingLink.Get,
						MaxLines:    2,
						Style:       core.Style{FontFamily: ui.Mono, FontSize: 11},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Faint()} },
					},
				},
			},
		},
		Footer: []core.Node{
			ui.Button{
				TextFunc: func() string { return locales.SettingsCopyLink(cx) },
				Icon:     lucide.Copy,
				Variant:  ui.ButtonSecondary,
				OnPress: func() {
					if link := app.PairingLink.GetUntracked(); link != "" {
						cx.SetClipboard(link)
						app.NotifyInfo("Copied pairing link")
					}
				},
			},
			ui.Button{
				TextFunc: func() string { return locales.ActionClose(cx) },
				Variant:  ui.ButtonPrimary,
				OnPress:  func() { app.PairDialogOpen.Set(false) },
			},
		},
	}
}

func archiveConfirmDialog(cx *core.Scope, app *state.AppState) core.Node {
	return ui.AlertDialog{
		TestID:          "archive-confirm-dialog",
		Open:            func() bool { return app.ArchiveConfirmWS.Get() != nil },
		TitleFunc:       func() string { return locales.ConfirmArchiveTitle(cx) },
		DescriptionFunc: func() string { return locales.ConfirmArchiveDirty(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.ArchiveConfirmWS.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				OnPress:  func() { app.ArchiveConfirmWS.Set(nil) },
			},
			{
				TextFunc: func() string { return locales.ArchiveKeepWorktree(cx) },
				Variant:  ui.ButtonOutline,
				OnPress: func() {
					w := app.ArchiveConfirmWS.GetUntracked()
					app.ArchiveConfirmWS.Set(nil)
					if w == nil {
						return
					}
					if cl := app.Client(); cl != nil {
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
							defer cancel()
							_, _ = cl.ArchiveWorkspace(ctx, w.ID, false, true)
						}()
					}
				},
			},
			{
				TextFunc: func() string { return locales.ArchiveDeleteWorktree(cx) },
				Role:     core.AlertDestructive,
				Variant:  ui.ButtonDanger,
				OnPress: func() {
					w := app.ArchiveConfirmWS.GetUntracked()
					app.ArchiveConfirmWS.Set(nil)
					if w == nil {
						return
					}
					cl := app.Client()
					if cl == nil {
						return
					}
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						_, _ = cl.ArchiveWorkspace(ctx, w.ID, w.Kind == protocol.WorkspaceKindWorktree, true)
					}()
				},
			},
		},
	}
}

func modalField(cx *core.Scope, label func() string, _ string, control core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Gap: 5},
		Children: []core.Node{
			ui.Textf(label, 12.5, ui.Medium, colors.Text),
			control,
		},
	}
}

func modalFieldErr(cx *core.Scope, label func() string, errFn func() string, control core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Gap: 5},
		Children: []core.Node{
			ui.Textf(label, 12.5, ui.Medium, colors.Text),
			control,
			core.Show{
				When: func() bool { return errFn() != "" },
				Then: func(cx *core.Scope) core.Node {
					return ui.Textf(errFn, 12, ui.Regular, colors.Danger)
				},
			},
		},
	}
}
