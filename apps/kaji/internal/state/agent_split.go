package state

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Agent split (Alma split panes): a second agent's chat beside the selected one, with its own composer draft, attachments, queue and approvals, so an implementer and its reviewer, or two arena lanes, can be watched and steered side by side. A workspace has at most one split, remembered with its layout; compact windows show none.

// The chats a composer can belong to, for FocusedChatPane.
const (
	ChatPaneMain  = "main"
	ChatPaneSplit = "split"
)

// recentAgentsMax bounds the agents the split toggle remembers.
const recentAgentsMax = 20

// AgentSplitDrag is what a sidebar row carries while it is dragged towards the chat's right edge to open in the split.
type AgentSplitDrag struct {
	WorkspaceID string
	AgentID     string
}

func (s *AppState) initAgentSplit(cx *core.Scope) {
	// The agents shown in the main view, most recent first. An agent the main view takes from the split leaves its place to the agent it replaced, as a swap.
	cx.Effect(func() {
		sel := s.SelectedAgentID.Get()
		cx.Untrack(func() {
			prev := s.lastSelected
			s.lastSelected = sel
			if sel != "" {
				s.recentAgents = append([]string{sel}, slices.DeleteFunc(slices.Clone(s.recentAgents), func(id string) bool { return id == sel })...)
				if len(s.recentAgents) > recentAgentsMax {
					s.recentAgents = s.recentAgents[:recentAgentsMax]
				}
			}
			if sel == "" || s.SplitPane.GetUntracked() != PaneAgentChat || s.SplitAgentID.GetUntracked() != sel {
				return
			}
			if prev != sel && splitCandidate(s.agentUntracked(prev)) {
				s.SplitAgentID.Set(prev)
				s.LoadTimeline(prev)
				return
			}
			s.CloseAgentSplit()
		})
	})
	// An agent archived or gone while it is in the split leaves nothing to show. An empty list is a host still connecting, not a deletion.
	cx.Effect(func() {
		if s.SplitPane.Get() != PaneAgentChat {
			return
		}
		id := s.SplitAgentID.Get()
		agents := s.Agents.Get()
		cx.Untrack(func() {
			for _, a := range agents {
				if a.ID == id {
					if !splitCandidate(&a) {
						s.CloseAgentSplit()
					}
					return
				}
			}
			if id == "" || len(agents) > 0 {
				s.CloseAgentSplit()
			}
		})
	})
}

// splitCandidate reports whether an agent can show in the split: any agent of the host but side chats, which open in their own pane, and archived ones.
func splitCandidate(a *protocol.AgentSnapshot) bool {
	return a != nil && a.SideChatOf == "" && !a.Archived
}

// SplitAgent returns the agent the split pane shows, or nil (tracked).
func (s *AppState) SplitAgent() *protocol.AgentSnapshot {
	if s.SplitPane.Get() != PaneAgentChat {
		return nil
	}
	return s.Agent(s.SplitAgentID.Get())
}

// Agent returns agent id, or nil (tracked).
func (s *AppState) Agent(id string) *protocol.AgentSnapshot {
	if id == "" {
		return nil
	}
	list := s.Agents.Get()
	if idx := s.agentIdx.findAgent(list, id); idx >= 0 {
		cp := list[idx]
		return &cp
	}
	return nil
}

// AgentSplitVisible reports whether an agent shows in the split pane now; compact windows keep a remembered split but do not show it (tracked).
func (s *AppState) AgentSplitVisible() bool {
	return !s.CompactLayout.Get() && s.SplitPane.Get() == PaneAgentChat && s.SplitAgentID.Get() != ""
}

// CanOpenAgentSplit reports whether agentID can open in the split beside the agent on screen (tracked).
func (s *AppState) CanOpenAgentSplit(agentID string) bool {
	return agentID != "" && agentID != s.SelectedAgentID.Get() && splitCandidate(s.Agent(agentID))
}

// OpenAgentSplit shows agentID in the split pane beside the selected agent, replacing a side chat there. A compact window has no split, so it opens the agent instead.
func (s *AppState) OpenAgentSplit(agentID string) {
	a := s.agentUntracked(agentID)
	if !splitCandidate(a) {
		return
	}
	if s.CompactLayout.GetUntracked() || s.SelectedWorkspaceID.GetUntracked() == "" {
		s.OpenAgent(agentID)
		return
	}
	if agentID == s.SelectedAgentID.GetUntracked() {
		return
	}
	if s.SplitPane.GetUntracked() == PaneSideChat {
		s.CloseSideChat()
	}
	s.ActiveNav.Set(NavWorkspace)
	s.SplitAgentID.Set(agentID)
	s.SplitPane.Set(PaneAgentChat)
	s.LoadTimeline(agentID)
}

// OpenWorkspaceInSplit shows workspace wsID's most recent agent in the split, other than the one on screen, as dropping its sidebar row on the chat's edge does.
func (s *AppState) OpenWorkspaceInSplit(wsID string) {
	id := s.recentOtherAgent(wsID)
	if id == "" {
		s.NotifyInfo(locales.AgentSplitNoOther(s.Scope))
		return
	}
	s.OpenAgentSplit(id)
}

