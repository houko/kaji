//go:build !js

package agent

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
	return protocol.DeriveAgentTitle(prompt)
}

// CreateSideChat starts a side chat beside req.ParentAgentID without interrupting it: a new agent in the parent's directory with its provider, model, thinking level and permission mode, seeded with the newest part of its conversation (T3 Code useSideChat). The prompt, when given, is sent at once. A side chat that fails to start is removed, so no empty fork is left behind.
func (m *Manager) CreateSideChat(req protocol.SideChatCreateRequest) (protocol.AgentSnapshot, error) {
	parent, ok := m.Get(req.ParentAgentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.ParentAgentID)
	}
	if parent.SideChatOf != "" {
		return protocol.AgentSnapshot{}, errors.New("a side chat cannot open side chats of its own")
	}
	if parent.Archived {
		return protocol.AgentSnapshot{}, errors.New("agent is archived")
	}
	seed, err := m.sideChatSeed(parent)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	side, err := m.create(protocol.CreateAgentRequest{
		WorkspaceID: parent.WorkspaceID,
		Cwd:         parent.Cwd,
		Config: protocol.AgentConfig{
			Provider:        parent.Provider,
			Model:           parent.Model,
			Mode:            parent.Mode,
			ThinkingOption:  parent.ThinkingOption,
			Title:           sideChatTitle(req.Prompt),
			TitleSource:     protocol.TitleSourceAuto,
			ParentAgentID:   parent.ID,
			ProviderOptions: parent.ProviderOptions,
			Rules:           parent.Rules,
		},
	}, parent.ID)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	la, ok := m.lookup(side.ID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", side.ID)
	}
	la.mu.Lock()
	m.setHandoffLocked(la, seed, sideChatSeedPending)
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		m.discardSideChat(side.ID)
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	if strings.TrimSpace(req.Prompt) == "" {
		return saved, nil
	}
	if _, err := m.SendMessage(protocol.SendAgentMessageRequest{AgentID: saved.ID, Text: req.Prompt, Attachments: req.Attachments}); err != nil {
		m.discardSideChat(saved.ID)
		return protocol.AgentSnapshot{}, err
	}
	saved, _ = m.Get(saved.ID)
	return saved, nil
}

// sideChatHeader frames a side chat's seed as T3 Code's makeSideChatContext does: the main agent may still be working in the same directory, and the side chat answers questions instead of taking over its task.
func sideChatHeader(parent protocol.AgentSnapshot) string {
	lines := []string{"You are in a side chat beside the main conversation summarized below. Its agent may still be working in the same directory. Answer the user's questions; do not continue or redo the main conversation's task."}
	if t := trimMetadata(parent.Title); t != "" {
		lines = append(lines, "Main agent: "+t)
	}
	if c := trimMetadata(parent.Cwd); c != "" {
		lines = append(lines, "Directory: "+c)
	}
	lines = append(lines, fmt.Sprintf("Call the get_agent_activity tool with agentId %q to see the main conversation's live state.", parent.ID))
	return strings.Join(lines, "\n")
}

// sideChatSeed builds the context a side chat of parent starts with: the newest part of parent's conversation within protocol.SideChatContextMaxChars, with a marker naming the entries left out.
func (m *Manager) sideChatSeed(parent protocol.AgentSnapshot) (string, error) {
	rows, err := m.activeTimeline(parent.ID)
	if err != nil {
		return "", err
	}
	header := sideChatHeader(parent)
	seed := BuildContextHandoff(rows, ContextHandoffOptions{
		AgentID:      parent.ID,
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
func (m *Manager) restoreSideChatSeed(la *liveAgent) {
	parent, ok, err := m.store.GetAgent(la.snap.SideChatOf)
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
func (m *Manager) sideChatsOf(parentID string) []protocol.AgentSnapshot {
	if parentID == "" {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []protocol.AgentSnapshot
	for _, la := range m.agents {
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
func (m *Manager) archiveSideChats(parent protocol.AgentSnapshot) {
	for _, sc := range m.sideChatsOf(parent.ID) {
		if sc.Archived == parent.Archived {
			continue
		}
		if _, err := m.Archive(sc.ID, parent.Archived); err != nil {
			log.Printf("agent %s: archive side chat %s: %v", parent.ID, sc.ID, err)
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
		log.Printf("agent %s: delete side chat: %v", id, err)
	}
}
