package state

import (
	"github.com/yldm-ai/kaji/packages/protocol"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// Each window remembers locations on its current host. Only navigation signals belong here, never transcript updates, drafts or running operations.
type desktopLocation struct {
	nav                                NavSection
	workspace, agent, file, tab, split string
	revealAgent                        string
	revealSeq                          int64
	pane                               PaneKind
}

type desktopHistory struct {
	host    string
	entries []desktopLocation
	index   int
}

func (h *desktopHistory) visit(host string, loc desktopLocation) {
	if h.host != host {
		*h = desktopHistory{host: host}
	}
	if len(h.entries) > 0 {
		cur := h.entries[h.index]
		cur.revealAgent, cur.revealSeq = "", 0
		if cur == loc {
			return
		}
		h.entries = h.entries[:h.index+1]
	}
	if len(h.entries) == 64 {
		h.entries = h.entries[1:]
	}
	h.entries = append(h.entries, loc)
	h.index = len(h.entries) - 1
}

func (sh *ShellUIState) watchDesktopNavigation(cx *core.Scope) {
	app := sh.app
	cx.Effect(func() {
		host := app.ActiveHostID.Get()
		loc := desktopLocation{nav: app.ActiveNav.Get().Canonical()}
		if app.CompactLayout.Get() {
			sh.TerminalDock.Set("")
			return
		}
		switch loc.nav {
		case NavWorkspace:
			loc.workspace = app.SelectedWorkspaceID.Get()
			if loc.workspace == "" {
				loc.nav = NavHome
				break
			}
			loc.pane = app.ActivePane.Get()
			loc.agent = app.SelectedAgentID.Get()
			if app.SplitPane.Get() == PaneAgentChat {
				loc.split = app.SplitAgentID.Get()
			}
			if loc.pane == PaneEditor {
				loc.file = app.OpenFilePath.Get()
			}
		case NavProjects:
			loc.tab = app.ProjectsTab.Get()
		case NavAutomations:
			loc.tab = app.AutomationsTab.Get()
		}
		splitTerminal := app.SplitPane.Get() == PaneTerminal
		cx.Untrack(func() {
			if host != sh.history.host || sh.TerminalDock.GetUntracked() != loc.workspace || loc.pane == PaneTerminal || splitTerminal {
				sh.TerminalDock.Set("")
			}
			sh.history.visit(host, loc)
			sh.updateHistoryButtons()
		})
	})
}

func (sh *ShellUIState) updateHistoryButtons() {
	sh.CanGoBack.Set(sh.history.index > 0)
	sh.CanGoForward.Set(sh.history.index+1 < len(sh.history.entries))
}

// Navigate skips workspaces and agents that have disappeared. Revisiting an editor only selects a buffer that is still open.
func (sh *ShellUIState) Navigate(delta int) bool {
	app, h := sh.app, &sh.history
	if (delta != -1 && delta != 1) || app.CompactLayout.GetUntracked() || h.host != app.ActiveHostID.GetUntracked() {
		return false
	}
	for i := h.index + delta; i >= 0 && i < len(h.entries); i += delta {
		loc := h.entries[i]
		if !loc.available(app) {
			continue
		}
		h.index = i
		app.Scope.Batch(func() {
			switch loc.nav {
			case NavWorkspace:
				app.OpenWorkspacePane(loc.workspace, loc.pane)
				if loc.agent != app.SelectedAgentID.GetUntracked() {
					app.SelectAgent(loc.agent)
				}
				if loc.split != "" {
					app.OpenAgentSplit(loc.split)
				} else if app.SplitPane.GetUntracked() == PaneAgentChat {
					app.CloseAgentSplit()
				}
				if loc.revealAgent != "" {
					app.JumpToTimelinePrompt(loc.revealAgent, loc.revealSeq)
				}
				if loc.file != "" {
					app.SwitchOpenFile(loc.file)
				}
			case NavAutomations:
				app.OpenAutomations(loc.tab)
			case NavProjects:
				app.OpenProjects(loc.tab)
			default:
				app.ActiveNav.Set(loc.nav)
			}
			sh.updateHistoryButtons()
		})
		return true
	}
	return false
}

func (loc desktopLocation) available(app *AppState) bool {
	if loc.nav != NavWorkspace {
		return true
	}
	if ToolPane(loc.pane) {
		var tools []PaneKind
		var files []OpenFileTab
		if loc.workspace == app.SelectedWorkspaceID.GetUntracked() {
			tools = app.OpenToolPanes.GetUntracked()
			if loc.file != "" {
				files = app.OpenFiles.GetUntracked()
			}
		} else if session := app.Shell.sessions[loc.workspace]; session != nil {
			tools, files = session.layout.ToolPanes, session.openFiles
		}
		if !slices.Contains(tools, loc.pane) || (loc.file != "" && !slices.ContainsFunc(files, func(tab OpenFileTab) bool { return tab.Path == loc.file })) {
			return false
		}
	}
	for _, ws := range app.Workspaces.GetUntracked() {
		if ws.ID != loc.workspace || ws.Archived {
			continue
		}
		if loc.agent == "" {
			return true
		}
		for _, a := range app.Agents.GetUntracked() {
			if a.ID == loc.agent && a.WorkspaceID == ws.ID && !a.Archived {
				return true
			}
		}
	}
	return false
}

// TerminalDock holds the owning workspace ID. Hiding the panel detaches its view without killing the daemon PTY.
func (s *AppState) DockAvailable() bool {
	return !s.CompactLayout.Get() && s.ActiveNav.Get() == NavWorkspace && s.SelectedWorkspaceID.Get() != "" && s.ActivePane.Get() != PaneTerminal && s.SplitPane.Get() != PaneTerminal
}

func (s *AppState) DockVisible() bool {
	return s.DockAvailable() && !s.Shell.FocusMode.Get() && s.Shell.TerminalDock.Get() == s.SelectedWorkspaceID.Get()
}

func (sh *ShellUIState) ToggleTerminalDock() bool {
	if !core.Untracked(sh.app.Scope, sh.app.DockAvailable) {
		return false
	}
	visible := core.Untracked(sh.app.Scope, sh.app.DockVisible)
	if sh.FocusMode.GetUntracked() {
		sh.ToggleFocusMode()
	}
	if !visible {
		sh.TerminalDock.Set(sh.app.SelectedWorkspaceID.GetUntracked())
	} else {
		sh.TerminalDock.Set("")
	}
	return true
}

// EventSource resolves only daemon-attributed deliveries. Provider subagent handles are scoped to their parent.
func (s *AppState) EventSource(row protocol.TimelineRow) *protocol.AgentSnapshot {
	d := row.Item.Detail
	if row.Retired || d == nil || d.Type != protocol.ToolDetailSubAgent || d.SubAgentID == "" || !strings.HasPrefix(row.Item.CallID, "kaji-agent-message:") {
		return nil
	}
	a := s.Agent(d.SubAgentID)
	if !splitCandidate(a) {
		return nil
	}
	return a
}

func (s *AppState) OpenEventSource(reader string, row protocol.TimelineRow) {
	a := s.EventSource(row)
	if a == nil || (row.AgentID != "" && row.AgentID != reader) || a.ID == reader {
		return
	}
	h := &s.Shell.history
	if len(h.entries) > 0 && h.host == s.ActiveHostID.GetUntracked() {
		loc := &h.entries[h.index]
		loc.revealAgent, loc.revealSeq = reader, row.Sequence
	}
	if a.ID == s.SelectedAgentID.GetUntracked() {
		s.FocusedChatPane.Set(ChatPaneMain)
		return
	}
	s.OpenAgentSplit(a.ID)
	if s.AgentSplitVisible() {
		s.FocusedChatPane.Set(ChatPaneSplit)
	}
}