// DropInSplit opens what a sidebar row carried onto the chat's edge.
func (s *AppState) DropInSplit(d AgentSplitDrag) {
	if d.AgentID != "" {
		s.OpenAgentSplit(d.AgentID)
		return
	}
	s.OpenWorkspaceInSplit(d.WorkspaceID)
}

// CloseAgentSplit closes the split pane when it shows an agent (Alma "Ungroup").
func (s *AppState) CloseAgentSplit() {
	if s.SplitPane.GetUntracked() == PaneAgentChat {
		s.SplitPane.Set("")
	}
	s.SplitAgentID.Set("")
	s.FocusedChatPane.Set(ChatPaneMain)
}

// ToggleAgentSplit closes the agent split, or opens the most recent other agent in it.
func (s *AppState) ToggleAgentSplit() {
	if s.SplitPane.GetUntracked() == PaneAgentChat {
		s.CloseAgentSplit()
		return
	}
	id := s.recentOtherAgent("")
	if id == "" {
		s.NotifyInfo(locales.AgentSplitNoOther(s.Scope))
		return
	}
	s.OpenAgentSplit(id)
}

// ToggleReviewSplit shows the Review pane beside the main view in place of whatever the split showed, or closes it there (split.review). Review in the main view gives its place to the chat, and the split shows the diff unified, as it is narrower.
func (s *AppState) ToggleReviewSplit() bool {
	if s.SelectedWorkspaceID.GetUntracked() == "" {
		return false
	}
	s.ActiveNav.Set(NavWorkspace)
	if s.SplitPane.GetUntracked() == PaneDiff {
		s.SplitPane.Set("")
		return true
	}
	s.CloseSplit()
	if s.ActivePane.GetUntracked() == PaneDiff {
		s.ActivePane.Set(PaneChat)
	}
	s.DiffUnified.Set(true)
	s.SplitPane.Set(PaneDiff)
	return true
}

// CloseSplit closes whatever the split pane shows (split.close), and reports whether it showed anything.
func (s *AppState) CloseSplit() bool {
	switch s.SplitPane.GetUntracked() {
	case "":
		return false
	case PaneSideChat:
		s.CloseSideChat()
	case PaneAgentChat:
		s.CloseAgentSplit()
	default:
		s.SplitPane.Set("")
	}
	return true
}

// SplitOpen reports whether the split pane shows beside the main view now; compact windows keep a remembered split but do not show it (tracked).
func (s *AppState) SplitOpen() bool {
	return !s.CompactLayout.Get() && s.ActiveNav.Get() == NavWorkspace && s.SelectedWorkspaceID.Get() != "" && s.SplitPane.Get() != ""
}

// SwapAgentSplit exchanges the agents of the main view and the split. A split agent of another workspace takes the main view with its workspace, and the agent it replaced opens beside it there.
func (s *AppState) SwapAgentSplit() {
	splitID := s.SplitAgentID.GetUntracked()
	a := s.agentUntracked(splitID)
	if s.SplitPane.GetUntracked() != PaneAgentChat || !splitCandidate(a) {
		return
	}
	mainID := s.SelectedAgentID.GetUntracked()
	if a.WorkspaceID != s.SelectedWorkspaceID.GetUntracked() {
		s.CloseAgentSplit()
		s.OpenAgent(splitID)
		if mainID != "" {
			s.OpenAgentSplit(mainID)
		}
		return
	}
	if mainID == "" {
		s.CloseAgentSplit()
	} else {
		s.SplitAgentID.Set(mainID)
	}
	s.SelectAgent(splitID)
}

// OpenAgentSplitInMain moves the split agent into the main view, with its workspace, and closes the split.
func (s *AppState) OpenAgentSplitInMain() {
	id := s.SplitAgentID.GetUntracked()
	s.CloseAgentSplit()
	if id != "" {
		s.OpenAgent(id)
	}
}

// RecentAgentIDs are the agents shown in the main view, most recent first (untracked), which the command center lists as recent.
func (s *AppState) RecentAgentIDs() []string { return slices.Clone(s.recentAgents) }

