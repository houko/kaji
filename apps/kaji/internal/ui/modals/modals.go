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
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// Root mounts all global modals, dialogs, and the Command Center palette.
type Root struct {
	App      *state.AppState
	OpenDesk func(state.NavSection)
	// RunAction performs a keyboard action from state.ShortcutActions by id and reports whether it applied, for the command center's rows of actions.
	RunAction func(id string) bool
	// Sheets draw the dialogs on a phone; nil leaves them dialogs.
	Sheets *Sheets
}

func (r Root) Render(cx *core.Scope) core.Node {
	phoneSheets.Provide(cx, r.Sheets)
	return core.Group{
		commandCenter(cx, r.App, r.RunAction),
		paneWorkspacePicker(cx, r.App),
		newWorkspaceDialog(cx, r.App),
		addHostDialog(cx, r.App),
		sshSetupDialog(cx, r.App),
		pairDeviceDialog(cx, r.App),
		mcpClientDialog(cx, r.App),
		archiveConfirmDialog(cx, r.App),
		resourceEndDialog(cx, r.App),
		sessionMoveDialog(cx, r.App),
		titleRegenerateDialog(cx, r.App),
		workspaceMirrorDialog(cx, r.App),
		replaceDraftDialog(cx, r.App),
		resendDialog(cx, r.App),
		promptFormDialog(cx, r.App),
		promptEditorDialog(cx, r.App),
		promptDeleteDialog(cx, r.App),
		chatSearchDialog(cx, r.App),
		contentSearchDialog(cx, r.App),
		sessionFilesDialog(cx, r.App),
		labelManagerDialog(cx, r.App),
		toolCallDetailsDialog(cx, r.App),
		rewindModalDialog(cx, r.App),
		attachmentLightboxDialog(cx, r.App),
		pictureMarkupDialog(cx, r.App),
		modelBrowserDialog(cx, r.App),
		importSessionDialog(cx, r.App),
		realtimeVoiceOverlay(cx, r.App),
		workspaceRenameDialog(cx, r.App),
		snoozeCustomDialog(cx, r.App),
		sendLaterDialog(cx, r.App),
		projectEditDialog(cx, r.App),
		shortcutsDialog(cx, r.App),
		contextWindowDetailsDialog(cx, r.App),
		diagnosticsDialog(cx, r.App),
		daemonLogsDialog(cx, r.App),
		arenaLauncherDialog(cx, r.App),
		bulkArchiveDialog(cx, r.App),
		keptBranchesDialog(cx, r.App),
		dirtyCloseDialog(cx, r.App),
		terminalCloseDialog(cx, r.App),
		commitDialog(cx, r.App),
		addProjectDialog(cx, r.App),
		onboardingDialog(cx, r.App, r.OpenDesk),
		changelogDialog(cx, r.App),
		shareTargetDialog(cx, r.App),
		newBotDialog(cx, r.App),
		newBotGroupDialog(cx, r.App),
	}
}

const launchChat = string(state.PaneChat)

