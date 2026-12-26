package state

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Session split (Alma split panes): a second session's chat beside the selected one, with its own composer draft, attachments, queue and approvals, so an implementer and its reviewer, or two arena lanes, can be watched and steered side by side. A workspace has at most one split, remembered with its layout; compact windows show none.

// The chats a composer can belong to, for FocusedChatPane.
const (
	ChatPaneMain  = "main"
	ChatPaneSplit = "split"
)

// recentSessionsMax bounds the sessions the split toggle remembers.
const recentSessionsMax = 20

// SessionSplitDrag is what a sidebar row carries while it is dragged towards the chat's right edge to open in the split.
type SessionSplitDrag struct {
	WorkspaceID string
	SessionID   string
}

func (s *AppState) initSessionSplit(cx *core.Scope) {
	// The sessions shown in the main view, most recent first. A session the main view takes from the split leaves its place to the session it replaced, as a swap.
	cx.Effect(func() {
		sel := s.SelectedSessionID.Get()
		cx.Untrack(func() {
			prev := s.lastSelected
			s.lastSelected = sel
			if sel != "" {
				if idx := slices.Index(s.recentSessions, sel); idx >= 0 {
					copy(s.recentSessions[1:idx+1], s.recentSessions[:idx])
					s.recentSessions[0] = sel
				} else {
					if len(s.recentSessions) < recentSessionsMax {
						s.recentSessions = append(s.recentSessions, "")
					}
					copy(s.recentSessions[1:], s.recentSessions[:len(s.recentSessions)-1])
					s.recentSessions[0] = sel
				}
			}
			if sel == "" || s.SplitPane.GetUntracked() != PaneSessionChat || s.SplitSessionID.GetUntracked() != sel {
				return
			}
			if prev != sel && splitCandidate(s.sessionUntracked(prev)) {
				s.SplitSessionID.Set(prev)
				s.LoadTimeline(prev)
				return
			}
			s.CloseSessionSplit()
		})
	})
	// A session archived or gone while it is in the split leaves nothing to show. An empty list is a host still connecting, not a deletion.
	cx.Effect(func() {
		if s.SplitPane.Get() != PaneSessionChat {
			return
		}
		id := s.SplitSessionID.Get()
		sessions := s.Sessions.Get()
		cx.Untrack(func() {
			for _, a := range sessions {
				if a.ID == id {
					if !splitCandidate(&a) {
						s.CloseSessionSplit()
					}
					return
				}
			}
			if id == "" || len(sessions) > 0 {
				s.CloseSessionSplit()
			}
		})
	})
}

// splitCandidate reports whether a session can show in the split: any session of the host but side chats, which open in their own pane, and archived ones.
func splitCandidate(a *protocol.SessionSnapshot) bool {
	return a != nil && a.SideChatOf == "" && !a.Archived
}

// SplitSession returns the session the split pane shows, or nil (tracked).
func (s *AppState) SplitSession() *protocol.SessionSnapshot {
	if s.SplitPane.Get() != PaneSessionChat {
		return nil
	}
	return s.Session(s.SplitSessionID.Get())
}

// Session returns session id, or nil (tracked).
func (s *AppState) Session(id string) *protocol.SessionSnapshot {
	if id == "" {
		return nil
	}
	list := s.Sessions.Get()
	if idx := s.sessionIdx.findSession(list, id); idx >= 0 {
		cp := list[idx]
		return &cp
	}
	return nil
}

// SessionSplitVisible reports whether a session shows in the split pane now; compact windows keep a remembered split but do not show it (tracked).
func (s *AppState) SessionSplitVisible() bool {
	return !s.CompactLayout.Get() && s.SplitPane.Get() == PaneSessionChat && s.SplitSessionID.Get() != ""
}

// CanOpenSessionSplit reports whether sessionID can open in the split beside the session on screen (tracked).
func (s *AppState) CanOpenSessionSplit(sessionID string) bool {
	return sessionID != "" && sessionID != s.SelectedSessionID.Get() && splitCandidate(s.Session(sessionID))
}

// OpenSessionSplit shows sessionID in the split pane beside the selected session, replacing a side chat there. A compact window has no split, so it opens the session instead.
func (s *AppState) OpenSessionSplit(sessionID string) {
	a := s.sessionUntracked(sessionID)
	if !splitCandidate(a) {
		return
	}
	if s.CompactLayout.GetUntracked() || s.SelectedWorkspaceID.GetUntracked() == "" {
		s.OpenSession(sessionID)
		return
	}
	if sessionID == s.SelectedSessionID.GetUntracked() {
		return
	}
	if s.SplitPane.GetUntracked() == PaneSideChat {
		s.CloseSideChat()
	}
	s.ActiveNav.Set(NavWorkspace)
	s.SplitSessionID.Set(sessionID)
	s.SplitPane.Set(PaneSessionChat)
	s.LoadTimeline(sessionID)
}

