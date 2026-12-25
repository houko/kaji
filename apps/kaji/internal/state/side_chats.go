package state

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Side chats (T3 Code side chats): a quick question about an agent's work, asked in a separate agent beside it so the agent keeps working and its history stays clean. They stay out of the agent tabs and the subagent track, open in the side pane, are listed under their parent above the composer, and bring their answer back with Add to chat.

// sideChatRequestTimeout bounds creating a side chat, which reads the parent's whole timeline and may send the first prompt.
const sideChatRequestTimeout = 30 * time.Second

// SideChatsOf lists the side chats beside parentID that are not archived, oldest first (tracked).
func (s *AppState) SideChatsOf(parentID string) []protocol.AgentSnapshot {
	if parentID == "" {
		return nil
	}
	var out []protocol.AgentSnapshot
	for _, a := range s.Agents.Get() {
		if a.SideChatOf == parentID && !a.Archived {
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.AgentSnapshot) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

// SideChat returns the side chat the side pane shows, or nil (tracked).
func (s *AppState) SideChat() *protocol.AgentSnapshot {
	id := s.SideChatID.Get()
	if id == "" {
		return nil
	}
	for _, a := range s.Agents.Get() {
		if a.ID == id {
			return &a
		}
	}
	return nil
}

// sideChatParent is the agent a side chat started from the composer on screen goes beside: the selected agent, or the parent of a side chat opened in the main view.
func (s *AppState) sideChatParent() string {
	id := s.SelectedAgentID.GetUntracked()
	if a := s.agentUntracked(id); a != nil && a.SideChatOf != "" {
		return a.SideChatOf
	}
	return id
}

func (s *AppState) agentUntracked(id string) *protocol.AgentSnapshot {
	if id == "" {
		return nil
	}
	list := s.Agents.GetUntracked()
	if idx := s.agentIdx.findAgent(list, id); idx >= 0 {
		cp := list[idx]
		return &cp
	}
	return nil
}

// AskInSideChat starts a side chat beside the selected agent with the composer's draft as its question, or an empty one to type into when the draft is empty.
func (s *AppState) AskInSideChat() {
	parent := s.sideChatParent()
	if parent == "" {
		s.NotifyError(locales.SideChatNeedsAgent(s.Scope))
		return
	}
	text := strings.TrimSpace(s.ComposerDraft.GetUntracked())
	var attachments []protocol.AgentAttachment
	if text != "" {
		attachments = append(attachments, s.PendingAttachments.GetUntracked()...)
		s.ComposerDraft.Set("")
		s.PendingAttachments.Set(nil)
	}
	s.StartSideChat(parent, text, attachments)
}

// StartSideChat creates a side chat beside parentID, sending prompt when it is not empty, and opens it in the side pane. A question that fails to start goes back into the parent's composer as a /side command, ready to send again.
func (s *AppState) StartSideChat(parentID, prompt string, attachments []protocol.AgentAttachment) {
	prompt = strings.TrimSpace(prompt)
	restore := func(err error) {
		s.NotifyError(err.Error())
		if prompt != "" || len(attachments) > 0 {
			s.Chat.RestoreDraft(s.Chat.AgentDraftKey(parentID), strings.TrimSpace("/side "+prompt), attachments)
		}
	}
	cl := s.Client()
	if cl == nil {
		restore(errors.New("Not connected to a daemon"))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sideChatRequestTimeout)
		defer cancel()
		side, err := cl.CreateSideChat(ctx, protocol.SideChatCreateRequest{ParentAgentID: parentID, Prompt: prompt, Attachments: attachments})
		s.Scope.Post(func() {
			if err != nil {
				restore(err)
				return
			}
			s.upsertAgent(side)
			s.OpenSideChat(side.ID)
		})
	}()
}

// OpenSideChat shows side chat id in the side pane: beside the conversation on wide windows, in a sheet on compact ones.
func (s *AppState) OpenSideChat(id string) {
	if id == "" {
		return
	}
	s.SideChatID.Set(id)
	if s.ActivePane.GetUntracked() == PaneSideChat {
		s.ActivePane.Set(PaneChat)
	}
	s.SplitPane.Set(PaneSideChat)
	s.LoadTimeline(id)
}

// CloseSideChat closes the side pane. A side chat that never got a message is deleted as it closes, as T3 Code deletes an unused side chat; the others stay listed under their parent.
func (s *AppState) CloseSideChat() {
	id := s.SideChatID.GetUntracked()
	s.releaseSideChatPane(id)
	if side := s.agentUntracked(id); side != nil && side.SideChatOf != "" && s.sideChatUnused(*side) {
		s.deleteSideChat(id)
	}
}

// releaseSideChatPane closes the side pane when it shows id, which was archived or deleted.
func (s *AppState) releaseSideChatPane(id string) {
	if id == "" || s.SideChatID.GetUntracked() != id {
		return
	}
	s.SideChatID.Set("")
	if s.SplitPane.GetUntracked() == PaneSideChat {
		s.SplitPane.Set("")
	}
	if s.ActivePane.GetUntracked() == PaneSideChat {
		s.ActivePane.Set(PaneChat)
	}
}

// sideChatUnused reports whether a side chat never got a message: nothing sent, queued or running, and no user row in what the session holds of its timeline.
func (s *AppState) sideChatUnused(a protocol.AgentSnapshot) bool {
	if a.LastUserText != "" || len(a.QueuedMessages) > 0 || a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing {
		return false
	}
	for _, r := range s.TimelineSignal(a.ID).GetUntracked() {
		if r.Item.Type == protocol.TimelineUserMessage {
			return false
		}
	}
	return true
}

func (s *AppState) deleteSideChat(id string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteAgent(ctx, id)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.removeAgent(id)
		})
	}()
}