func newWorkspaceDialog(cx *core.Scope, app *state.AppState) core.Node {
	pathVal := core.NewSignal(cx, "")
	titleVal := core.NewSignal(cx, "")
	useWorktree := core.NewSignal(cx, false)
	branchVal := core.NewSignal(cx, "")
	promptVal := core.NewSignal(cx, "")
	providerVal := core.NewSignal(cx, app.DefaultNewSessionProvider())
	// providerChosen and worktreeChosen are set once the user picks a provider or flips the worktree switch; until then the dialog follows the create-session preferences and the project's last choice.
	providerChosen, worktreeChosen := false, false
	// closed counts how often the dialog was closed. Closing it leaves a creation, which may take many minutes, to run on its own.
	closed := 0
	cx.Effect(func() {
		if !app.NewWorkspaceOpen.Get() {
			closed++
			providerChosen, worktreeChosen = false, false
			app.Shell.NewWorkspaceLaunch.Set(launchChat)
			return
		}
		app.Providers.Get()
		if !providerChosen {
			providerVal.Set(app.DefaultNewSessionProvider())
		}
	})
	cx.Effect(func() {
		dir := pathVal.Get()
		if worktreeChosen {
			return
		}
		useWorktree.Set(app.ProjectWorktreePreference(dir))
	})
	launchVal := app.Shell.NewWorkspaceLaunch
	launchOptions := func() []ui.Option[string] {
		opts := []ui.Option[string]{{Value: launchChat, Label: locales.NewWsLaunchChat(cx)}}
		for _, k := range shellkit.WorkspacePanes {
			if !app.HasPane(k) {
				continue
			}
			switch k {
			case state.PaneChat:
				continue
			case state.PaneTerminal:
				opts = append(opts, ui.Option[string]{Value: state.LaunchTerminalPrefix, Label: locales.NewWsLaunchTerminal(cx)})
			default:
				_, label := shellkit.PaneMeta(cx, k)
				opts = append(opts, ui.Option[string]{Value: string(k), Label: label()})
			}
		}
		for _, p := range app.TerminalProfiles() {
			if p.Default || p.ID == "" || !app.HasPane(state.PaneTerminal) {
				continue
			}
			label := p.Name
			if label == "" {
				label = p.ID
			}
			opts = append(opts, ui.Option[string]{Value: state.LaunchTerminalPrefix + p.ID, Label: label})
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

	providerOptions := func() []ui.Option[string] {
		provs := app.Providers.Get()
		if len(provs) == 0 {
			return []ui.Option[string]{{Value: "demo", Label: "Kaji Demo Agent", Leading: theme.ProviderMark{Provider: "demo", Size: 14}}}
		}
		out := make([]ui.Option[string], 0, len(provs))
		for _, p := range provs {
			lbl := p.Label
			if lbl == "" {
				lbl = p.Provider
			}
			if p.Status == protocol.ProviderStatusReady {
				lbl += " (" + locales.ShellProviderReady(cx) + ")"
			}
			out = append(out, ui.Option[string]{Value: p.Provider, Label: lbl, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 14}})
		}
		return out
	}
	setProvider := func(v string) {
		providerChosen = true
		providerVal.Set(v)
	}
	setWorktree := func(v bool) {
		worktreeChosen = true
		useWorktree.Set(v)
	}

	submit := func() {
		if app.WorkspaceCreation.GetUntracked() != nil {
			return
		}
		cwd := strings.TrimSpace(pathVal.GetUntracked())
		if cwd == "" {
			app.NotifyError(locales.ShellFolderRequired(cx))
			return
		}
		var initSession *protocol.SessionConfig
		var launch string
		cx.Untrack(func() { launch = effectiveLaunch() })
		var prompt string
		if launch == launchChat {
			prompt = strings.TrimSpace(promptVal.GetUntracked())
		}
		if prompt != "" {
			cfg := app.NewSessionConfig(providerVal.GetUntracked())
			initSession = &cfg
		}
		app.RememberProjectWorktree(cwd, useWorktree.GetUntracked())
		req := protocol.CreateWorkspaceRequest{
			Cwd:            cwd,
			Title:          strings.TrimSpace(titleVal.GetUntracked()),
			CreateWorktree: useWorktree.GetUntracked(),
			BranchName:     strings.TrimSpace(branchVal.GetUntracked()),
			InitialSession: initSession,
			InitialPrompt:  prompt,
		}
		typed := func() [4]string {
			return [4]string{pathVal.GetUntracked(), titleVal.GetUntracked(), branchVal.GetUntracked(), promptVal.GetUntracked()}
		}
		submitted, since := typed(), closed
		// A creation that fails leaves the form as it is for another try. One that ends after the user went on to the next task leaves that task's text alone, and a dialog they opened for it too.
		created := func() bool {
			reopened := closed != since && app.NewWorkspaceOpen.GetUntracked()
			if typed() == submitted {
				pathVal.Set("")
				titleVal.Set("")
				branchVal.Set("")
				promptVal.Set("")
				worktreeChosen = false
				useWorktree.Set(false)
				launchVal.Set(launchChat)
			}
			return !reopened
		}
		if profileID, ok := strings.CutPrefix(launch, state.LaunchTerminalPrefix); ok {
			app.CreateWorkspaceWithTerminal(req, profileID, created)
		} else {
			app.CreateWorkspaceInPane(req, state.PaneKind(launch), created)
		}
	}

	if s := phoneSheets.Use(cx); s != nil {
		return s.newWorkspace(cx, app, newWorkspaceForm{
			path: pathVal, title: titleVal, branch: branchVal, prompt: promptVal,
			worktree: useWorktree.Get, setWorktree: setWorktree,
			launches: launchOptions, launch: effectiveLaunch, setLaunch: launchVal.Set,
			providers: providerOptions, provider: providerVal.Get, setProvider: setProvider,
			submit: submit,
		})
	}
	return motion.Dialog{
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
						hostFolderField(cx, app, pathVal, "new-ws-path", locales.ShellFolderPlaceholder)),
					modalField(cx, func() string { return locales.ProjectsName(cx) }, "",
						motion.Input{
							TestID:          "new-ws-title",
							Value:           titleVal.Get,
							OnChange:        titleVal.Set,
							PlaceholderFunc: func() string { return locales.NewWsTitlePlaceholder(cx) },
							LabelFunc:       func() string { return locales.ProjectsName(cx) },
						}),
					motion.FormSection{
						Children: []core.Node{
							motion.FormRow{
								TitleFunc:  func() string { return locales.NewWsWorktreeTitle(cx) },
								DetailFunc: func() string { return locales.NewWsWorktreeDetail(cx) },
								Control: motion.Switch{
									TestID:   "new-ws-worktree-switch",
									Checked:  useWorktree.Get,
									OnChange: setWorktree,
								},
							},
						},
					},
					// A centered dialog moves its origin when the branch field folds. Commit the new field positions together so a click cannot land in the previous row.
					core.Show{
						When: useWorktree.Get,
						Then: func(cx *core.Scope) core.Node {
							return modalField(cx, func() string { return locales.GitBranch(cx) }, "",
								motion.Input{
									TestID:          "new-ws-branch",
									Value:           branchVal.Get,
									OnChange:        branchVal.Set,
									PlaceholderFunc: func() string { return locales.NewWsBranchPlaceholder(cx) },
									LabelFunc:       func() string { return locales.GitBranch(cx) },
								})
						},
					},
					modalField(cx, func() string { return locales.NewWsLaunch(cx) }, "",
						motion.Select[string]{
							TestID:      "new-ws-launch",
							Style:       core.Style{Width: core.Pct(100)},
							Value:       effectiveLaunch,
							OnChange:    launchVal.Set,
							OptionsFunc: launchOptions,
						}),
					core.Show{
						When: func() bool { return effectiveLaunch() == launchChat },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								modalField(cx, func() string { return locales.ComposerProvider(cx) }, "",
									motion.Select[string]{
										TestID: "new-ws-provider",
										// Full width like the fields above, so a provider's name and its "(Ready)" are not cut at the select's default 200 pt.
										Style:       core.Style{Width: core.Pct(100)},
										Value:       providerVal.Get,
										OnChange:    setProvider,
										OptionsFunc: providerOptions,
									}),
								modalField(cx, func() string { return locales.NewWsInitialPrompt(cx) }, "",
									motion.Input{
										TestID:          "new-ws-prompt",
										Value:           promptVal.Get,
										OnChange:        promptVal.Set,
										Multiline:       true,
										PlaceholderFunc: func() string { return locales.NewWsInitialPromptPlaceholder(cx) },
										LabelFunc:       func() string { return locales.NewWsInitialPrompt(cx) },
									}),
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonSecondary,
				OnPress:  func() { app.NewWorkspaceOpen.Set(false) },
			},
			motion.Action{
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
	if snap == nil || snap.SessionID == "" {
		return locales.CreatingWorkspace(cx)
	}
	switch snap.Phase {
	case protocol.CreationWorkspaceReady:
		return locales.StartingSession(cx)
	case protocol.CreationSessionReady, protocol.CreationPromptStarted, protocol.CreationCompleted:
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
	tailnetReady := core.NewSignal(cx, false)
	anyTLS := newAnyTLSForm(cx)
	type scanResult struct {
		link, host string
		tailnet    bool
	}
	scanned := core.NewSignal(cx, scanResult{})
	// What follows a computer that was added, and a code that was scanned. The phone's sheet stays open until the computer answers and submits a scan by itself.
	added, read := func() { app.AddHostOpen.Set(false) }, func() {}
	sheets := phoneSheets.Use(cx)
	var scanGeneration uint64
	scan := func() {
		scanGeneration++
		current := scanGeneration
		cx.ScanCode(core.ScanOptions{}, func(code *core.ScannedCode, err error) {
			if current != scanGeneration || !app.AddHostOpen.GetUntracked() || method.GetUntracked() != "pairing" {
				return
			}
			if err != nil {
				errVal.Set(err.Error())
				return
			}
			if code == nil {
				return
			}
			offer, err := relay.DecodePairingURL(code.Text)
			if err != nil || offer.ServerID == "" || offer.ServerID == "local" || (offer.DirectURL == "" && offer.TailnetURL == "") {
				errVal.Set(locales.PairingInvalidCode(cx))
				return
			}
			// Keep the single-use invitation out of visible inputs, the keyboard and clipboard.
			host := offer.Hostname
			if sheets != nil {
				host = state.ReadableHostName(host, offer.DirectURL+offer.TailnetURL)
			}
			if host == "" {
				host = offer.ServerID
			}
			scanned.Set(scanResult{link: code.Text, host: host, tailnet: offer.TailnetURL != ""})
			urlVal.Set("")
			errVal.Set("")
			read()
		})
	}
	sshTarget := core.NewSignal(cx, "")
	sshPort := core.NewSignal(cx, "")
	daemonPort := core.NewSignal(cx, "")
	daemonPassword := core.NewSignal(cx, "")
	// joined is on once the dialog has saved the SSH host in its fields, which then start empty the next time.
	joined := false
	clearSSH := func() {
		if !joined {
			return
		}
		joined = false
		for _, field := range []*core.Signal[string]{nameVal, sshTarget, sshPort, daemonPort, daemonPassword} {
			field.Set("")
		}
	}
	// What an address came to does not hold for another one.
	cx.Effect(func() {
		for _, field := range []*core.Signal[string]{sshTarget, sshPort, daemonPort, daemonPassword} {
			_ = field.Get()
		}
		if app.SSHSetup.Join.GetUntracked().HostID != "" {
			app.ResetSSHSetup()
		}
	})
	cx.Effect(func() {
		if !app.AddHostOpen.Get() {
			scanGeneration++
			scanned.Set(scanResult{})
			urlVal.Set("")
			errVal.Set("")
			anyTLS.reset()
			clearSSH()
			return
		}
		if app.ScanOnOpen {
			app.ScanOnOpen = false
			method.Set("pairing")
			scan()
		}
	})
	overSSH := func() bool { return method.Get() == state.HostTransportSSH }
	submitSSH := func() {
		join := app.SSHSetup.Join.GetUntracked()
		if join.Connecting {
			return
		}
		errVal.Set("")
		if join.NeedsInstall() {
			app.SetupSSHHostByID(join.HostID)
			return
		}
		if err := app.JoinSSHHost(strings.TrimSpace(nameVal.GetUntracked()), sshTarget.GetUntracked(), parsePortField(sshPort.GetUntracked()), parsePortField(daemonPort.GetUntracked()), daemonPassword.GetUntracked()); err != nil {
			errVal.Set(err.Error())
			return
		}
		joined = true
	}

	submit := func() {
		// Enter confirms the dialog even while the disabled Add button waits for a host setup to finish.
		if app.SSHSetup.Run.GetUntracked().Running {
			return
		}
		if method.GetUntracked() == state.HostTransportSSH {
			submitSSH()
			return
		}
		var err error
		if method.GetUntracked() == state.HostTransportAnyTLS {
			err = app.AddAnyTLSHost(anyTLS.host(strings.TrimSpace(nameVal.GetUntracked())))
		} else if link := strings.TrimSpace(urlVal.GetUntracked()); anytls.IsURI(link) {
			anyTLS.server.Set(link)
			err = app.AddAnyTLSHost(anyTLS.host(strings.TrimSpace(nameVal.GetUntracked())))
		} else {
			input := scanned.GetUntracked().link
			if input == "" {
				input = urlVal.GetUntracked()
			}
			input = strings.TrimSpace(input)
			offer, e := relay.DecodePairingURL(input)
			if e != nil && input != "" && !strings.HasPrefix(input, "ws://") && !strings.HasPrefix(input, "wss://") {
				errVal.Set(locales.PairingBadLink(cx))
				return
			}
			if e == nil && offer.TailnetURL != "" && tailnet.Supported && !tailnetReady.GetUntracked() {
				errVal.Set(locales.TailnetLoginNeeded(cx))
				return
			}
			name := strings.TrimSpace(nameVal.GetUntracked())
			if name == "" && sheets != nil && e == nil {
				name = state.ReadableHostName(offer.Hostname, offer.DirectURL+offer.TailnetURL)
			}
			err = app.AddHostFromPairing(input, name)
		}
		if err != nil {
			errVal.Set(err.Error())
			return
		}
		errVal.Set("")
		nameVal.Set("")
		urlVal.Set("")
		app.ResetSSHSetup()
		sshTarget.Set("")
		sshPort.Set("")
		daemonPort.Set("")
		daemonPassword.Set("")
		anyTLS.reset()
		added()
	}

	if sheets != nil {
		return sheets.addHost(cx, app, addHostForm{
			name: nameVal, link: urlVal, err: errVal, tailnetReady: tailnetReady,
			scanned: func() (string, string) { r := scanned.Get(); return r.link, r.host },
			forget:  func() { scanned.Set(scanResult{}) },
			scan:    scan, submit: submit, added: &added, read: &read, anyTLS: anyTLS,
		})
	}
	return motion.Dialog{
		TestID:    "add-host-dialog",
		Open:      app.AddHostOpen.Get,
		TitleFunc: func() string { return locales.HostAdd(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			app.AddHostOpen.Set(open)
			if !open {
				app.ResetSSHSetup()
			}
		},
		OnConfirm: submit,
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, MinWidth: core.Pt(320)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return state.SSHHostsSupported() || anytls.Supported },
						Then: func(cx *core.Scope) core.Node {
							methods := []ui.Option[string]{{Value: "pairing", LabelFunc: func() string { return locales.HostMethodPairing(cx) }, TestID: "add-host-method-pairing"}}
							if state.SSHHostsSupported() {
								methods = append(methods, ui.Option[string]{Value: state.HostTransportSSH, LabelFunc: func() string { return locales.HostMethodSSH(cx) }, TestID: "add-host-method-ssh"})
							}
							if anytls.Supported {
								methods = append(methods, ui.Option[string]{Value: state.HostTransportAnyTLS, LabelFunc: func() string { return locales.HostMethodAnyTLS(cx) }, TestID: "add-host-method-anytls"})
							}
							return motion.Tabs[string]{
								TestID:    "add-host-method",
								LabelFunc: func() string { return locales.HostAdd(cx) },
								Equal:     true,
								Value:     method.Get,
								OnChange: func(v string) {
									method.Set(v)
									errVal.Set("")
									if !app.SSHSetup.Run.GetUntracked().Running {
										app.ResetSSHSetup()
									}
									if v == state.HostTransportSSH {
										app.LoadSSHConfigHosts()
									}
								},
								Options: methods,
							}
						},
					},
					modalField(cx, func() string { return locales.ProjectsName(cx) }, "",
						motion.Input{
							TestID:      "add-host-name",
							Value:       nameVal.Get,
							OnChange:    nameVal.Set,
							Placeholder: "Workstation",
							LabelFunc:   func() string { return locales.ProjectsName(cx) },
						}),
					motion.Reveal{
						When: func() bool { return method.Get() == state.HostTransportSSH },
						Then: func(cx *core.Scope) core.Node {
							return sshHostFields(cx, app, errVal, sshTarget, sshPort, daemonPort, daemonPassword)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{When: func() bool { return method.Get() == state.HostTransportAnyTLS }, Then: func(cx *core.Scope) core.Node {
								return anyTLSHostFields(cx, anyTLS, errVal)
							}, Else: func(cx *core.Scope) core.Node {
								return core.Show{When: func() bool { return scanned.Get().link != "" }, Then: func(cx *core.Scope) core.Node {
									return modalFieldErr(cx, func() string { return scanned.Get().host }, errVal.Get, core.Group{})
								}, Else: func(cx *core.Scope) core.Node {
									return modalFieldErr(cx, func() string { return locales.SettingsPairingCode(cx) }, errVal.Get,
										motion.Input{
											TestID:      "add-host-url",
											Value:       urlVal.Get,
											OnChange:    urlVal.Set,
											Placeholder: "kaji://pair?offer=... or ws://host:6767/ws",
											LabelFunc:   func() string { return locales.SettingsPairingCode(cx) },
										})
								}}
							}}
						},
					},
					core.Show{
						When: func() bool {
							return app.AddHostOpen.Get() && method.Get() == "pairing" && tailnet.Supported && (scanned.Get().link == "" || scanned.Get().tailnet)
						},
						Then: func(cx *core.Scope) core.Node {
							tailnetReady.Set(false)
							return shellkit.TailnetPanel(cx, app, false, func(st protocol.TailnetStatus) {
								tailnetReady.Set(st.IP != "")
								if st.IP != "" && errVal.GetUntracked() == locales.TailnetLoginNeeded(cx) {
									errVal.Set("")
								}
							})
						},
					},
					core.Show{
						When: func() bool { return cx.Env().CanScanCode() && method.Get() == "pairing" },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TextFunc: func() string { return locales.SettingsPairingScan(cx) },
								Icon:     lucide.QrCode,
								Variant:  ui.ButtonOutline,
								TestID:   "add-host-scan",
								OnPress:  scan,
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TextFunc: func() string {
					// Closing takes back neither the saved host nor its connection.
					if app.SSHSetup.Join.Get().HostID != "" && !app.SSHSetup.Run.Get().Running {
						return locales.ActionClose(cx)
					}
					return locales.ActionCancel(cx)
				},
				Variant: ui.ButtonSecondary,
				OnPress: func() {
					app.AddHostOpen.Set(false)
					app.ResetSSHSetup()
				},
			},
			motion.Action{
				TestID: "add-host-submit",
				TextFunc: func() string {
					if join := app.SSHSetup.Join.Get(); overSSH() && join.NeedsInstall() {
						return locales.HostSetupInstall(cx)
					} else if overSSH() && join.Failed() {
						return locales.PhSettingsRetry(cx)
					}
					return locales.HostAdd(cx)
				},
				Variant: ui.ButtonPrimary,
				Busy: func() bool {
					return overSSH() && (app.SSHSetup.Join.Get().Connecting || app.SSHSetup.Run.Get().Running)
				},
				BusyLabelFunc: func() string {
					if app.SSHSetup.Run.Get().Running {
						return locales.HostSetupRunning(cx)
					}
					return locales.HostConnecting(cx)
				},
				Disabled: func() bool {
					if scanned.Get().tailnet && method.Get() == "pairing" {
						return tailnet.Supported && !tailnetReady.Get()
					}
					return !overSSH() && app.SSHSetup.Run.Get().Running
				},
				OnPress: submit,
			},
		},
	}
}

func pairDeviceDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	endpoint := core.NewSignal(cx, "")
	// Mint a single-use invitation only on demand. Ignore late replies after a close, reopen or host switch.
	var generation uint64
	cx.Effect(func() {
		generation++
		request := generation
		app.PairingOffer.Set(nil)
		app.PairingLink.Set("")
		if !app.PairDialogOpen.Get() || app.ConnStatus.Get() != "connected" {
			return
		}
		_ = endpoint.Get()
		cl := app.Client()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			offer, err := cl.GetPairingOffer(ctx)
			if tailnet.Supported && err == nil && offer.TailnetURL == "" && (strings.HasPrefix(offer.DirectURL, "ws://127.") || strings.HasPrefix(offer.DirectURL, "ws://localhost:") || strings.HasPrefix(offer.DirectURL, "ws://[::1]:")) {
				return
			}
			var inv protocol.CreateInvitationResponse
			if err == nil {
				inv, err = cl.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
			}
			cx.Post(func() {
				if request != generation || app.Client() != cl {
					return
				}
				if err != nil {
					app.PairDialogOpen.Set(false)
					app.NotifyError(err.Error())
					return
				}
				app.PairingOffer.Set(&inv.Offer)
				app.PairingLink.Set(inv.Link)
			})
		}()
	})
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

	caption := func() string {
		if o := app.PairingOffer.Get(); o != nil {
			return locales.PairDeviceHost(cx, o.Hostname)
		}
		if tailnet.Supported && app.ActiveHostID.Get() == "local" && endpoint.Get() == "" {
			return locales.TailnetWaiting(cx)
		}
		return locales.PairDeviceWaiting(cx)
	}
	copyLink := func() {
		if link := app.PairingLink.GetUntracked(); link != "" {
			cx.SetClipboard(link)
			app.NotifyInfo(locales.PairDeviceLinkCopied(cx))
		}
	}

	if s := phoneSheets.Use(cx); s != nil {
		return s.pairDevice(cx, app, qrBytes.Get, caption, copyLink)
	}
	return motion.Dialog{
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
						When: func() bool { return app.PairDialogOpen.Get() && app.ActiveHostID.Get() == "local" && tailnet.Supported },
						Then: func(cx *core.Scope) core.Node {
							return shellkit.TailnetPanel(cx, app, true, func(st protocol.TailnetStatus) { endpoint.Set(st.IP) })
						},
					},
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
						ContentFunc: caption,
						Style:       core.Style{FontSize: 12.5},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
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
			motion.Action{
				TextFunc: func() string { return locales.SettingsCopyLink(cx) },
				Disabled: func() bool { return app.PairingLink.Get() == "" },
				Icon:     lucide.Copy,
				Variant:  ui.ButtonSecondary,
				OnPress:  copyLink,
			},
			motion.Action{
				TestID:   "pair-device-close",
				TextFunc: func() string { return locales.ActionClose(cx) },
				Variant:  ui.ButtonPrimary,
				OnPress:  func() { app.PairDialogOpen.Set(false) },
			},
		},
	}
}