// OpenWorkspaceInSplit shows workspace wsID's most recent session in the split, other than the one on screen, as dropping its sidebar row on the chat's edge does.
func (s *AppState) OpenWorkspaceInSplit(wsID string) {
	id := s.recentOtherSession(wsID)
	if id == "" {
		s.NotifyInfo(locales.SessionSplitNoOther(s.Scope))
		return
	}
	s.OpenSessionSplit(id)
}

// DropInSplit opens what a sidebar row carried onto the chat's edge.
func (s *AppState) DropInSplit(d SessionSplitDrag) {
	if d.SessionID != "" {
		s.OpenSessionSplit(d.SessionID)
		return
	}
	s.OpenWorkspaceInSplit(d.WorkspaceID)
}

// CloseSessionSplit closes the split pane when it shows a session (Alma "Ungroup").
func (s *AppState) CloseSessionSplit() {
	if s.SplitPane.GetUntracked() == PaneSessionChat {
		s.SplitPane.Set("")
	}
	s.SplitSessionID.Set("")
	s.FocusedChatPane.Set(ChatPaneMain)
}

// ToggleSessionSplit closes the session split, or opens the most recent other session in it.
func (s *AppState) ToggleSessionSplit() {
	if s.SplitPane.GetUntracked() == PaneSessionChat {
		s.CloseSessionSplit()
		return
	}
	id := s.recentOtherSession("")
	if id == "" {
		s.NotifyInfo(locales.SessionSplitNoOther(s.Scope))
		return
	}
	s.OpenSessionSplit(id)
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
	case PaneSessionChat:
		s.CloseSessionSplit()
	default:
		s.SplitPane.Set("")
	}
	return true
}

// SplitOpen reports whether the split pane shows beside the main view now; compact windows keep a remembered split but do not show it (tracked).
func (s *AppState) SplitOpen() bool {
	return !s.CompactLayout.Get() && s.ActiveNav.Get() == NavWorkspace && s.SelectedWorkspaceID.Get() != "" && s.SplitPane.Get() != ""
}

// SwapSessionSplit exchanges the sessions of the main view and the split. A split session of another workspace takes the main view with its workspace, and the session it replaced opens beside it there.
func (s *AppState) SwapSessionSplit() {
	splitID := s.SplitSessionID.GetUntracked()
	a := s.sessionUntracked(splitID)
	if s.SplitPane.GetUntracked() != PaneSessionChat || !splitCandidate(a) {
		return
	}
	mainID := s.SelectedSessionID.GetUntracked()
	if a.WorkspaceID != s.SelectedWorkspaceID.GetUntracked() {
		s.CloseSessionSplit()
		s.OpenSession(splitID)
		if mainID != "" {
			s.OpenSessionSplit(mainID)
		}
		return
	}
	if mainID == "" {
		s.CloseSessionSplit()
	} else {
		s.SplitSessionID.Set(mainID)
	}
	s.SelectSession(splitID)
}

// OpenSessionSplitInMain moves the split session into the main view, with its workspace, and closes the split.
func (s *AppState) OpenSessionSplitInMain() {
	id := s.SplitSessionID.GetUntracked()
	s.CloseSessionSplit()
	if id != "" {
		s.OpenSession(id)
	}
}

// RecentSessionIDs are the sessions shown in the main view, most recent first (untracked), which the command center lists as recent.
func (s *AppState) RecentSessionIDs() []string { return slices.Clone(s.recentSessions) }

