//go:build !js

package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleStoredRulesRPC serves the rules the daemon gives to new sessions: list, save and delete. A change tells every client to list them again.
func (d *Daemon) handleStoredRulesRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgRuleListReq:
		list, err := d.store.ListRules()
		d.sendSessionReply(client, protocol.MsgRuleListResp, sm.RequestID, protocol.RuleListResponse{Rules: list}, err)
	case protocol.MsgRuleSaveReq:
		var req protocol.RuleSaveRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			req.Rule, err = d.saveRule(client, req.Rule)
		}
		d.sendSessionReply(client, protocol.MsgRuleSaveResp, sm.RequestID, protocol.RuleSaveResponse{Rule: req.Rule}, err)
	case protocol.MsgRuleDeleteReq:
		var req protocol.RuleDeleteRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.deleteRule(client, req.ID)
		}
		d.sendSessionReply(client, protocol.MsgRuleDeleteResp, sm.RequestID, rawJSONDeletedTrue, err)
	default:
		return false
	}
	return true
}

func (d *Daemon) saveRule(client *wsClient, r protocol.StoredRule) (protocol.StoredRule, error) {
	if r.ID == "" {
		r.ID, r.Version = "rule-"+uuid.NewString()[:8], 1
	}
	if err := d.authorizeRule(client, r); err != nil {
		return r, err
	}
	if r.ProjectID != "" {
		if _, ok, err := d.store.GetProject(r.ProjectID); err != nil || !ok {
			return r, cmp.Or(err, fmt.Errorf("project %q not found", r.ProjectID))
		}
	}
	old, err := d.storedRule(r.ID)
	if err != nil {
		return r, err
	}
	// Moving a rule out of a scope takes the permission of that scope too.
	if old.ID != "" {
		if err := d.authorizeRule(client, old); err != nil {
			return r, err
		}
	}
	r.AuthorID, r.Author = client.principalID, ""
	if r.AuthorID != protocol.OwnerPrincipalID {
		r.Author = cmp.Or(client.principalName, client.principalID)
	}
	saved, err := d.store.SaveRule(r)
	if err == nil && old != saved {
		d.broadcastSessionEvent(protocol.MsgRulesChangedEvent, struct{}{})
	}
	return saved, err
}

func (d *Daemon) deleteRule(client *wsClient, id string) error {
	r, err := d.storedRule(id)
	if err != nil {
		return err
	}
	if r.ID == "" || r.Deleted {
		return fmt.Errorf("rule %q not found", id)
	}
	r.Version, r.Deleted = r.Version+1, true
	_, err = d.saveRule(client, r)
	return err
}

// storedRule returns the rule with an ID, or a zero one.
func (d *Daemon) storedRule(id string) (protocol.StoredRule, error) {
	list, err := d.store.ListRules()
	if i := slices.IndexFunc(list, func(r protocol.StoredRule) bool { return r.ID == id }); i >= 0 {
		return list[i], err
	}
	return protocol.StoredRule{}, err
}

// authorizeRule asks for the permission to manage what the rule applies to: a project, or the whole host.
func (d *Daemon) authorizeRule(client *wsClient, r protocol.StoredRule) error {
	need := protocol.PermDaemonManage
	if r.Scope == protocol.RuleScopeProject {
		need = protocol.PermWorkspaceManage
	}
	if !client.permissions().has(need) {
		return fmt.Errorf("permission denied: rules of scope %s require %s", r.Scope, need)
	}
	return nil
}
