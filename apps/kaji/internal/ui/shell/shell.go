package shell

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"
	"github.com/yldm-ai/kaji/apps/kaji/internal/appicon"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	deskscreens "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/screens"
	desksidebar "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/sidebar"
	deskworkspace "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/pet"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// RootWithOptions builds the adapted app root for both the executable and UI tests.
func RootWithOptions(cx *core.Scope, opts state.BootOptions) core.Node {
	// Touch screens get finger-sized controls and narrow windows get sheets for dialogs and menus; NSGo adapts neither unless the app asks.
	ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
	app := state.NewAppState(cx, opts)
	return Root{App: app}
}

// Root mounts the entire Kaji responsive UI shell, keyboard shortcuts, theme/locale sync,
// modals, desktop menus, and toast stack.
type Root struct {
	App *state.AppState
	// Secondary marks a window opened with New Window: it leaves the tray, the application menu, notifications and first-run sheets to the main window.
	Secondary bool
	// InitialWorkspaceID opens this workspace once the host lists it.
	InitialWorkspaceID string
}

func compactLayout(device core.Idiom, width core.Points) bool {
	return device == core.IdiomPhone || device == core.IdiomTablet || (width > 0 && width < theme.CompactBreakpoint)
}

func (r Root) Render(cx *core.Scope) core.Node {
	app := r.App
	colors := ui.ColorsOf(cx)

	if appicon.Supported && !r.Secondary {
		cx.Effect(func() {
			if err := appicon.Apply(app.DockIcon.Get()); err != nil {
				app.NotifyError(err.Error())
			}
		})
	}
	// Keep NSGo appearance & locale synced with persisted user preferences.
	cx.Effect(func() {
		switch app.AppearancePref.Get() {
		case "light":
			cx.SetAppearance(core.AppearanceLight)
		case "dark":
			cx.SetAppearance(core.AppearanceDark)
		default:
			cx.SetAppearance(core.AppearanceSystem)
		}
	})
	cx.Effect(func() {
		cx.SetLocale(app.LanguagePref.Get())
	})
	// The text size is the app's, not a window's: each window sets the same one, so it follows the setting whichever window stays open.
	cx.Effect(func() { cx.SetFontScale(cx.Env().SystemFontScale() * app.InterfaceScale()) })
	// Plugin color themes replace the palette roles they name and take precedence over the built-in dark variants (Paseo theme picker); with neither chosen, NSGo's default theme applies. The first SetTheme runs during render so the subtree built below subscribes to the theme signal.
	// A phone remains a remote console in landscape. Narrow desktop windows also offer compact controls.
	isCompact := core.NewMemo(cx, func() bool {
		return compactLayout(cx.Env().Idiom(), cx.Env().Window().Width)
	})
	motion.Flat.Provide(cx, isCompact.Get)
	activeTheme := func() *core.Theme {
		if t := theme.PluginTheme(app.PluginTheme.Get(), app.Plugins.Get()); t != nil {
			return t
		}
		if isCompact.Get() {
			return theme.PhoneTheme(app.Shell.ThemeVariant.Get())
		}
		return theme.CampusTheme(app.Shell.ThemeVariant.Get())
	}
	cx.Untrack(func() { cx.SetTheme(activeTheme()) })
	cx.Effect(func() {
		t := activeTheme()
		cx.Untrack(func() { cx.SetTheme(t) })
	})

	// Compact navigation reuses the desktop panel signals for Spaces and the files sheet. Keep their wide layout separate across resizes.
	var restorePanels, wideSidebar bool
	cx.Effect(func() {
		compact := isCompact.Get()
		cx.Untrack(func() {
			app.CompactLayout.Set(compact)
			if compact {
				wideSidebar = app.SidebarOpen.GetUntracked()
				restorePanels = true
				app.SidebarOpen.Set(false)
				app.DiffUnified.Set(true)
			} else {
				if restorePanels {
					restorePanels = false
					app.SidebarOpen.Set(wideSidebar)
				}
				// The phone's More list has no place in a wide window.
				app.Shell.MoreOpen.Set(false)
			}
		})
	})

	// Update desktop window title to reflect active workspace.
	cx.Effect(func() {
		nav := app.ActiveNav.Get()
		var prefix string
		switch nav {
		case state.NavWorkspace:
			if ws := app.SelectedWorkspace(); ws != nil {
				prefix = ws.Title
			}
		case state.NavBotHub:
			if bot := app.Bots.SelectedBot(); bot != nil {
				prefix = bot.Name
			} else if grp := app.Bots.SelectedGroup(); grp != nil {
				prefix = grp.Name
			} else {
				prefix = locales.BotsSectionTitle(cx)
			}
		}
		cx.Untrack(func() {
			title := locales.AppName(cx)
			if prefix != "" {
				title = prefix + " — " + title
			}
			desktop.SetTitle(cx, title)
		})
	})

	// In a compact window back goes up a level (mobile.Shell), whether it is the back gesture, Android's back button, the browser's back or Escape, and never stops the session (see shortcuts.Bindings).
	compactNow := func() bool { return core.Untracked(cx, isCompact.Get) }

	j := newJourney(cx, app)
	// A phone and a window that opens as narrow as one land in the control room, and a window narrowed later shows it in the world's place until it is wide again.
	touch := cx.Env().Idiom() == core.IdiomPhone || cx.Env().Idiom() == core.IdiomTablet
	opening, narrow := true, false
	office := false               // the window was narrowed in the company office
	var worldNav state.NavSection // the district the control room took the place of
	cx.Effect(func() {
		compact := isCompact.Get()
		cx.Untrack(func() {
			if compact && !narrow {
				office = !opening && app.ActiveNav.Get() == state.NavStudio
			}
			switch {
			case compact && touch && (opening || app.ActiveNav.Get() == state.NavHome):
				// The page the last launch ended on is not where the next one starts: what waits for the user is.
				app.Shell.SelectMobileTab(state.MobileTabControl)
			case compact && !touch && (!j.journal.Get() && app.ActiveNav.Get() != state.NavStudio || opening && app.ActiveNav.Get() == state.NavHome):
				worldNav = app.ActiveNav.Get()
				app.Shell.SelectMobileTab(state.MobileTabControl)
			case !compact && worldNav != "":
				if app.ActiveNav.Get() == state.NavStudio {
					j.fromControlRoom = true
					app.ActiveNav.Set(worldNav)
				}
				worldNav = ""
			case !compact && narrow && !office && app.ActiveNav.Get() == state.NavStudio && app.Shell.StaffID.Get() == "" && !app.Shell.MoreDetailOpen.Get():
				// Every root tab of a narrow window is NavStudio; a wide one has Home.
				app.ActiveNav.Set(state.NavHome)
			}
			opening, narrow = false, compact
		})
	})
	// Opening the already selected tool emits no ActiveNav change.
	// Reveal it even when the player has walked away from that desk or the Cloudflare page covers it.
	reveal := func() {
		app.Cloudflare.Leave(func() {
			if !compactNow() {
				j.speaking.Set(-1)
				j.setJournal(true)
			}
		})
	}
	window := desktop.CurrentWindow(cx)
	// showing is a menu item that shows a place, which a hidden window would not show and the Cloudflare page would cover.
	showing := func(show func()) func() {
		return func() {
			bringBack(window)
			app.Cloudflare.Leave(show)
		}
	}
	dispatchAction := func(id string) bool {
		ok := runAction(cx, app, id)
		if ok && (strings.HasPrefix(id, "nav.") || strings.HasPrefix(id, "pane.") || strings.HasPrefix(id, "workspace.jump.") || id == "settings.open" || id == "session.new" || id == "terminal.dock") {
			reveal()
		}
		return ok
	}

	// Keyboard shortcuts come from state.ShortcutActions and the user's overrides (see shortcuts.Bindings below).
	selectInitialWorkspace(cx, app, r.InitialWorkspaceID)
	if !r.Secondary {
		installNewWindow(cx, app)
		rememberWindowFrame(cx, app)
		showFirstRunSheets(cx, app, func() bool { return isCompact.Get() || j.journal.Get() })
		installQuitGuard(cx, app, window)
	}

	// Native OS notification press -> jump straight to the session or terminal that raised it. Only the primary window owns notifications and the badge.
	notificationsOwner := !r.Secondary
	cx.OnNotificationPress(func(id string) {
		if !notificationsOwner {
			return
		}
		bringBack(window)
		// The studio's orders open where the player is, also on the map.
		if strings.HasPrefix(id, "studio:") {
			app.Cloudflare.Leave(func() { app.OpenNotificationTarget(id, reveal) })
			return
		}
		app.OpenNotificationTarget(id, reveal)
	})
	// A notification's buttons and its reply answer the session without bringing the app to the front; every window hears the choice and the one that showed the notification answers it.
	cx.OnNotificationAction(func(r core.NotificationResponse) { app.AnswerNotificationAction(r, notificationsOwner) })

	// The app badge is state's (AppState.initBadge). OS notifications come from the daemon's session_attention_required events, which pick one device (see state.handleSessionAttention).

	// Handle incoming kaji://pair?..., kaji://session/<id> and kaji://terminal/<workspace>/<id> deep links (paseo:// too) on desktop and mobile, session links (kaji://h/<serverId>/session/<sessionId>) that wait until their session loads, and prompt links that wait until their project has a workspace.
	app.WatchPendingSessionLinks(cx)
	app.WatchDaemonUpdate(cx)
	app.WatchPendingPromptLinks(cx)
	openLinks := func(links []string) {
		for _, u := range links {
			// Prompt links (kaji://new?prompt=…, a session link with ?prompt=) open a draft and never send it.
			if link, err := state.ParsePromptLink(u); err != nil {
				app.NotifyError(state.PromptLinkErrorText(cx, err))
				continue
			} else if link != nil {
				app.OpenPromptLink(*link)
				continue
			}
			if link := state.ParseSessionDeepLink(u); link != nil {
				app.OpenSessionDeepLink(*link)
				continue
			}
			if target := state.NotificationLinkTarget(u); target != "" {
				app.OpenNotificationTarget(target, func() {})
				continue
			}
			if strings.Contains(u, "pair") {
				if err := app.AddHostFromPairing(u, ""); err == nil {
					app.NotifyInfo(locales.HostPairedFromLink(cx))
				} else {
					app.NotifyError(err.Error())
				}
			}
		}
	}
	handleLinks := func(links []string) {
		bringBack(window)
		app.Cloudflare.Leave(func() { openLinks(links) })
	}
	if !r.Secondary {
		// desktop.OnOpenLinks and mobile.OnOpenLinks register into the same handler list, which hands every link to each handler: one registration serves both, where two opened each link twice.
		desktop.OnOpenLinks(cx, handleLinks)
		// Text, links and files shared from other apps wait in the share sheet (modals/share_target.go) until the user sends or discards them.
		app.Shares.Listen(cx)
	}

	if !r.Secondary {
		// Folders opened from the Finder, the Dock, `kaji open` or the command line select (or create) their workspace.
		desktop.OnOpenFiles(cx, func(paths []string) {
			bringBack(window)
			app.Cloudflare.Leave(func() {
				for _, p := range paths {
					if dir := openProjectDir(p); dir != "" {
						app.OpenProjectPath(dir)
					}
				}
			})
		})

		// Background update checks once a day while automatic checks are on (Sparkle and WinSparkle keep their own schedule).
		updater.CheckDaily(cx)
		app.WatchBackendReleases(cx)
		app.WatchHostDaemon(cx)
	}

	// Install native desktop application menu & system tray.
	if desktop.IsAvailable(cx) && !r.Secondary {
		// While another device controls this computer, a dot floats at the top of the screen over every app.
		if screens.RemoteControlDotAvailable(cx) {
			screens.RemoteControlDot(cx, app)
		}
		pet.Run(cx, app, reveal)
		screens.QuickTask(cx, app)
		screens.WindowPicture(cx, app)
		tray := desktop.NewTray(cx, desktop.TrayOptions{
			Tooltip: locales.AppName(cx),
			Width:   28,
			View: func(tcx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Height: core.Pct(100)},
					Children: []core.Node{
						core.Icon{
							SVG: TrayIcon(),
							StyleFunc: func() core.Style {
								c := core.RGB(0x111111)
								if tcx.Dark() {
									c = core.RGB(0xffffff)
								}
								return core.Style{Width: core.Pt(15), Height: core.Pt(15), Color: c}
							},
						},
					},
				}
			},
			Menu: func() []desktop.MenuItem {
				var items []desktop.MenuItem
				// Being controlled from another device stays one click from ending, window or not.
				if len(app.RemoteDesktop.ControlledBy()) > 0 {
					items = append(items, desktop.MenuItem{Label: locales.TrayStopRemoteControl(cx), OnSelect: app.RemoteDesktop.StopAll}, desktop.MenuItem{Separator: true})
				}
				items = append(items, []desktop.MenuItem{
					{Label: locales.TrayShowWindow(cx), OnSelect: window.Focus},
					{Label: locales.NewWorkspace(cx), OnSelect: showing(func() { runAction(cx, app, "workspace.new") })},
					{Label: locales.NavUsage(cx), OnSelect: showing(func() { app.UsageOpen.Set(true) })},
				}...)
				if app.Cloudflare != nil {
					items = append(items, desktop.MenuItem{Label: "Cloudflare", OnSelect: func() {
						bringBack(window)
						app.Cloudflare.Show()
					}})
				}
				return append(items, []desktop.MenuItem{
					{Label: locales.NavSettings(cx), OnSelect: showing(func() { app.ActiveNav.Set(state.NavSettings) })},
					{Label: locales.SettingsCheckUpdates(cx), OnSelect: func() { updater.Check(cx) }},
					{Separator: true},
					{Label: locales.TrayQuit(cx), Role: desktop.MenuQuit},
				}...)
			},
		})
		keepWithoutWindow(cx, app, window, tray)
		// The menu is rebuilt when a shortcut is rebound, so its key equivalents (which take the key before the window's bindings) follow the user's overrides.
		key := app.Shell.ShortcutCombo
		cx.Effect(func() {
			var panes []desktop.MenuItem
			for _, k := range shellkit.WorkspacePanes {
				if k == state.PaneTerminal {
					panes = append(panes, desktop.MenuItem{Separator: true})
				}
				_, label := shellkit.PaneMeta(cx, k)
				panes = append(panes, desktop.MenuItem{
					Label: label(), Shortcut: key("pane." + string(k)),
					OnSelect: showing(func() { app.OpenPane(k) }),
				})
			}
			desktop.SetApplicationMenu(cx, []desktop.MenuItem{
				{
					Label: locales.AppName(cx),
					Items: []desktop.MenuItem{
						{Label: locales.SettingsCheckUpdates(cx), OnSelect: func() { updater.Check(cx) }},
						{Label: locales.ShellWhatsNew(cx), OnSelect: func() {
							bringBack(window)
							app.Shell.ChangelogOpen.Set(true)
						}},
						{Label: locales.NavSettings(cx), Shortcut: key("settings.open"), OnSelect: showing(func() { app.ActiveNav.Set(state.NavSettings) })},
						{Separator: true},
						{Label: locales.TrayQuit(cx), Role: core.MenuQuit, Shortcut: "mod+q"},
					},
				},
				{
					Label: locales.MenuFile(cx),
					Items: []desktop.MenuItem{
						{Label: locales.NewWorkspace(cx), Shortcut: key("workspace.new"), OnSelect: showing(func() { runAction(cx, app, "workspace.new") })},
						{Label: locales.ShellNewWindow(cx), Shortcut: key("window.new"), OnSelect: func() { runAction(cx, app, "window.new") }},
						{Label: locales.ShellAddProject(cx), OnSelect: showing(func() { app.Shell.AddProjectTab.Set(state.AddProjectFolder); app.Shell.AddProjectOpen.Set(true) })},
						{Label: locales.WelcomeStartDemo(cx), OnSelect: showing(func() { app.CreateDemoWorkspace() })},
						{Separator: true},
						{Label: locales.EditorSave(cx), Shortcut: key("file.save"), OnSelect: func() { app.SaveOpenFile() }},
						{Separator: true},
						{Label: locales.MenuCloseWindow(cx), Role: core.MenuClose, Shortcut: "mod+w"},
					},
				},
				{
					Label: locales.MenuEdit(cx),
					Items: []desktop.MenuItem{
						// A focused field takes Undo first; elsewhere it takes back the last Done, Snooze or Archive.
						{Label: locales.ActionUndo(cx), Role: core.MenuUndo, Shortcut: "mod+z", OnSelect: func() { runAction(cx, app, "workspace.archive.undo") }},
						{Label: locales.MenuRedo(cx), Role: core.MenuRedo, Shortcut: "mod+shift+z"},
						{Separator: true},
						{Label: locales.MenuCut(cx), Role: core.MenuCut, Shortcut: "mod+x"},
						{Label: locales.ActionCopy(cx), Role: core.MenuCopy, Shortcut: "mod+c"},
						{Label: locales.MenuPaste(cx), Role: core.MenuPaste, Shortcut: "mod+v"},
						{Label: locales.ShellSelectAll(cx), Role: core.MenuSelectAll, Shortcut: "mod+a"},
					},
				},
				{
					Label: locales.MenuView(cx),
					Items: []desktop.MenuItem{
						{Label: locales.CommandCenter(cx), Shortcut: key("command-center.toggle"), OnSelect: func() {
							bringBack(window)
							runAction(cx, app, "command-center.toggle")
						}},
						{Label: locales.NavigationBack(cx), Shortcut: key("nav.back"), Disabled: !app.Shell.CanGoBack.Get(), OnSelect: showing(func() { app.Shell.Navigate(-1) })},
						{Label: locales.NavigationForward(cx), Shortcut: key("nav.forward"), Disabled: !app.Shell.CanGoForward.Get(), OnSelect: showing(func() { app.Shell.Navigate(1) })},
						{Label: locales.ShellGroupPanes(cx), Items: panes},
						{Label: locales.WorkspaceSplitMenu(cx), Disabled: app.CompactLayout.Get() || app.ActiveNav.Get() != state.NavWorkspace || app.SelectedWorkspaceID.Get() == "", Items: []desktop.MenuItem{
							{Label: locales.PaneSplitReview(cx), Shortcut: key("split.review"), Checkable: true, Checked: app.SplitPane.Get() == state.PaneDiff, OnSelect: showing(func() { app.ToggleReviewSplit() })},
							{Label: locales.SessionSplitToggle(cx), Shortcut: key("session.split.toggle"), Checkable: true, Checked: app.SplitPane.Get() == state.PaneSessionChat, OnSelect: showing(app.ToggleSessionSplit)},
							{Label: locales.PaneSplitClose(cx), Shortcut: key("split.close"), Disabled: !app.SplitOpen(), OnSelect: showing(func() { app.CloseSplit() })},
						}},
						{Label: locales.TerminalToolWindow(cx), Shortcut: key("terminal.dock"), Disabled: !app.DockAvailable(), Checkable: true, Checked: app.DockVisible(), OnSelect: showing(func() { app.Shell.ToggleTerminalDock() })},
						{Label: locales.SidebarToggle(cx), Shortcut: key("sidebar.toggle.left"), OnSelect: app.ToggleTasks},
						{Label: locales.ExplorerToggle(cx), Shortcut: key("sidebar.toggle.right"), OnSelect: func() { app.ExplorerOpen.Update(func(v bool) bool { return !v }) }},
						{Label: locales.ShellFocusMode(cx), OnSelect: func() { app.Shell.ToggleFocusMode() }},
						{Label: locales.ShellCycleTheme(cx), OnSelect: func() { app.Shell.CycleTheme() }},
						{Separator: true},
						{Label: locales.MenuToggleFullScreen(cx), Disabled: !window.Visible(), OnSelect: func() { desktop.ToggleFullScreen(cx) }},
					},
				},
				{
					Label: locales.ShellSession(cx),
					Items: []desktop.MenuItem{
						{Label: locales.SessionNew(cx), Shortcut: key("session.new"), OnSelect: func() {
							bringBack(window)
							dispatchAction("session.new")
						}},
						{Label: locales.SessionStop(cx), OnSelect: func() { app.StopActiveSession() }},
						{Separator: true},
						{Label: locales.HostPair(cx), OnSelect: func() {
							bringBack(window)
							app.PairDialogOpen.Set(true)
						}},
					},
				},
			})
		})
	}

	sidebarShown := core.NewMemo(cx, func() bool {
		return !isCompact.Get() && app.DesktopTasksShown() && app.ActiveNav.Get() != state.NavSettings && app.ActiveNav.Get() != state.NavStudio
	})
	// Reserve 300 points for the conversation and 280 for each side of a split. A temporary sheet must never replace the user's desktop preference.
	explorerSheet := core.NewMemo(cx, func() bool {
		if isCompact.Get() {
			return true
		}
		w := cx.Env().Window().Width
		if w <= 0 {
			return false
		}
		available := w - 45 - 40
		if sidebarShown.Get() {
			available -= 244
		}
		if app.SplitPane.Get() != "" {
			return available < 2*280+256
		}
		return available < 300+256
	})
	var sheetMode, wideExplorer bool
	cx.Effect(func() {
		sheet := explorerSheet.Get()
		if sheet == sheetMode {
			return
		}
		sheetMode = sheet
		if sheet {
			wideExplorer = app.ExplorerOpen.GetUntracked()
			app.ExplorerOpen.Set(false)
		} else {
			app.ExplorerOpen.Set(wideExplorer)
		}
	})
	motion.Reflow(cx, func() {
		sidebarShown.Get()
		app.Shell.FocusMode.Get()
		app.Shell.KeymapNotice.Get()
	})
	homeShown := core.NewMemo(cx, app.HomeShown)
	destinationMotion := motion.Swap(cx, func() {
		// The compact layout's pages move by themselves.
		if isCompact.Get() {
			return
		}
		app.ActiveNav.Get()
		homeShown.Get()
	})

	destinations := core.View{TestID: "journal-destination",
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Home stands in for the workspace view while no workspace is selected (state.AppState.HomeShown).
			core.Show{When: app.HomeShown, Then: func(cx *core.Scope) core.Node {
				return deskscreens.HomeScreen(cx, app, j.details.GetUntracked())
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return deskworkspace.View{App: app, ExplorerSheet: explorerSheet.Get, Details: j.details.Get, Message: j.message.Get}
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavFleet }, Then: func(cx *core.Scope) core.Node {
				return screens.FleetScreen(cx, app)
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavBotHub }, Then: func(cx *core.Scope) core.Node {
				return deskscreens.BotsScreen(cx, app)
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavProjects }, Then: func(cx *core.Scope) core.Node {
				return screens.ProjectsScreen(cx, app, j.details.GetUntracked())
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavAutomations }, Then: func(cx *core.Scope) core.Node {
				return screens.AutomationsScreen(cx, app)
			}},
			core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavSettings }, Then: func(cx *core.Scope) core.Node {
				return screens.SettingsScreen(cx, app, !j.details.GetUntracked())
			}},
		},
	}
	// Phone and tablet clients operate the host through the control room and its tabs.
	// Desk tools can be opened from the world and dismissed without stopping work.
	journal := func(cx *core.Scope) core.Node {
		return core.View{TestID: "campus-desk", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
			return core.Style{Margin: core.Edges{Top: desktop.TitleBar(cx).Top}}
		}, Children: []core.Node{
			j.companion(cx), j.ribbon(cx),
			core.Show{When: j.hasGuide, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(12), Top: core.Pt(26)}, StyleFunc: func() core.Style { return core.Style{Width: core.Pt(j.guideWidth() - 24)} }, Children: []core.Node{j.nextGuide(cx, "desk-quest")}}
			}},
			core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Overflow: core.Hidden}, StyleFunc: func() core.Style {
				return core.Style{Margin: core.Edges{Left: j.guideWidth()}, Background: colors.Background()}
			}, Children: []core.Node{
				motion.QuietSky(colors.Accent), core.Show{When: func() bool { return !isCompact.Get() && (j.details.Get() || sidebarShown.Get()) }, Then: func(cx *core.Scope) core.Node { return desksidebar.ToolStripe(cx, app) }},
				// Task history is optional. The signal house has its own navigation.
				core.Show{
					When: sidebarShown.Get,
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Width: core.Pt(244), FlexShrink: core.NoShrink},
							Children: []core.Node{
								desksidebar.View{App: app, WithStripe: true},
							},
						}
					},
				},

				destinations,
			}},
			core.Show{When: func() bool { return j.current().nav == state.NavWorkspace }, Then: j.toolbelt},
		}}
	}
	mainContent := core.Show{When: isCompact.Get, Then: func(cx *core.Scope) core.Node {
		return mobile.Shell(cx, app)
	}, Else: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavStudio }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{deskscreens.StudioScreen(cx, app, func() {
				j.entry = studio.LeaveOffice
				j.party.atlas.Set(false)
				j.setJournal(false)
				j.here.Set(state.NavHome)
				app.ActiveNav.Set(state.NavHome)
			})}}
		}, Else: func(cx *core.Scope) core.Node {
			return j.excursion(cx, func(cx *core.Scope) core.Node { return j.world(cx, journal) })
		}}
	}}
	return core.View{
		TestID: "kaji-root",
		Style:  core.Style{Transition: motion.Feedback, FlexGrow: 1, Direction: core.Row, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		// Pointer and touch input anywhere in the window is user activity for notification routing at once (see state.RecordUserActivity).
		OnMouseMove:    func(core.MouseEvent) { app.RecordUserActivity() },
		OnTouchCapture: func(core.TouchEvent) { app.RecordUserActivity() },
		StyleFunc: func() core.Style {
			// The compact layout draws under the status bar and the home indicator: its pages keep clear of them and of the keyboard (mobile.Shell).
			if isCompact.Get() {
				return core.Style{Background: colors.Background()}
			}
			sa := cx.Env().SafeArea()
			bottom := sa.Bottom
			if kb := cx.Env().KeyboardHeight(); kb > bottom {
				bottom = kb
			}
			return core.Style{
				Background: colors.Surface(),
				Padding: core.Edges{
					Top:    sa.Top,
					Right:  sa.Right,
					Bottom: bottom,
					Left:   sa.Left,
				},
			}
		},
		// One drag area for the window, so a sidebar row can be dropped on the composer to mention its session, or on the chat's right edge to open in the session split.
		Children: []core.Node{dragdrop.Area{Children: []core.Node{
			// Main screen content, under the notice that this computer is being controlled from another device.
			core.View{
				TestID: "destination-host",
				Style:  core.Style{Animated: destinationMotion, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				StyleFunc: func() core.Style {
					if top := desktop.TitleBar(cx).Top; top > 0 && (isCompact.Get() || len(app.RemoteDesktop.ControlledBy()) > 0) {
						fill := core.Color(ocean)
						if isCompact.Get() {
							fill = colors.Background()
						}
						return core.Style{Padding: core.Edges{Top: top}, Background: fill}
					}
					return core.Style{}
				},
				Children: []core.Node{
					screens.RemoteControlNotice(cx, app), mainContent,
					// Keep the scene under the native controls and reserve just their height for dragging.
					core.View{TestID: "window-drag", Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn}, StyleFunc: func() core.Style {
						return core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Height: core.Pt(desktop.TitleBar(cx).Top)}
					}},
				},
			},

			j.equipmentMenu(cx),
			// Global modals, dialogs & Command Center
			modals.Root{App: app, RunAction: dispatchAction, OpenDesk: j.desk},
			// Usage shows as a dialog over whatever destination shows.
			screens.UsageDialog(cx, app),
			// Remote desktop covers the app while it shows the active host's screen.
			screens.RemoteDesktopView(cx, app),
			// So does the Cloudflare console, with or without a host.
			screens.CloudflareView(cx, app),

			// Rebindable keyboard shortcuts
			shortcuts.Bindings(app, dispatchAction),

			// Toast stack (bottom-end; inset above the compact bottom tab bar so toasts never block tab navigation)
			core.Show{
				When: isCompact.Get,
				Then: func(cx *core.Scope) core.Node {
					// The system's back closes a toast before it leaves the page: https://github.com/nsgo-dev/nsgo/issues/5393
					return ui.Toasts{Toaster: app.Toasts, Placement: ui.ToastBottomEnd, Inset: 64, Polite: true}
				},
				Else: func(cx *core.Scope) core.Node {
					return ui.Toasts{Toaster: app.Toasts, Placement: ui.ToastBottomEnd, Polite: true}
				},
			},
			cliActivity(cx),
		}}},
	}
}

// TrayIcon returns a clean SVG icon for the desktop menu bar / system tray.
func TrayIcon() *core.SVG {
	return theme.KajiMarkMonoSVG()
}

// openProjectDir returns the directory to open for a delivered path: the path itself when it is a directory, else its parent; empty when it no longer exists.
func openProjectDir(p string) string {
	info, err := os.Stat(p)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return p
	}
	return filepath.Dir(p)
}