// recentOtherAgent is the agent the split opens by default: of workspace wsID ("" for any), not the one on screen, the most recently shown in the main view, else the most recently updated.
func (s *AppState) recentOtherAgent(wsID string) string {
	sel := s.SelectedAgentID.GetUntracked()
	var candidates []protocol.AgentSnapshot
	for _, a := range s.Agents.GetUntracked() {
		if a.ID != sel && splitCandidate(&a) && (wsID == "" || a.WorkspaceID == wsID) {
			candidates = append(candidates, a)
		}
	}
	for _, id := range s.recentAgents {
		for _, a := range candidates {
			if a.ID == id {
				return id
			}
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	return slices.MaxFunc(candidates, func(a, b protocol.AgentSnapshot) int {
		return cmp.Compare(a.UpdatedAt.UnixNano(), b.UpdatedAt.UnixNano())
	}).ID
}

// presenceSplitAgent is the agent the split shows to the user, which counts as watched for notifications ("" for none; tracked).
func (s *AppState) presenceSplitAgent() string {
	if s.ActiveNav.Get() != NavWorkspace || !s.AgentSplitVisible() {
		return ""
	}
	return s.SplitAgentID.Get()
}

// --- Split composer ---

// SendSplitPrompt sends the split composer's draft and attachments to the split agent; the daemon queues it while the agent runs. A send that fails puts the message back into the split composer.
func (s *AppState) SendSplitPrompt(text string) { s.sendSplitPrompt(text, sendForeground) }

// SteerSplitPrompt steers the split agent's running turn with the split composer's draft, or sends it when the agent is idle.
func (s *AppState) SteerSplitPrompt(text string) {
	a := s.agentUntracked(s.SplitAgentID.GetUntracked())
	if a == nil || (a.Status != protocol.AgentStatusRunning && a.Status != protocol.AgentStatusInitializing) {
		s.SendSplitPrompt(text)
		return
	}
	s.sendSplitPrompt(text, sendSteer)
}

func (s *AppState) sendSplitPrompt(text string, how sendMode) {
	text = strings.TrimSpace(text)
	agentID := s.SplitAgentID.GetUntracked()
	if text == "" && len(s.SplitAttachments.GetUntracked()) == 0 || agentID == "" || s.SplitPane.GetUntracked() != PaneAgentChat {
		return
	}
	if s.Client() == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	if strings.HasPrefix(text, "/") && s.handleSplitSlashCommand(agentID, text) {
		s.SplitDraft.Set("")
		return
	}
	key := s.Chat.AgentDraftKey(agentID)
	attachments := append([]protocol.AgentAttachment(nil), s.SplitAttachments.GetUntracked()...)
	s.SplitDraft.Set("")
	s.SplitAttachments.Set(nil)
	if how == sendSteer && len(attachments) > 0 {
		// A steer joins the turn as text, so a prompt with attachments waits in the queue instead.
		s.NotifyInfo(locales.ComposerSteerQueued(s.Scope))
		how = sendForeground
	}
	fail := func(err error) {
		s.Scope.Post(func() {
			s.NotifyError(err.Error())
			s.Chat.RestoreDraft(key, text, attachments)
		})
	}
	go func() {
		if how == sendSteer {
			s.steerPrompt(agentID, text, fail)
			return
		}
		s.sendAgentMessage(agentID, text, attachments, newClientMessageID(), fail)
	}()
}

// handleSplitSlashCommand runs the client commands that act on the agent a composer belongs to against the split agent: /exit archives it and /fork forks it. The others reach the agent as text.
func (s *AppState) handleSplitSlashCommand(agentID, text string) bool {
	fields := strings.Fields(text)
	bare := len(fields) == 1 && len(s.SplitAttachments.GetUntracked()) == 0
	switch strings.ToLower(fields[0]) {
	case "/exit", "/quit", "/q":
		if !bare {
			return false
		}
		s.ArchiveAgent(agentID)
		return true
	case "/fork":
		s.ForkAgent(agentID, 0)
		return true
	}
	return false
}

// StopSplitAgent interrupts the split agent's running turn.
func (s *AppState) StopSplitAgent() {
	s.StopSideChat(s.SplitAgentID.GetUntracked())
}

// AttachSplitFile uploads a local file into the split agent's directory as an attachment of the split composer.
func (s *AppState) AttachSplitFile(absPath string) {
	if a := s.agentUntracked(s.SplitAgentID.GetUntracked()); a != nil {
		s.attachLocalFileTo(s.Chat.AgentDraftKey(a.ID), a.Cwd, absPath)
	}
}

// AttachSplitPasted attaches the files and images pasted into the split composer; pasted text goes into its editor.
func (s *AppState) AttachSplitPasted(p core.PasteEvent) {
	a := s.agentUntracked(s.SplitAgentID.GetUntracked())
	if a == nil {
		return
	}
	key := s.Chat.AgentDraftKey(a.ID)
	for _, f := range p.Files {
		if len(f.Data) > 0 {
			s.attachBytesTo(key, a.Cwd, pastedFileName(f), f.MIME, f.Data)
		}
	}
	for _, u := range p.URIs {
		if f, err := core.FileFromURL(u); err == nil && f.Path != "" {
			s.attachLocalFileTo(key, a.Cwd, f.Path)
		}
	}
}

// RemoveSplitAttachment detaches one attachment from the split composer.
func (s *AppState) RemoveSplitAttachment(att protocol.AgentAttachment) {
	key := AttachmentKey(att)
	s.SplitAttachments.Set(slices.DeleteFunc(slices.Clone(s.SplitAttachments.GetUntracked()), func(a protocol.AgentAttachment) bool { return AttachmentKey(a) == key }))
}

// CanOpenWorkspaceInSplit reports whether workspace wsID has an agent that can open in the split beside the one on screen (tracked).
func (s *AppState) CanOpenWorkspaceInSplit(wsID string) bool {
	sel := s.SelectedAgentID.Get()
	for _, a := range s.Agents.Get() {
		if a.WorkspaceID == wsID && a.ID != sel && splitCandidate(&a) {
			return true
		}
	}
	return false
}
