package modals

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/shortcuts"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// commandCenter is the ⌘K palette: actions, navigation, panes, workspaces and agents, plus Paseo's workspace file search (command-center/workspace-file-search.ts), agent controls (agent-control-contributions.ts), archived workspace search (archived-workspaces), tab commands (workspace-contributions.ts) and sidebar grouping (root-contributions.ts).
// run performs a keyboard action by id, for the rows of actions the palette has no row of its own for.
func commandCenter(cx *core.Scope, app *state.AppState, run func(id string) bool) core.Node {
	sh := app.Shell
	query := core.NewSignal(cx, "")
	fileHits := core.NewSignalFunc(cx, []protocol.DirectorySuggestion(nil), nil)
	searching := core.NewSignal(cx, false)
	var timer *time.Timer
	seq := 0

	cx.Effect(func() {
		if app.CommandOpen.Get() {
			return
		}
		cx.Untrack(func() {
			query.Set("")
			fileHits.Set(nil)
			sh.CommandFilesOnly.Set(false)
			sh.CommandComposerOnly.Set(false)
		})
	})
	onQuery := func(q string) {
		query.Set(q)
		seq++
		mine := seq
		if timer != nil {
			timer.Stop()
		}
		if strings.TrimSpace(q) == "" || app.SelectedWorkspaceID.GetUntracked() == "" {
			fileHits.Set(nil)
			searching.Set(false)
			return
		}
		searching.Set(true)
		timer = time.AfterFunc(150*time.Millisecond, func() {
			app.Scope.Post(func() {
				if mine != seq {
					return
				}
				sh.SearchWorkspaceFiles(q, func(hits []protocol.DirectorySuggestion) {
					if mine != seq {
						return
					}
					searching.Set(false)
					fileHits.Set(hits)
				})
			})
		})
	}
	cx.Cleanup(func() {
		if timer != nil {
			timer.Stop()
		}
	})

	fileItems := func() []base.CommandItem {
		var out []base.CommandItem
		for _, f := range fileHits.Get() {
			out = append(out, base.CommandItem{
				ID:          "file:" + f.Path,
				Label:       filepath.Base(f.Path),
				Description: f.Path,
				Keywords:    []string{f.Path},
				Group:       locales.ShellGroupFiles(cx),
				Icon:        lucide.FileCode(),
			})
		}
		return out
	}

	items := func() []base.CommandItem {
		if sh.CommandFilesOnly.Get() {
			return fileItems()
		}
		if sh.CommandComposerOnly.Get() {
			return composerCommandItems(cx, app)
		}
		return commandItems(cx, app, fileItems())
	}

	onSelect := func(id string) {
		app.CommandOpen.Set(false)
		wsID := app.SelectedWorkspaceID.GetUntracked()
		switch {
		case id == "action:new-workspace":
			app.Home.Show(true)
		case id == "action:add-project":
			sh.AddProjectTab.Set(state.AddProjectFolder)
			sh.AddProjectOpen.Set(true)
		case id == "action:new-window":
			if sh.OpenWindowWithWS != nil {
				sh.OpenWindowWithWS("")
			}
		case id == "action:launch-arena":
			app.ArenaLauncherOpen.Set(true)
		case id == "action:open-fleet":
			app.ActiveNav.Set(state.NavFleet)
		case id == "action:demo-workspace":
			app.CreateDemoWorkspace()
		case id == "action:search-chats":
			app.ChatSearchOpen.Set(true)
		case id == "action:search-content":
			app.ContentSearch.Open.Set(true)
		case id == "action:model-browser":
			app.ModelBrowserOpen.Set(true)
		case id == "action:import-session", id == "action:resume-session":
			app.ImportSessionOpen.Set(true)
		case id == "action:voice-overlay":
			app.VoiceOverlayOpen.Set(true)
		case id == "action:manage-labels":
			app.LabelManagerOpen.Set(true)
		case id == "action:context-window":
			app.ContextWindowOpen.Set(true)
		case id == "action:split-pane":
			app.ToggleReviewSplit()
		case id == "action:agent-split":
			app.ActiveNav.Set(state.NavWorkspace)
			app.ToggleAgentSplit()
		case id == "action:diagnostics":
			app.DiagnosticsOpen.Set(true)
		case id == "action:shortcuts":
			app.ShortcutsDialogOpen.Set(true)
		case id == "action:pair-device":
			app.PairDialogOpen.Set(true)
		case id == "action:connect-mcp-client":
			app.MCPClientDialogOpen.Set(true)
		case id == "action:add-host":
			app.AddHostOpen.Set(true)
		case id == "action:toggle-explorer":
			app.ExplorerOpen.Update(func(v bool) bool { return !v })
		case id == "action:focus-mode":
			sh.ToggleFocusMode()
		case id == "action:cycle-theme":
			sh.CycleTheme()
		case id == "action:whats-new":
			sh.ChangelogOpen.Set(true)
		case id == "action:onboarding":
			sh.OnboardingStep.Set(state.OnboardingAppearance)
			sh.OnboardingOpen.Set(true)
		case strings.HasPrefix(id, "shortcut:"):
			run(strings.TrimPrefix(id, "shortcut:"))
		case strings.HasPrefix(id, "review:"):
			run(strings.TrimPrefix(id, "review:"))
		case id == "action:archive-selected":
			sh.RequestArchiveWorkspaces(sh.SelectedWorkspaceIDs.GetUntracked())
		case strings.HasPrefix(id, "group:"):
			mode := strings.TrimPrefix(id, "group:")
			if mode == "none" {
				mode = state.SidebarGroupNone
			}
			_ = sh.SidebarGroupMode.Set(mode)
			_ = sh.SidebarMode.Set(state.SidebarModeList)
		case id == "sidebar:inbox":
			_ = sh.SidebarMode.Set(state.SidebarModeInbox)
		case id == "sidebar:active-first":
			app.SidebarActiveFirst.Update(func(v bool) bool { return !v })
		case id == "sidebar:archived":
			app.ShowArchived.Update(func(v bool) bool { return !v })
		case id == "nav:projects":
			app.ActiveNav.Set(state.NavProjects)
		case id == "nav:automations":
			app.ActiveNav.Set(state.NavAutomations)
		case id == "nav:schedules":
			app.OpenAutomations(state.AutomationsSchedules)
		case id == "nav:workflows":
			app.OpenAutomations(state.AutomationsWorkflows)
		case id == "nav:usage":
			app.UsageOpen.Set(true)
		case id == "nav:plugins":
			app.ActiveNav.Set(state.NavPlugins)
		case id == "nav:settings":
			app.ActiveNav.Set(state.NavSettings)
		case id == "action:copy-browser-host":
			cx.SetClipboard(app.Browser.HostLabel)
		case strings.HasPrefix(id, "pane:"):
			app.ActiveNav.Set(state.NavWorkspace)
			app.ActivePane.Set(state.PaneKind(strings.TrimPrefix(id, "pane:")))
		case id == "tab:prev":
			sh.NavigateWorkspaceTab(-1)
		case id == "tab:next":
			sh.NavigateWorkspaceTab(1)
		case id == "tab:close":
			app.CloseWorkspaceTab(wsID)
		case id == "tab:close-others":
			sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(wsID, "others"))
		case id == "tab:close-left":
			sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(wsID, "left"))
		case id == "tab:close-right":
			sh.CloseWorkspaceTabs(sh.WorkspaceTabsBeside(wsID, "right"))
		case id == "tab:rename":
			app.RenameWorkspaceID.Set(wsID)
		case id == "tab:new-window":
			if sh.OpenWindowWithWS != nil {
				sh.OpenWindowWithWS(wsID)
			}
		case id == "tab:archive":
			sh.RequestArchiveWorkspaces([]string{wsID})
		case id == "tab:reload-agent":
			app.LoadTimeline(app.SelectedAgentID.GetUntracked())
		case id == "tab:copy-resume":
			if a := app.SelectedAgent(); a != nil {
				if cmd := state.ResumeCommand(*a); cmd != "" {
					cx.SetClipboard(cmd)
					app.NotifyInfo(locales.ShellCopied(cx, cmd))
				} else {
					app.NotifyError(locales.ShellResumeUnavailable(cx))
				}
			}
		case id == "tab:copy-path":
			if ws := app.SelectedWorkspace(); ws != nil {
				p := filepath.Join(ws.Cwd, filepath.FromSlash(app.OpenFilePath.GetUntracked()))
				cx.SetClipboard(p)
				app.NotifyInfo(locales.ShellCopied(cx, p))
			}
		case id == "tab:reveal":
			app.ExplorerTab.Set("files")
			app.ExplorerOpen.Set(true)
		case id == "agent-move":
			app.AgentMove.Open(app.SelectedAgentID.GetUntracked(), "", "")
		case id == "agent-side-chat":
			app.AskInSideChat()
		case id == "agent-fork":
			app.ForkAgent(app.SelectedAgentID.GetUntracked(), 0)
		case id == "agent-regenerate-title":
			app.Titles.RegenerateAgent(app.SelectedAgentID.GetUntracked())
		case id == "agent-export":
			app.CopyActiveConversation()
		case id == "agent-copy-link":
			app.CopyAgentLink(app.SelectedAgentID.GetUntracked())
		case id == "agent-archive":
			app.ArchiveAgent(app.SelectedAgentID.GetUntracked())
		case strings.HasPrefix(id, "agent-model:"):
			app.UpdateActiveAgent(protocol.UpdateAgentRequest{AgentID: app.SelectedAgentID.GetUntracked(), Model: strings.TrimPrefix(id, "agent-model:")})
		case strings.HasPrefix(id, "agent-mode:"):
			app.UpdateActiveAgent(protocol.UpdateAgentRequest{AgentID: app.SelectedAgentID.GetUntracked(), Mode: strings.TrimPrefix(id, "agent-mode:")})
		case strings.HasPrefix(id, "agent-thinking:"):
			app.UpdateActiveAgent(protocol.UpdateAgentRequest{AgentID: app.SelectedAgentID.GetUntracked(), ThinkingOption: strings.TrimPrefix(id, "agent-thinking:")})
		case strings.HasPrefix(id, "agent-profile:"):
			pid := strings.TrimPrefix(id, "agent-profile:")
			for _, p := range app.Profiles.GetUntracked() {
				if p.ID == pid {
					app.ApplyProfile(p)
					app.UpdateActiveAgent(protocol.UpdateAgentRequest{AgentID: app.SelectedAgentID.GetUntracked(), Model: p.Model, Mode: p.Mode})
				}
			}
		case id == "composer:stash":
			app.Chat.StashComposer()
		case id == "composer:copy-prompt-link":
			if link := app.ComposerPromptLink(); link != "" {
				cx.SetClipboard(link)
				app.NotifyInfo(locales.ComposerPromptLinkCopied(cx))
			}
		case strings.HasPrefix(id, "stash:"):
			app.ActiveNav.Set(state.NavWorkspace)
			app.ActivePane.Set(state.PaneChat)
			app.Chat.RestoreStash(strings.TrimPrefix(id, "stash:"))
		case strings.HasPrefix(id, "prompt:"):
			app.ActiveNav.Set(state.NavWorkspace)
			app.ActivePane.Set(state.PaneChat)
			app.Prompts.Start(strings.TrimPrefix(id, "prompt:"), state.PromptRun, nil)
		case strings.HasPrefix(id, "file:"):
			app.ActiveNav.Set(state.NavWorkspace)
			app.OpenFile(strings.TrimPrefix(id, "file:"))
		case strings.HasPrefix(id, "archived:"):
			archivedID := strings.TrimPrefix(id, "archived:")
			app.UnarchiveWorkspace(archivedID)
			app.SelectWorkspace(archivedID)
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
	}

	return ui.CommandDialog{
		TestID: "command-center-dialog",
		Open:   app.CommandOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			app.CommandOpen.Set(open)
		},
		Command: ui.Command{
			TestID:        "command-center-palette",
			Items:         items,
			OnQueryChange: onQuery,
			Placeholder:   locales.CommandSearchPlaceholder(cx),
			EmptyText:     locales.CommandNoResults(cx),
			LoadingText:   locales.ShellSearchingFiles(cx),
			Loading:       func() bool { return sh.CommandFilesOnly.Get() && searching.Get() },
			AutoFocus:     true,
			OnSelect:      onSelect,
			OnCancel:      func() { app.CommandOpen.Set(false) },
		},
	}
}

