//go:build !js

package session

import (
	"cmp"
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

// addStoredRules puts the rules this host keeps for req's project before those the request carries. The request may carry rules the host does not have, as from an app that keeps them itself or from the caller; of a rule that both have, the newer version counts, also when it is switched off or deleted.
func (m *Manager) addStoredRules(req *protocol.CreateSessionRequest) error {
	stored, err := m.store.ListRules()
	if err != nil || len(stored) == 0 {
		return err
	}
	project := ""
	if req.WorkspaceID != "" {
		ws, _, err := m.store.GetWorkspace(req.WorkspaceID)
		if err != nil {
			return err
		}
		project = ws.ProjectID
	}
	var rules []protocol.AppliedRule
	kept := map[string]protocol.StoredRule{}
	for _, r := range stored {
		kept[r.ID] = r
		if r.Applies(project) && !slices.ContainsFunc(req.Config.Rules, func(o protocol.AppliedRule) bool { return o.ID == r.ID && o.Version > r.Version }) {
			rules = append(rules, r.Applied())
		}
	}
	for _, r := range req.Config.Rules {
		if own, ok := kept[r.ID]; ok && own.Version >= r.Version {
			continue
		}
		if !slices.ContainsFunc(rules, func(o protocol.AppliedRule) bool { return ruleKey(o.Body) == ruleKey(r.Body) }) {
			rules = append(rules, r)
		}
	}
	req.Config.Rules = rules
	return nil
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
	snap := la.snap
	la.mu.Unlock()
	red := m.redactorFor(snap.WorkspaceID)
	p := protocol.RuleProposal{ID: "rule-" + uuid.NewString()[:8], Text: red.Redact(strings.TrimSpace(text)), Reason: red.Redact(strings.TrimSpace(reason)), CreatedAt: time.Now().UTC()}
	switch {
	case p.Text == "" || p.Reason == "":
		return protocol.RuleProposal{}, errors.New("a rule needs its text and a reason")
	case utf8.RuneCountInString(p.Text) > protocol.MaxRuleProposalChars:
		return protocol.RuleProposal{}, fmt.Errorf("the rule is longer than %d characters; keep it to one thing to know", protocol.MaxRuleProposalChars)
	case utf8.RuneCountInString(p.Reason) > protocol.MaxRuleProposalReasonChars:
		return protocol.RuleProposal{}, fmt.Errorf("the reason is longer than %d characters", protocol.MaxRuleProposalReasonChars)
	}
	key, scope := ruleKey(p.Text), m.ruleScope(snap)
	if settled, err := m.store.RuleSettled(scope, key); err != nil {
		return protocol.RuleProposal{}, err
	} else if settled {
		return protocol.RuleProposal{}, errors.New("the user decided about this rule before; go on with your task")
	}
	for _, a := range m.List("", true) {
		if slices.ContainsFunc(a.RuleProposals, func(o protocol.RuleProposal) bool { return ruleKey(o.Text) == key }) && m.ruleScope(a) == scope {
			return protocol.RuleProposal{}, errors.New("this rule waits for the user already; go on with your task")
		}
	}
	stored, err := m.store.ListRules()
	if err != nil {
		return protocol.RuleProposal{}, err
	}
	if slices.ContainsFunc(stored, func(r protocol.StoredRule) bool {
		return !r.Deleted && ruleKey(r.Body) == key && (r.Scope != protocol.RuleScopeProject || r.ProjectID == scope)
	}) {
		return protocol.RuleProposal{}, errors.New("the user has this rule already; go on with your task")
	}
	la.mu.Lock()
	switch {
	case slices.ContainsFunc(la.snap.Rules, func(r protocol.AppliedRule) bool { return ruleKey(r.Body) == key }):
		la.mu.Unlock()
		return protocol.RuleProposal{}, errors.New("this is a rule of yours already")
	case len(la.snap.RuleProposals) >= protocol.MaxRuleProposals:
		la.mu.Unlock()
		return protocol.RuleProposal{}, fmt.Errorf("%d proposed rules wait for the user already; go on with your task", len(la.snap.RuleProposals))
	}
	// Snapshots handed out earlier share the slice, so it is replaced and never changed.
	la.snap.RuleProposals = append(slices.Clip(la.snap.RuleProposals), p)
	_, err := m.saveAndUnlock(la)
	return p, err
}

// ruleKey is what two wordings of a rule have in common that differ only in case and spacing.
func ruleKey(text string) string { return strings.ToLower(strings.Join(strings.Fields(text), " ")) }

// ruleScope is what a rule that a proposes belongs to: its project, or its workspace or the session itself for work without one.
func (m *Manager) ruleScope(a protocol.SessionSnapshot) string {
	if a.ProjectID != "" {
		return a.ProjectID
	}
	if ws, ok, err := m.store.GetWorkspace(a.WorkspaceID); err == nil && ok && ws.ProjectID != "" {
		return ws.ProjectID
	}
	return cmp.Or(a.WorkspaceID, a.ID)
}

// ResolveRuleProposal takes a proposed rule off its session, once the user adopted or declined it, and remembers it with the project, so that no session offers it again. One that is gone already, as when two devices answer, is no error.
func (m *Manager) ResolveRuleProposal(sessionID, proposalID string) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	snap := la.snap
	la.mu.Unlock()
	is := func(p protocol.RuleProposal) bool { return p.ID == proposalID }
	i := slices.IndexFunc(snap.RuleProposals, is)
	if i < 0 {
		return snap, nil
	}
	if err := m.store.SettleRule(m.ruleScope(snap), ruleKey(snap.RuleProposals[i].Text)); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	la.mu.Lock()
	la.snap.RuleProposals = slices.DeleteFunc(slices.Clone(la.snap.RuleProposals), is)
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