// archiveConfirmDialog asks before archiving one workspace that could lose work. A worktree offers keeping or deleting its worktree; a plain folder has no worktree to delete, so archiving it only keeps its files.
func archiveConfirmDialog(cx *core.Scope, app *state.AppState) core.Node {
	isWorktree := func() bool {
		w := app.ArchiveConfirmWS.Get()
		return w != nil && w.OwnsWorktree()
	}
	archive := func(deleteWorktree bool) {
		w := app.ArchiveConfirmWS.GetUntracked()
		app.ArchiveConfirmWS.Set(nil)
		if w != nil {
			app.Shell.ArchiveWorkspacesNow([]protocol.Workspace{*w}, deleteWorktree, true)
		}
	}
	archiveKeep := func() { archive(false) }
	if s := phoneSheets.Use(cx); s != nil {
		return s.archiveConfirm(cx, app, archive)
	}
	folder := motion.AlertDialog{
		TestID:          "archive-confirm-dialog",
		Open:            func() bool { return app.ArchiveConfirmWS.Get() != nil && !isWorktree() },
		TitleFunc:       func() string { return locales.ConfirmArchiveTitle(cx) },
		DescriptionFunc: func() string { return archiveConfirmDescription(cx, app) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.ArchiveConfirmWS.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { app.ArchiveConfirmWS.Set(nil) },
			},
			{
				TestID:   "archive-confirm-delete",
				TextFunc: func() string { return locales.SessionArchive(cx) },
				Variant:  ui.ButtonPrimary,
				OnPress:  archiveKeep,
			},
		},
	}
	return core.Group{folder, motion.AlertDialog{
		TestID:          "archive-confirm-dialog",
		Open:            isWorktree,
		TitleFunc:       func() string { return locales.ConfirmArchiveTitle(cx) },
		DescriptionFunc: func() string { return archiveConfirmDescription(cx, app) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.ArchiveConfirmWS.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { app.ArchiveConfirmWS.Set(nil) },
			},
			{
				TextFunc: func() string { return locales.ArchiveKeepWorktree(cx) },
				Variant:  ui.ButtonOutline,
				OnPress:  archiveKeep,
			},
			{
				TestID: "archive-confirm-delete",
				TextFunc: func() string {
					r, _ := archiveConfirmRisk(app)
					return archiveDeleteLabel(cx, r.LocalFiles.Risky(), locales.ArchiveDeleteWorktree)
				},
				Role:    core.AlertDestructive,
				Variant: ui.ButtonDanger,
				OnPress: func() { archive(true) },
			},
		},
	}}
}

func modalField(cx *core.Scope, label func() string, _ string, control core.Node) core.Node {
	return modalFieldErr(cx, label, nil, control)
}

func modalFieldErr(cx *core.Scope, label func() string, errFn func() string, control core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 10, MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{
				motion.Crest(lucide.Compass, 26, func() bool { return errFn == nil || errFn() == "" }),
				core.View{Style: core.Style{Width: core.Pt(1), FlexGrow: 1, Background: core.RGBA(0xcda866, .58)}},
			}},
			core.View{Style: core.Style{Gap: 5, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
				theme.Textf(label, 13, ui.Semibold, colors.Accent),
				control,
				core.Show{
					When: func() bool { return errFn != nil && errFn() != "" },
					Then: func(cx *core.Scope) core.Node {
						return theme.Textf(errFn, 12, ui.Regular, colors.Danger)
					},
				}}},
		},
	}
}
