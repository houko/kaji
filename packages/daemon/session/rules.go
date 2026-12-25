//go:build !js

package session

import (
	"errors"
	"fmt"
	"html"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var ruleEnd = regexp.MustCompile(`(?i)</(\s*kaji-rule)`)

// ruleBlock is a task rule as the system prompt carries it: marked with its ID and version, so rules cannot run into each other. A closing tag in the rule's own text is escaped, so it cannot end the block early.
func ruleBlock(r protocol.AppliedRule) string {
	return fmt.Sprintf("<kaji-rule id=\"%s\" version=\"%d\">\n%s\n</kaji-rule>", html.EscapeString(r.ID), r.Version, ruleEnd.ReplaceAllString(r.Body, "&lt;/$1"))
}

// Brief is what sessionID was told at its start besides the task rules its snapshot lists: the rest of its system prompt, with the workspace's secrets masked, and the names of the MCP servers its turns get.
func (m *Manager) Brief(sessionID string) (protocol.SessionBrief, error) {
	snap, ok := m.Get(sessionID)
	if !ok {
		return protocol.SessionBrief{}, errors.New("session not found")
	}
	m.orch.mu.Lock()
	text := m.orch.launch[sessionID].SystemPrompt
	m.orch.mu.Unlock()
	for _, r := range snap.Rules {
		text = strings.Replace(text, ruleBlock(r), "", 1)
	}
	return protocol.SessionBrief{
		Instructions: m.redactorFor(snap.WorkspaceID).Redact(strings.TrimSpace(text)),
		McpServers:   slices.Sorted(maps.Keys(m.turnMcpServers(snap))),
	}, nil
}

// ProposeRule records a rule for the project's later sessions that sessionID offers. It has no effect of its own: the user reads it on a card and adopts or declines it.
func (m *Manager) ProposeRule(sessionID, text, reason string) (protocol.RuleProposal, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.RuleProposal{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	workspaceID := la.snap.WorkspaceID
	la.mu.Unlock()
	red := m.redactorFor(workspaceID)
	p := protocol.RuleProposal{ID: "rule-" + uuid.NewString()[:8], Text: red.Redact(strings.TrimSpace(text)), Reason: red.Redact(strings.TrimSpace(reason)), CreatedAt: time.Now().UTC()}
	switch {
	case p.Text == "" || p.Reason == "":
		return protocol.RuleProposal{}, errors.New("a rule needs its text and a reason")
	case utf8.RuneCountInString(p.Text) > protocol.MaxRuleProposalChars:
		return protocol.RuleProposal{}, fmt.Errorf("the rule is longer than %d characters; keep it to one thing to know", protocol.MaxRuleProposalChars)
	case utf8.RuneCountInString(p.Reason) > protocol.MaxRuleProposalReasonChars:
		return protocol.RuleProposal{}, fmt.Errorf("the reason is longer than %d characters", protocol.MaxRuleProposalReasonChars)
	}
	la.mu.Lock()
	switch {
	case slices.ContainsFunc(la.snap.Rules, func(r protocol.AppliedRule) bool { return strings.EqualFold(strings.TrimSpace(r.Body), p.Text) }):
		la.mu.Unlock()
		return protocol.RuleProposal{}, errors.New("this is a rule of yours already")
	case slices.ContainsFunc(la.ruleTexts, func(t string) bool { return strings.EqualFold(t, p.Text) }):
		la.mu.Unlock()
		return protocol.RuleProposal{}, errors.New("you proposed this rule already; go on with your task")
	case len(la.snap.RuleProposals) >= protocol.MaxRuleProposals:
		la.mu.Unlock()
		return protocol.RuleProposal{}, fmt.Errorf("%d proposed rules wait for the user already; go on with your task", len(la.snap.RuleProposals))
	}
	la.ruleTexts = append(la.ruleTexts, p.Text)
	// Snapshots handed out earlier share the slice, so it is replaced and never changed.
	la.snap.RuleProposals = append(slices.Clip(la.snap.RuleProposals), p)
	_, err := m.saveAndUnlock(la)
	return p, err
}

// ResolveRuleProposal takes a proposed rule off its session, once the user adopted or declined it. One that is gone already, as when two devices answer, is no error.
func (m *Manager) ResolveRuleProposal(sessionID, proposalID string) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	rest := slices.DeleteFunc(slices.Clone(la.snap.RuleProposals), func(p protocol.RuleProposal) bool { return p.ID == proposalID })
	if len(rest) == len(la.snap.RuleProposals) {
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	}
	la.snap.RuleProposals = rest
	return m.saveAndUnlock(la)
}

// saveAndUnlock stores la's snapshot, releases la.mu, which the caller holds, and tells the clients.
func (m *Manager) saveAndUnlock(la *liveSession) (protocol.SessionSnapshot, error) {
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}
