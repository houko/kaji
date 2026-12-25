package state

import (
	"github.com/yldm-ai/kaji/packages/protocol"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// Each window remembers locations on its current host. Only navigation signals belong here, never transcript updates, drafts or running operations.
type desktopLocation struct {
	nav                                  NavSection
	workspace, session, file, tab, split string
	revealSession                        string
	revealSeq                            int64
	pane                                 PaneKind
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
		cur.revealSession, cur.revealSeq = "", 0
		if cur == loc {
			return
		}
		h.entries = h.entries[:h.index+1]
	}
	if len(h.entries) == 64 {
		copy(h.entries, h.entries[1:])
		h.entries[63] = loc
		h.index = 63
		return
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
			loc.session = app.SelectedSessionID.Get()
			if app.SplitPane.Get() == PaneSessionChat {
				loc.split = app.SplitSessionID.Get()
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

// Navigate skips workspaces and sessions that have disappeared. Revisiting an editor only selects a buffer that is still open.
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
				if loc.session != app.SelectedSessionID.GetUntracked() {
					app.SelectSession(loc.session)
				}
				if loc.split != "" {
					app.OpenSessionSplit(loc.split)
				} else if app.SplitPane.GetUntracked() == PaneSessionChat {
					app.CloseSessionSplit()
				}
				if loc.revealSession != "" {
					app.JumpToTimelinePrompt(loc.revealSession, loc.revealSeq)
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
		if loc.session == "" {
			return true
		}
		for _, a := range app.Sessions.GetUntracked() {
			if a.ID == loc.session && a.WorkspaceID == ws.ID && !a.Archived {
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
func (s *AppState) EventSource(row protocol.TimelineRow) *protocol.SessionSnapshot {
	d := row.Item.Detail
	if row.Retired || d == nil || d.Type != protocol.ToolDetailSubAgent || d.SubAgentID == "" || !strings.HasPrefix(row.Item.CallID, "kaji-session-message:") {
		return nil
	}
	a := s.Session(d.SubAgentID)
	if !splitCandidate(a) {
		return nil
	}
	return a
}

func (s *AppState) OpenEventSource(reader string, row protocol.TimelineRow) {
	a := s.EventSource(row)
	if a == nil || (row.SessionID != "" && row.SessionID != reader) || a.ID == reader {
		return
	}
	h := &s.Shell.history
	if len(h.entries) > 0 && h.host == s.ActiveHostID.GetUntracked() {
		loc := &h.entries[h.index]
		loc.revealSession, loc.revealSeq = reader, row.Sequence
	}
	if a.ID == s.SelectedSessionID.GetUntracked() {
		s.FocusedChatPane.Set(ChatPaneMain)
		return
	}
	s.OpenSessionSplit(a.ID)
	if s.SessionSplitVisible() {
		s.FocusedChatPane.Set(ChatPaneSplit)
	}
}