// commandItems lists the palette's rows, with files among them. A row that performs a keyboard action shows the key bound to it now, and every action that works outside a focused list, slot or Review pane has a row.
func commandItems(cx *core.Scope, app *state.AppState, files []base.CommandItem) []base.CommandItem {
	sh := app.Shell
	var out []base.CommandItem
	actions := locales.ShellGroupActions(cx)

	// Quick Actions
	out = append(out,
		base.CommandItem{ID: "action:new-workspace", Label: locales.NewWorkspace(cx), Group: actions, Icon: lucide.Plus()},
		base.CommandItem{ID: "action:add-project", Label: locales.ShellAddProject(cx), Group: actions, Icon: lucide.FolderPlus()},
		base.CommandItem{ID: "action:new-window", Label: locales.ShellNewWindow(cx), Group: actions, Icon: lucide.AppWindow()},
		base.CommandItem{ID: "action:launch-arena", Label: locales.ArenaTitle(cx), Keywords: []string{locales.FleetLaunchArena(cx)}, Group: actions, Icon: lucide.GitFork()},
		base.CommandItem{ID: "action:open-fleet", Label: locales.NavFleet(cx), Group: actions, Icon: lucide.LayoutGrid()},
		base.CommandItem{ID: "action:demo-workspace", Label: locales.WelcomeStartDemo(cx), Group: actions, Icon: lucide.Sparkles()},
		base.CommandItem{ID: "action:search-chats", Label: locales.SearchChatsTitle(cx), Group: actions, Icon: lucide.Search()},
		base.CommandItem{ID: "action:search-content", Label: locales.ContentSearchTitle(cx), Keywords: []string{"grep", "find in files"}, Group: actions, Icon: lucide.TextSearch()},
		base.CommandItem{ID: "action:model-browser", Label: locales.ModelBrowserTitle(cx), Group: actions, Icon: lucide.Cpu()},
		base.CommandItem{ID: "action:import-session", Label: locales.ImportSessionTitle(cx), Group: actions, Icon: lucide.ClockFading()},
		base.CommandItem{ID: "action:resume-session", Label: locales.PaletteResumeSession(cx), Keywords: []string{locales.NavSessions(cx)}, Group: actions, Icon: lucide.RotateCcwClock()},
		base.CommandItem{ID: "action:voice-overlay", Label: locales.VoiceOverlayTitle(cx), Group: actions, Icon: lucide.AudioLines()},
		base.CommandItem{ID: "action:manage-labels", Label: locales.LabelsTitle(cx), Group: actions, Icon: lucide.Tag()},
		base.CommandItem{ID: "action:context-window", Label: locales.ContextWindowTitle(cx), Group: actions, Icon: lucide.Gauge()},
		base.CommandItem{ID: "action:diagnostics", Label: locales.DiagnosticsTitle(cx), Group: actions, Icon: lucide.Activity()},
		base.CommandItem{ID: "action:shortcuts", Label: locales.ShortcutsModalTitle(cx), Group: actions, Icon: lucide.Keyboard()},
		base.CommandItem{ID: "action:pair-device", Label: locales.HostPair(cx), Group: actions, Icon: lucide.QrCode()},
		base.CommandItem{ID: "action:connect-mcp-client", Label: locales.AccessMCPConnect(cx), Keywords: []string{"mcp", "claude code", "codex", "outside agent"}, Group: actions, Icon: lucide.Plug()},
		base.CommandItem{ID: "action:add-host", Label: locales.HostAdd(cx), Group: actions, Icon: lucide.Server()},
		base.CommandItem{ID: "action:toggle-explorer", Label: locales.ExplorerToggle(cx), Group: actions, Icon: lucide.PanelRight()},
		base.CommandItem{ID: "action:focus-mode", Label: locales.ShellFocusMode(cx), Group: actions, Icon: lucide.Maximize(), Checked: sh.FocusMode.Get()},
		base.CommandItem{ID: "action:cycle-theme", Label: locales.ShellCycleTheme(cx), Group: actions, Icon: lucide.Palette()},
		base.CommandItem{ID: "action:whats-new", Label: locales.ShellWhatsNew(cx), Keywords: []string{"changelog", "release notes"}, Group: actions, Icon: lucide.Gift()},
		base.CommandItem{ID: "action:onboarding", Label: locales.ShellOnboardWelcome(cx), Keywords: []string{"onboarding", "setup"}, Group: actions, Icon: lucide.Compass()},
	)
	if app.SelectedWorkspaceID.Get() != "" {
		out = append(out, base.CommandItem{ID: "action:split-pane", Label: locales.PaneSplitReview(cx), Keywords: []string{"split", "side by side"}, Group: actions, Icon: lucide.Columns2(), Checked: app.SplitPane.Get() == state.PaneDiff})
		out = append(out, base.CommandItem{ID: "action:agent-split", Label: locales.AgentSplitToggle(cx), Keywords: []string{"split", "side by side"}, Group: actions, Icon: lucide.Columns2(), Checked: app.SplitPane.Get() == state.PaneAgentChat})
	}
	if len(sh.SelectedWorkspaceIDs.Get()) > 0 {
		out = append(out, base.CommandItem{ID: "action:archive-selected", Label: locales.ShellArchiveSelected(cx, len(sh.SelectedWorkspaceIDs.Get())), Group: actions, Icon: lucide.Archive()})
	}

	// Sidebar grouping (Paseo root-contributions) and the inbox mode (Cindy task inbox), which the groupings leave
	mode := sh.SidebarGroupMode.Get()
	inbox := sh.SidebarMode.Get() == state.SidebarModeInbox
	sidebarGroup := locales.ShellGroupSidebar(cx)
	out = append(out,
		base.CommandItem{ID: "group:none", Label: locales.ShellGroupByNone(cx), Group: sidebarGroup, Icon: lucide.List(), Checked: !inbox && mode == state.SidebarGroupNone},
		base.CommandItem{ID: "group:project", Label: locales.ShellGroupByProject(cx), Group: sidebarGroup, Icon: lucide.FolderGit2(), Checked: !inbox && mode == state.SidebarGroupProject},
		base.CommandItem{ID: "group:status", Label: locales.ShellGroupByStatus(cx), Group: sidebarGroup, Icon: lucide.Activity(), Checked: !inbox && mode == state.SidebarGroupStatus},
		base.CommandItem{ID: "sidebar:inbox", Label: locales.SidebarInbox(cx), Group: sidebarGroup, Icon: lucide.Inbox(), Checked: inbox},
		base.CommandItem{ID: "sidebar:active-first", Label: locales.SidebarActiveFirst(cx), Group: sidebarGroup, Icon: lucide.Zap(), Checked: app.SidebarActiveFirst.Get()},
		base.CommandItem{ID: "sidebar:archived", Label: locales.SidebarArchived(cx), Group: sidebarGroup, Icon: lucide.Archive(), Checked: app.ShowArchived.Get()},
	)

	// Navigation
	out = append(out,
		base.CommandItem{ID: "nav:projects", Label: locales.NavProjects(cx), Group: locales.ShellGroupNavigate(cx), Icon: lucide.FolderGit2()},
		base.CommandItem{ID: "nav:automations", Label: locales.NavAutomations(cx), Group: locales.ShellGroupNavigate(cx), Icon: lucide.Timer()},
		base.CommandItem{ID: "nav:schedules", Label: locales.NavSchedules(cx), Keywords: []string{locales.NavAutomations(cx)}, Group: locales.ShellGroupNavigate(cx), Icon: lucide.Clock()},
		base.CommandItem{ID: "nav:workflows", Label: locales.NavWorkflows(cx), Keywords: []string{locales.NavAutomations(cx)}, Group: locales.ShellGroupNavigate(cx), Icon: lucide.Workflow()},
		base.CommandItem{ID: "nav:usage", Label: locales.NavUsage(cx), Group: locales.ShellGroupNavigate(cx), Icon: lucide.Gauge()},
		base.CommandItem{ID: "nav:plugins", Label: locales.NavPlugins(cx), Group: locales.ShellGroupNavigate(cx), Icon: lucide.Puzzle()},
		base.CommandItem{ID: "nav:settings", Label: locales.NavSettings(cx), Group: locales.ShellGroupNavigate(cx), Icon: lucide.Settings()},
	)

	// Panes
	panes := locales.ShellGroupPanes(cx)
	for _, p := range []struct {
		kind  state.PaneKind
		label string
		icon  func() *core.SVG
	}{
		{state.PaneChat, locales.PaneChat(cx), lucide.MessageSquare},
		{state.PaneTerminal, locales.PaneTerminal(cx), lucide.Terminal},
		{state.PaneEditor, locales.PaneEditor(cx), lucide.FileCode},
		{state.PaneDiff, locales.PaneDiff(cx), lucide.GitCompare},
		{state.PaneGit, locales.PaneGit(cx), lucide.GitBranch},
		{state.PaneBrowser, locales.PaneBrowser(cx), lucide.Globe},
		{state.PaneScripts, locales.PaneScripts(cx), lucide.Play},
	} {
		out = append(out, base.CommandItem{ID: "pane:" + string(p.kind), Label: p.label, Group: panes, Icon: p.icon()})
	}
	// The Review pane's keys work only while it shows; their rows run them there, opening it first.
	if app.SelectedWorkspaceID.Get() != "" {
		review := locales.PaneDiff(cx)
		for _, a := range state.ShortcutActions {
			if a.Scope == state.ScopeReview {
				out = append(out, base.CommandItem{ID: "review:" + a.ID, Label: shortcuts.Label(cx, a.ID), Group: review, Icon: lucide.GitCompare(), Shortcut: app.Shell.ShortcutCombo(a.ID)})
			}
		}
	}
	out = append(out, base.CommandItem{ID: "action:copy-browser-host", Label: locales.BrowserCopyHostName(cx), Description: app.Browser.HostLabel, Group: panes, Icon: lucide.Copy()})

	// Tab commands for the open workspace (Paseo workspace-contributions)
	if ws := app.SelectedWorkspace(); ws != nil && app.ActiveNav.Get() == state.NavWorkspace {
		tabs := locales.ShellGroupTabs(cx)
		out = append(out,
			base.CommandItem{ID: "tab:prev", Label: locales.ShellPrevTab(cx), Group: tabs, Icon: lucide.ChevronLeft()},
			base.CommandItem{ID: "tab:next", Label: locales.ShellNextTab(cx), Group: tabs, Icon: lucide.ChevronRight()},
			base.CommandItem{ID: "tab:close", Label: locales.ShellCloseTab(cx), Group: tabs, Icon: lucide.X()},
			base.CommandItem{ID: "tab:close-others", Label: locales.ShellCloseOthers(cx), Group: tabs, Icon: lucide.X()},
			base.CommandItem{ID: "tab:close-left", Label: locales.ShellCloseLeft(cx), Group: tabs, Icon: lucide.ArrowLeftToLine()},
			base.CommandItem{ID: "tab:close-right", Label: locales.ShellCloseRight(cx), Group: tabs, Icon: lucide.ArrowRightToLine()},
			base.CommandItem{ID: "tab:rename", Label: locales.ShellRename(cx), Group: tabs, Icon: lucide.Pencil()},
			base.CommandItem{ID: "tab:new-window", Label: locales.ShellOpenInNewWindow(cx), Group: tabs, Icon: lucide.AppWindow()},
			base.CommandItem{ID: "tab:archive", Label: locales.ShellArchiveWorkspace(cx), Group: tabs, Icon: lucide.Archive()},
		)
		if app.SelectedAgentID.Get() != "" {
			out = append(out,
				base.CommandItem{ID: "tab:reload-agent", Label: locales.ShellReloadAgent(cx), Group: tabs, Icon: lucide.RefreshCw()},
				base.CommandItem{ID: "tab:copy-resume", Label: locales.ShellCopyResume(cx), Group: tabs, Icon: lucide.Copy()},
			)
		}
		if app.OpenFilePath.Get() != "" {
			out = append(out,
				base.CommandItem{ID: "tab:copy-path", Label: locales.ShellCopyFilePath(cx), Group: tabs, Icon: lucide.Copy()},
				base.CommandItem{ID: "tab:reveal", Label: locales.ShellRevealInFiles(cx), Group: tabs, Icon: lucide.FolderOpen()},
			)
		}
	}

	// Agent controls for the focused agent (Paseo agent-control-contributions)
	out = append(out, agentControlItems(cx, app)...)

	// Composer stash and prompt links (T3 Code composer.stash, "Copy prompt link")
	out = append(out, composerItems(cx, app)...)

	// Workspace files
	out = append(out, files...)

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

	// Archived workspaces, found by title, branch or agent title (Paseo use-archived-workspace-search)
	agents := app.Agents.Get()
	for _, w := range app.Workspaces.Get() {
		if !w.Archived {
			continue
		}
		keywords := []string{w.Branch}
		for _, a := range agents {
			if a.WorkspaceID == w.ID {
				keywords = append(keywords, a.Title)
			}
		}
		out = append(out, base.CommandItem{
			ID:          "archived:" + w.ID,
			Label:       w.Title,
			Description: w.Branch,
			Keywords:    keywords,
			Group:       locales.ShellGroupArchived(cx),
			Icon:        lucide.ArchiveRestore(),
		})
	}

	// Agents
	for _, a := range agents {
		if a.Archived {
			continue
		}
		out = append(out, base.CommandItem{
			ID:          "agent:" + a.ID,
			Label:       a.Title,
			Description: a.Provider + " · " + string(a.Status),
			Group:       locales.PaneChat(cx),
			Icon:        theme.ProviderIconSVG(a.Provider, app.ProviderExtends(a.Provider), cx.Dark()),
		})
	}

	return withShortcuts(cx, app, out)
}

