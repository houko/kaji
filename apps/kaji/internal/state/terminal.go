package state

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetSearchListener receives the terminal's find status as it changes; nil stops it.
func (lt *LiveTerminal) SetSearchListener(fn func(terminal.SearchStatus)) {
	lt.searchMu.Lock()
	lt.onSearch = fn
	lt.searchMu.Unlock()
}

func (lt *LiveTerminal) searchChanged(st terminal.SearchStatus) {
	lt.searchMu.Lock()
	fn := lt.onSearch
	lt.searchMu.Unlock()
	if fn != nil {
		fn(st)
	}
}

// TerminalProfiles returns the daemon's terminal profiles.
func (s *AppState) TerminalProfiles() []protocol.TerminalProfile {
	return s.DaemonConfig.Get().TerminalProfiles
}

// RenameTerminal sets a terminal's title on the daemon.
func (s *AppState) RenameTerminal(id, title string) {
	cl := s.Client()
	title = strings.TrimSpace(title)
	if cl == nil || id == "" || title == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		info, err := cl.RenameTerminal(ctx, id, title)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertTerminal(info)
		})
	}()
}

// A workspace refresh can finish after an attach, rename or explicit stop. Older lists cannot override those changes.
func (s *AppState) applyTerminalList(revision uint64, terms []protocol.TerminalInfo) {
	if revision != s.terminalRevision {
		return
	}
	s.Terminals.Set(terms)
	if len(terms) > 0 && s.ActiveTerminalID.GetUntracked() == "" {
		s.ActiveTerminalID.Set(terms[0].ID)
	}
	s.reattachSurvivingTerminals(terms)
}

func (s *AppState) hasPendingReattachTerms() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pendingReattachTerms) > 0
}

func (s *AppState) reattachSurvivingTerminals(terms []protocol.TerminalInfo) {
	cl := s.Client()
	if cl == nil || len(terms) == 0 {
		return
	}
	var toAttach []protocol.TerminalInfo
	s.mu.Lock()
	if s.client == cl && len(s.pendingReattachTerms) > 0 && (s.pendingReattachHost == "" || s.pendingReattachHost == s.clientHostID) {
		for _, t := range terms {
			if _, ok := s.pendingReattachTerms[t.ID]; ok {
				delete(s.pendingReattachTerms, t.ID)
				if _, exists := s.liveTerms[t.ID]; !exists {
					toAttach = append(toAttach, t)
				}
			}
		}
		if len(s.pendingReattachTerms) == 0 {
			s.pendingReattachHost = ""
		}
	}
	s.mu.Unlock()
	for _, t := range toAttach {
		s.reattachTerminal(cl, t)
	}
}

func (s *AppState) reattachHostTerminals(cl *client.Client) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		terms, err := cl.ListTerminals(ctx, "")
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			if s.Client() != cl {
				return
			}
			s.reattachSurvivingTerminals(terms)
		})
	}()
}

type terminalSplit struct {
	workspace, primary string
}

// ToggleTerminalSplit binds the secondary pane to this attachment, regardless of how long the PTY takes to connect.
func (s *AppState) ToggleTerminalSplit() {
	if s.SplitTerminalID.GetUntracked() != "" {
		s.SplitTerminalID.Set("")
		return
	}
	ws, active := s.SelectedWorkspaceID.GetUntracked(), s.ActiveTerminalID.GetUntracked()
	cl := s.Client()
	if ws == "" || active == "" || cl == nil || s.pendingSplit != nil {
		return
	}
	req := &terminalSplit{workspace: ws, primary: active}
	s.pendingSplit = req
	for _, info := range s.Terminals.GetUntracked() {
		if info.ID != active && (info.WorkspaceID == "" || info.WorkspaceID == ws) {
			s.attachTerminal(cl, info, req)
			return
		}
	}
	s.createAndAttachTerminal("", req)
}

func (s *AppState) finishSplit(req *terminalSplit) bool {
	if req == nil || s.pendingSplit != req {
		return false
	}
	s.pendingSplit = nil
	return req.workspace == s.SelectedWorkspaceID.GetUntracked() && req.primary == s.ActiveTerminalID.GetUntracked()
}

func (s *AppState) activateAttachedTerminal(info protocol.TerminalInfo, split *terminalSplit) {
	current := s.finishSplit(split)
	if info.WorkspaceID != "" && info.WorkspaceID != s.SelectedWorkspaceID.GetUntracked() {
		return
	}
	s.upsertTerminal(info)
	if split != nil {
		if current && info.ID != split.primary {
			s.SplitTerminalID.Set(info.ID)
			s.FocusTerminal(info.ID)
		}
		return
	}
	s.ActiveTerminalID.Set(info.ID)
	s.FocusTerminal(info.ID)
}

// FocusTerminal tells the daemon the user looks at a terminal, clearing its finished or needs-input attention.
func (s *AppState) FocusTerminal(id string) {
	cl := s.Client()
	if cl == nil || id == "" {
		return
	}
	hasAttention := false
	for _, t := range s.Terminals.GetUntracked() {
		if t.ID == id && t.Activity != nil && t.Activity.AttentionReason != "" {
			hasAttention = true
		}
	}
	if !hasAttention {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = cl.FocusTerminal(ctx, id)
	}()
}

