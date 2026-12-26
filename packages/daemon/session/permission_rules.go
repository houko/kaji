//go:build !js

package session

import (
	"fmt"
	"log"
	"slices"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/session/autoreview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// permissionGrant is what an earlier "allow always" of the user says about a request.
type permissionGrant int

const (
	notGranted permissionGrant = iota
	// toolGranted covers every use of the tool, commandGranted this shell command.
	toolGranted
	commandGranted
)

// grantOf looks a request up in the session's rules. A script needs a rule for everything it runs.
func grantOf(rules []protocol.PermissionRule, req protocol.SessionPermissionRequest, cwd string) permissionGrant {
	if len(rules) == 0 {
		return notGranted
	}
	hasCmdRule := false
	hasToolRule := false
	for i := range rules {
		r := &rules[i]
		if r.Command != "" {
			hasCmdRule = true
		} else if r.Tool == req.ToolName && !r.Exact {
			hasToolRule = true
		}
	}
	if hasCmdRule {
		if need := autoreview.CommandRules(req, cwd); len(need) > 0 {
			allMatched := true
			for i := range need {
				if !hasPermissionRule(rules, need[i]) {
					allMatched = false
					break
				}
			}
			if allMatched {
				return commandGranted
			}
		}
	}
	if hasToolRule {
		return toolGranted
	}
	return notGranted
}

func hasPermissionRule(rules []protocol.PermissionRule, want protocol.PermissionRule) bool {
	for i := range rules {
		r := &rules[i]
		if r.Tool == want.Tool && r.Command == want.Command && r.Exact == want.Exact {
			return true
		}
	}
	return false
}

// addPermissionRules keeps what the user allowed with an "allow always" answer to req and returns the decision for the agent. An agent only hears "always" when its whole tool is allowed: one that remembered more than this command would stop asking about the others.
func (m *Manager) addPermissionRules(la *liveSession, req protocol.SessionPermissionRequest, scope string) protocol.PermissionDecision {
	add, decision := []protocol.PermissionRule{{Tool: req.ToolName}}, protocol.PermissionAllowAlways
	if scope == protocol.PermissionScopeCommand && len(req.AlwaysRules) > 0 {
		add, decision = req.AlwaysRules, protocol.PermissionAllowOnce
	}
	la.mu.Lock()
	// Snapshots handed out earlier share the slice, so it is replaced and never changed.
	rules := slices.Clone(la.snap.PermissionRules)
	for _, r := range add {
		if !hasPermissionRule(rules, r) {
			r.ID = "rule-" + uuid.NewString()[:8]
			rules = append(rules, r)
		}
	}
	la.snap.PermissionRules = rules
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	if err != nil {
		// The rule still holds until the daemon restarts.
		log.Printf("session %s: save the permission rules: %v", snap.ID, err)
	}
	m.broadcastUpdate(snap)
	return decision
}

// RemovePermissionRule takes back one rule of a session, or all of them without a rule ID, so the next request of that kind asks again.
func (m *Manager) RemovePermissionRule(req protocol.PermissionRuleRemoveRequest) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(req.SessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	la.mu.Lock()
	var rest []protocol.PermissionRule
	if req.RuleID != "" {
		i := slices.IndexFunc(la.snap.PermissionRules, func(r protocol.PermissionRule) bool { return r.ID == req.RuleID })
		if i < 0 {
			la.mu.Unlock()
			return protocol.SessionSnapshot{}, fmt.Errorf("permission rule %q not found", req.RuleID)
		}
		rest = slices.Concat(la.snap.PermissionRules[:i], la.snap.PermissionRules[i+1:])
	}
	la.snap.PermissionRules = rest
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(snap)
	return snap, nil
}