// commandShortcuts maps the palette's rows to the keyboard actions they perform.
var commandShortcuts = map[string]string{
	"action:new-workspace":   "workspace.new",
	"action:new-window":      "window.new",
	"action:open-fleet":      "nav.fleet",
	"action:search-chats":    "search.chats",
	"action:search-content":  "search.content",
	"action:shortcuts":       "shortcuts.dialog.toggle",
	"action:toggle-explorer": "sidebar.toggle.right",
	"action:focus-mode":      "view.toggle.focus",
	"action:cycle-theme":     "theme.cycle",
	"action:agent-split":     "agent.split.toggle",
	"action:split-pane":      "split.review",
	"nav:settings":           "settings.open",
	"pane:chat":              "pane.chat",
	"pane:terminal":          "pane.terminal",
	"pane:editor":            "pane.editor",
	"pane:diff":              "pane.diff",
	"pane:git":               "pane.git",
	"pane:browser":           "pane.browser",
	"pane:scripts":           "pane.scripts",
	"tab:prev":               "workspace.tab.previous",
	"tab:next":               "workspace.tab.next",
	"tab:archive":            "workspace.archive",
	"composer:stash":         "composer.stash",
}

// focusedOffers reports whether action a of a focused scope gets a palette row (tracked): the attention slot's actions that apply to its card on show, and Home's list actions that apply to its selected row; the Review pane's actions have rows of their own verbs.
func focusedOffers(app *state.AppState, a state.ShortcutAction) bool {
	switch a.Scope {
	case state.ScopeSlot:
		return app.Slot.Offers(a.ID)
	case state.ScopeList:
		return app.Home.Offers(a.ID)
	}
	return false
}

