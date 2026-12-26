//go:build !js

package session

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// sideChatSeedPending is the handoffPendingLabel value of a side chat whose seed from its parent is still to be sent, so a restart rebuilds it from the parent; a later handoff of the side chat's own history (a provider switch) replaces it with the usual value.
const sideChatSeedPending = "side_chat"

// sideChatTitle names a new side chat after its question.
func sideChatTitle(prompt string) string {
	if strings.TrimSpace(prompt) == "" {
		return "Side chat"
	}
	return protocol.DeriveSessionTitle(prompt)
}

// CreateSideChat starts a side chat beside req.ParentSessionID without interrupting it: a new session in the parent's directory with its provider, model, thinking level and permission mode, held to reading unless req.AllowChanges is set, seeded with the newest part of its conversation (T3 Code useSideChat). The prompt, when given, is sent at once. A side chat that fails to start is removed, so no empty fork is left behind.
func (m *Manager) CreateSideChat(req protocol.SideChatCreateRequest) (protocol.SessionSnapshot, error) {
	parent, ok := m.Get(req.ParentSessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.ParentSessionID)
	}
	if parent.SideChatOf != "" {
		return protocol.SessionSnapshot{}, errors.New("a side chat cannot open side chats of its own")
	}
	if parent.Archived {
		return protocol.SessionSnapshot{}, errors.New("session is archived")
	}
	seed, err := m.sideChatSeed(parent)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	side, err := m.create(protocol.CreateSessionRequest{
		WorkspaceID: parent.WorkspaceID,
		Cwd:         parent.Cwd,
		Config: protocol.SessionConfig{
			Provider:        parent.Provider,
			Model:           parent.Model,
			Mode:            parent.Mode,
			ThinkingOption:  parent.ThinkingOption,
			Title:           sideChatTitle(req.Prompt),
			TitleSource:     protocol.TitleSourceAuto,
			ParentSessionID: parent.ID,
			ProviderOptions: parent.ProviderOptions,
			Rules:           parent.Rules,
		},
	}, parent.ID, !req.AllowChanges, false)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	la, ok := m.lookup(side.ID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", side.ID)
	}
	la.mu.Lock()
	m.setHandoffLocked(la, seed, sideChatSeedPending)
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		m.discardSideChat(side.ID)
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	if strings.TrimSpace(req.Prompt) == "" {
		return saved, nil
	}
	if _, err := m.SendMessage(protocol.SendSessionMessageRequest{SessionID: saved.ID, Text: req.Prompt, Attachments: req.Attachments}); err != nil {
		m.discardSideChat(saved.ID)
		return protocol.SessionSnapshot{}, err
	}
	saved, _ = m.Get(saved.ID)
	return saved, nil
}

// sideChatHeader frames a side chat's seed as T3 Code's makeSideChatContext does: the main session may still be working in the same directory, and the side chat answers questions instead of taking over its task.
func sideChatHeader(parent protocol.SessionSnapshot) string {
	lines := []string{"You are in a side chat beside the main conversation summarized below. Its session may still be working in the same directory. Answer the user's questions; do not continue or redo the main conversation's task."}
	if t := trimMetadata(parent.Title); t != "" {
		lines = append(lines, "Main session: "+t)
	}
	if c := trimMetadata(parent.Cwd); c != "" {
		lines = append(lines, "Directory: "+c)
	}
	lines = append(lines, fmt.Sprintf("Call the get_session_activity tool with sessionId %q to see the main conversation's live state.", parent.ID))
	return strings.Join(lines, "\n")
}

// sideChatSeed builds the context a side chat of parent starts with: the newest part of parent's conversation within protocol.SideChatContextMaxChars, with a marker naming the entries left out.
func (m *Manager) sideChatSeed(parent protocol.SessionSnapshot) (string, error) {
	rows, err := m.activeTimeline(parent.ID)
	if err != nil {
		return "", err
	}
	header := sideChatHeader(parent)
	seed := BuildContextHandoff(rows, ContextHandoffOptions{
		SessionID:    parent.ID,
		BudgetTokens: protocol.SideChatContextMaxChars / handoffCharsPerToken,
		Mode:         HandoffFull,
		Header:       header,
	})
	if seed == "" {
		seed = wrapChatHistory(header, "The main conversation has no messages yet.") + "\n\n"
	}
	return seed, nil
}

// restoreSideChatSeed rebuilds the seed of a side chat whose daemon restarted before its next turn ran, from its parent's conversation as it is now. The parent is read from the store, since NewManager may not have loaded it yet.
func (m *Manager) restoreSideChatSeed(la *liveSession) {
	parent, ok, err := m.store.GetSession(la.snap.SideChatOf)
	if err != nil {
		return
	}
	if !ok {
		m.setPendingHandoffLocked(la, "")
		return
	}
	seed, err := m.sideChatSeed(parent)
	if err != nil {
		return
	}
	m.setHandoffLocked(la, seed, sideChatSeedPending)
}

// sideChatsOf returns the side chats beside parentID, archived ones included.
func (m *Manager) sideChatsOf(parentID string) []protocol.SessionSnapshot {
	if parentID == "" {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []protocol.SessionSnapshot
	for _, la := range m.sessions {
		la.mu.Lock()
		s := la.snap
		la.mu.Unlock()
		if s.SideChatOf == parentID {
			out = append(out, s)
		}
	}
	return out
}

// archiveSideChats moves parent's side chats into or out of the archive with it.
func (m *Manager) archiveSideChats(parent protocol.SessionSnapshot) {
	for _, sc := range m.sideChatsOf(parent.ID) {
		if sc.Archived == parent.Archived {
			continue
		}
		if _, err := m.Archive(sc.ID, parent.Archived); err != nil {
			log.Printf("session %s: archive side chat %s: %v", parent.ID, sc.ID, err)
		}
	}
}

// deleteSideChats deletes the side chats beside parentID, before the parent itself goes.
func (m *Manager) deleteSideChats(parentID string) {
	for _, sc := range m.sideChatsOf(parentID) {
		m.discardSideChat(sc.ID)
	}
}

func (m *Manager) discardSideChat(id string) {
	if err := m.Delete(id); err != nil {
		log.Printf("session %s: delete side chat: %v", id, err)
	}
}