// SendSideChatPrompt sends a follow-up to side chat id; restore gets the text back when it does not arrive.
func (s *AppState) SendSideChatPrompt(id, text string, restore func(string)) {
	text = strings.TrimSpace(text)
	if id == "" || text == "" {
		return
	}
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		restore(text)
		return
	}
	req := protocol.SendAgentMessageRequest{AgentID: id, Text: text, ClientMessageID: newClientMessageID()}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ag, err := cl.SendMessage(ctx, req)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				restore(text)
				return
			}
			s.upsertAgent(ag)
		})
	}()
}

// StopSideChat interrupts side chat id's running turn.
func (s *AppState) StopSideChat(id string) {
	cl := s.Client()
	if cl == nil || id == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = cl.AbortAgent(ctx, id)
	}()
}

// SideChatAnswer is the side chat's latest finished assistant reply in rows, or "".
func SideChatAnswer(rows []protocol.TimelineRow) string {
	for i := len(rows) - 1; i >= 0; i-- {
		item := rows[i].Item
		if item.Type == protocol.TimelineAssistantMessage && !item.Streaming && strings.TrimSpace(item.Text) != "" {
			return item.Text
		}
	}
	return ""
}

// AddSideChatToChat brings side chat id's latest answer into its parent's composer as a quoted chip (T3 Code "Add to chat") and shows the parent, so the next prompt carries it.
func (s *AppState) AddSideChatToChat(id string) {
	side := s.agentUntracked(id)
	if side == nil || side.SideChatOf == "" {
		return
	}
	answer, clipped := protocol.ClipResponseQuote(SideChatAnswer(s.TimelineSignal(id).GetUntracked()))
	if answer == "" {
		s.NotifyError(locales.SideChatNoAnswer(s.Scope))
		return
	}
	att := protocol.AgentAttachment{Type: protocol.AttachmentSideChatResult, Name: side.Title, Path: side.ID, MimeType: "application/kaji-side-chat-result", Data: answer}
	if s.SelectedAgentID.GetUntracked() != side.SideChatOf {
		s.SelectAgent(side.SideChatOf)
	}
	key := s.Chat.AgentDraftKey(side.SideChatOf)
	for _, a := range s.Chat.Draft(key).Attachments {
		if AttachmentKey(a) == AttachmentKey(att) {
			return
		}
	}
	s.Chat.appendAttachment(key, att)
	if clipped {
		s.NotifyInfo(locales.ComposerQuoteClipped(s.Scope, strconv.Itoa(protocol.ResponseQuoteMaxChars)))
	}
}

// OpenSideChatInMain shows side chat id in the main conversation, where its questions and approvals can be answered in full.
func (s *AppState) OpenSideChatInMain(id string) {
	s.releaseSideChatPane(id)
	s.SelectAgent(id)
}