// withShortcuts sets the key of each row that performs a keyboard action, and adds a row for every other action that works outside a focused list, slot or Review pane, and for the actions of the attention slot and Home's list that apply now (focusedOffers).
func withShortcuts(cx *core.Scope, app *state.AppState, items []base.CommandItem) []base.CommandItem {
	for i, item := range items {
		if id, ok := commandShortcuts[item.ID]; ok {
			items[i].Shortcut = app.Shell.ShortcutCombo(id)
		}
	}
	covered := make(map[string]bool, len(commandShortcuts))
	for _, id := range commandShortcuts {
		covered[id] = true
	}
	for _, a := range state.ShortcutActions {
		if covered[a.ID] || (a.Scope.Focused() && !focusedOffers(app, a)) {
			continue
		}
		// A slot key works only while the slot has the focus, which the palette takes, so the slot's rows show no key.
		key := ""
		if !a.Scope.Focused() {
			key = app.Shell.ShortcutCombo(a.ID)
		}
		items = append(items, base.CommandItem{
			ID:       "shortcut:" + a.ID,
			Label:    shortcuts.Label(cx, a.ID),
			Group:    shortcuts.GroupLabel(cx, a.Group),
			Icon:     lucide.Keyboard(),
			Shortcut: key,
		})
	}
	return items
}