// terminalVisible reports whether the user is looking at terminal id now.
func (s *AppState) terminalVisible(workspaceID, id string) bool {
	if s.ActiveNav.GetUntracked() != NavWorkspace || s.SelectedWorkspaceID.GetUntracked() != workspaceID {
		return false
	}
	pane := s.ActivePane.GetUntracked() == PaneTerminal || s.SplitPane.GetUntracked() == PaneTerminal
	return pane && (s.ActiveTerminalID.GetUntracked() == id || s.SplitTerminalID.GetUntracked() == id)
}

// onTerminalAttention shows a toast when a terminal the user is not looking at finishes or waits for input, and clears the attention of one they are.
func (s *AppState) onTerminalAttention(ev protocol.TerminalAttentionEvent) {
	if s.terminalVisible(ev.WorkspaceID, ev.TerminalID) {
		s.FocusTerminal(ev.TerminalID)
		return
	}
	title := locales.TerminalAttentionFinished(s.Scope)
	if ev.Reason == protocol.TerminalAttentionNeedsInput {
		title = locales.TerminalAttentionNeedsInput(s.Scope)
	}
	body := ev.Body
	if ws := s.workspaceByID(ev.WorkspaceID); ws != nil {
		body = ws.Title + " · " + body
	} else if ev.Cwd != "" {
		body = filepath.Base(ev.Cwd) + " · " + body
	}
	s.Toasts.Show(ui.ToastContent{
		Title:       title,
		Description: body,
		OnPress:     func() { s.OpenTerminal(ev.WorkspaceID, ev.TerminalID) },
	})
}

func (s *AppState) workspaceByID(id string) *protocol.Workspace {
	for _, w := range s.Workspaces.GetUntracked() {
		if w.ID == id {
			cp := w
			return &cp
		}
	}
	return nil
}

// OpenTerminal shows a workspace's terminal in the Terminal pane.
func (s *AppState) OpenTerminal(workspaceID, id string) {
	if workspaceID != "" && s.SelectedWorkspaceID.GetUntracked() != workspaceID {
		s.SelectWorkspace(workspaceID)
	}
	s.ActiveNav.Set(NavWorkspace)
	if s.ActivePane.GetUntracked() != PaneTerminal && s.SplitPane.GetUntracked() != PaneTerminal {
		s.ActivePane.Set(PaneTerminal)
	}
	s.ActiveTerminalID.Set(id)
	s.FocusTerminal(id)
}

// pendingTerminalLaunchTTL bounds how long a terminal launch waits for its workspace, so a failed create does not launch a terminal in a later workspace.
const pendingTerminalLaunchTTL = time.Minute

type pendingTerminalLaunch struct {
	profileID string
	at        time.Time
}

// CreateWorkspaceWithTerminal creates a workspace whose launch target is a terminal from profileID ("" for the default shell) instead of a chat agent (Paseo's new-workspace LaunchTarget).
func (s *AppState) CreateWorkspaceWithTerminal(req protocol.CreateWorkspaceRequest, profileID string) {
	req.InitialAgent = nil
	req.InitialPrompt = ""
	s.mu.Lock()
	s.pendingTermLaunch = &pendingTerminalLaunch{profileID: profileID, at: time.Now()}
	s.mu.Unlock()
	s.CreateWorkspace(req)
}

// pendingLaunchLocked returns the pending terminal launch unless it expired; s.mu is held.
func (s *AppState) pendingLaunchLocked() *pendingTerminalLaunch {
	if p := s.pendingTermLaunch; p != nil && time.Since(p.at) <= pendingTerminalLaunchTTL {
		return p
	}
	s.pendingTermLaunch = nil
	return nil
}

func (s *AppState) hasPendingTerminalLaunch() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingLaunchLocked() != nil
}

// TakeTerminalLaunchProfile returns and clears the profile a new workspace's first terminal launches from; ok is false when none is pending.
func (s *AppState) TakeTerminalLaunchProfile() (profileID string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pendingLaunchLocked()
	if p == nil {
		return "", false
	}
	s.pendingTermLaunch = nil
	return p.profileID, true
}

// dropPendingTerminalLaunch forgets the pending terminal launch of a workspace that failed to create, so a later workspace's terminal pane starts the default shell.
func (s *AppState) dropPendingTerminalLaunch() {
	s.mu.Lock()
	s.pendingTermLaunch = nil
	s.mu.Unlock()
}

// TerminalFocusGained records that terminal id's view took the keyboard focus.
func (s *AppState) TerminalFocusGained(id string) {
	s.FocusedTerminalID.Set(id)
}

// TerminalFocusLost records that terminal id's view lost the keyboard focus, or went away with it; another terminal that took the focus first keeps it.
func (s *AppState) TerminalFocusLost(id string) {
	if s.FocusedTerminalID.GetUntracked() == id {
		s.FocusedTerminalID.Set("")
	}
}