// recentOtherSession is the session the split opens by default: of workspace wsID ("" for any), not the one on screen, the most recently shown in the main view, else the most recently updated.
func (s *AppState) recentOtherSession(wsID string) string {
	sel := s.SelectedSessionID.GetUntracked()
	var candidates []protocol.SessionSnapshot
	for _, a := range s.Sessions.GetUntracked() {
		if a.ID != sel && splitCandidate(&a) && (wsID == "" || a.WorkspaceID == wsID) {
			candidates = append(candidates, a)
		}
	}
	for _, id := range s.recentSessions {
		for _, a := range candidates {
			if a.ID == id {
				return id
			}
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	return slices.MaxFunc(candidates, func(a, b protocol.SessionSnapshot) int {
		return cmp.Compare(a.UpdatedAt.UnixNano(), b.UpdatedAt.UnixNano())
	}).ID
}

// presenceSplitSession is the session the split shows to the user, which counts as watched for notifications ("" for none; tracked).
func (s *AppState) presenceSplitSession() string {
	if s.ActiveNav.Get() != NavWorkspace || !s.SessionSplitVisible() {
		return ""
	}
	return s.SplitSessionID.Get()
}

// --- Split composer ---

// SendSplitPrompt sends the split composer's draft and attachments to the split session; the daemon queues it while the session runs. A send that fails puts the message back into the split composer.
func (s *AppState) SendSplitPrompt(text string) { s.sendSplitPrompt(text, sendForeground) }

// SteerSplitPrompt steers the split session's running turn with the split composer's draft, or sends it when the session is idle.
func (s *AppState) SteerSplitPrompt(text string) {
	a := s.sessionUntracked(s.SplitSessionID.GetUntracked())
	if a == nil || (a.Status != protocol.SessionStatusRunning && a.Status != protocol.SessionStatusInitializing) {
		s.SendSplitPrompt(text)
		return
	}
	s.sendSplitPrompt(text, sendSteer)
}

func (s *AppState) sendSplitPrompt(text string, how sendMode) {
	text = strings.TrimSpace(text)
	sessionID := s.SplitSessionID.GetUntracked()
	if text == "" && len(s.SplitAttachments.GetUntracked()) == 0 || sessionID == "" || s.SplitPane.GetUntracked() != PaneSessionChat {
		return
	}
	if s.Client() == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	if s.sendEdit(s.Chat.SessionDraftKey(sessionID), sessionID, text, s.SplitAttachments.GetUntracked()) {
		return
	}
	if strings.HasPrefix(text, "/") {
		// Clear first: a command that does not run puts its text back.
		draft := s.SplitDraft.GetUntracked()
		s.SplitDraft.Set("")
		if s.handleSplitSlashCommand(sessionID, text) {
			return
		}
		s.SplitDraft.Set(draft)
	}
	key := s.Chat.SessionDraftKey(sessionID)
	if s.Chat.waitsForUpload(key) {
		return
	}
	attachments := append([]protocol.SessionAttachment(nil), s.SplitAttachments.GetUntracked()...)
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
	messageID := newClientMessageID()
	go func() {
		if how == sendSteer {
			s.steerPrompt(sessionID, text, messageID, fail)
			return
		}
		s.sendSessionMessage(sessionID, text, attachments, messageID, fail)
	}()
}

// handleSplitSlashCommand runs the client commands that act on the session a composer belongs to against the split session: /exit archives it, /fork forks it and /loop repeats a prompt in it. The others reach the session as text.
func (s *AppState) handleSplitSlashCommand(sessionID, text string) bool {
	fields := strings.Fields(text)
	bare := len(fields) == 1 && len(s.SplitAttachments.GetUntracked()) == 0
	switch strings.ToLower(fields[0]) {
	case "/exit", "/quit", "/q":
		if !bare {
			return false
		}
		s.ArchiveSession(sessionID)
		return true
	case "/fork":
		s.ForkSession(sessionID, 0)
		return true
	case "/loop":
		return s.handleLoopCommand(sessionID, text, strings.TrimSpace(strings.TrimPrefix(text, fields[0])), len(s.SplitAttachments.GetUntracked()), func() { s.SplitDraft.Set(text) })
	}
	return false
}

// StopSplitSession interrupts the split session's running turn.
func (s *AppState) StopSplitSession() {
	s.StopSideChat(s.SplitSessionID.GetUntracked())
}

// AttachSplitFile uploads a local file into the split session's directory as an attachment of the split composer.
func (s *AppState) AttachSplitFile(absPath string) {
	if a := s.sessionUntracked(s.SplitSessionID.GetUntracked()); a != nil {
		s.attachLocalFileTo(s.Chat.SessionDraftKey(a.ID), a.Cwd, absPath)
	}
}

// AttachSplitPasted attaches the files and images pasted into the split composer; pasted text goes into its editor.
func (s *AppState) AttachSplitPasted(p core.PasteEvent) {
	a := s.sessionUntracked(s.SplitSessionID.GetUntracked())
	if a == nil {
		return
	}
	key := s.Chat.SessionDraftKey(a.ID)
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
func (s *AppState) RemoveSplitAttachment(att protocol.SessionAttachment) {
	key := AttachmentKey(att)
	s.SplitAttachments.Set(slices.DeleteFunc(slices.Clone(s.SplitAttachments.GetUntracked()), func(a protocol.SessionAttachment) bool { return AttachmentKey(a) == key }))
}

// CanOpenWorkspaceInSplit reports whether workspace wsID has a session that can open in the split beside the one on screen (tracked).
func (s *AppState) CanOpenWorkspaceInSplit(wsID string) bool {
	sel := s.SelectedSessionID.Get()
	for _, a := range s.Sessions.Get() {
		if a.WorkspaceID == wsID && a.ID != sel && splitCandidate(&a) {
			return true
		}
	}
	return false
}