// agentControlItems switches the focused agent's profile, model, mode and thinking effort from the palette.
func agentControlItems(cx *core.Scope, app *state.AppState) []base.CommandItem {
	a := app.SelectedAgent()
	if a == nil || app.ActiveNav.Get() != state.NavWorkspace {
		return nil
	}
	var prov *protocol.ProviderSnapshotEntry
	for _, p := range app.Providers.Get() {
		if p.Provider == a.Provider {
			cp := p
			prov = &cp
		}
	}
	group := locales.ShellGroupAgent(cx)
	var out []base.CommandItem
	if !app.SelectedAgentMoved() {
		out = append(out, base.CommandItem{ID: "agent-move", Label: locales.AgentMoveAction(cx), Keywords: []string{"move", "copy", "host", "another machine"}, Group: group, Icon: lucide.ArrowRightLeft()})
	}
	// The chat header's agent buttons (chat_pane.go)
	out = append(out,
		base.CommandItem{ID: "agent-side-chat", Label: locales.SideChatAsk(cx), Group: group, Icon: lucide.MessageSquarePlus()},
		base.CommandItem{ID: "agent-fork", Label: locales.AgentFork(cx), Keywords: []string{"fork agent"}, Group: group, Icon: lucide.GitFork()},
		base.CommandItem{ID: "agent-regenerate-title", Label: locales.TitleRegenerate(cx), Group: group, Icon: lucide.Sparkles()},
		base.CommandItem{ID: "agent-export", Label: locales.ChatExportMarkdown(cx), Group: group, Icon: lucide.Download()},
		base.CommandItem{ID: "agent-copy-link", Label: locales.ComposerCopyAgentLink(cx), Group: group, Icon: lucide.Link()},
		base.CommandItem{ID: "agent-archive", Label: locales.AgentArchive(cx), Keywords: []string{"archive agent"}, Group: group, Icon: lucide.Archive()},
	)
	for _, p := range app.Profiles.Get() {
		out = append(out, base.CommandItem{ID: "agent-profile:" + p.ID, Label: locales.ShellUseProfile(cx, p.Name), Description: p.Description, Group: group, Icon: lucide.UserCheck(), Checked: app.SelectedProfileID.Get() == p.ID})
	}
	if prov == nil {
		return out
	}
	var current *protocol.AgentModelDefinition
	for i, m := range prov.Models {
		if m.ID == a.Model {
			current = &prov.Models[i]
		}
		label := m.Label
		if label == "" {
			label = m.ID
		}
		out = append(out, base.CommandItem{ID: "agent-model:" + m.ID, Label: locales.ShellSwitchModel(cx, label), Description: m.Description, Group: group, Icon: lucide.Cpu(), Checked: m.ID == a.Model})
	}
	for _, m := range prov.Modes {
		label := m.Label
		if label == "" {
			label = m.ID
		}
		out = append(out, base.CommandItem{ID: "agent-mode:" + m.ID, Label: locales.ShellSwitchMode(cx, label), Description: m.Description, Group: group, Icon: lucide.Shield(), Checked: m.ID == a.Mode})
	}
	if current != nil {
		for _, t := range current.ThinkingOptions {
			label := t.Label
			if label == "" {
				label = t.ID
			}
			out = append(out, base.CommandItem{ID: "agent-thinking:" + t.ID, Label: locales.ShellSwitchThinking(cx, label), Group: group, Icon: lucide.Brain(), Checked: t.ID == a.ThinkingOption})
		}
	}
	return out
}
