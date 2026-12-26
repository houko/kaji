package protocol

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Rules the user adopted, kept by the daemon so that they reach every session it starts, whoever asks for it: the app, a board, a schedule, a workflow or the command line.

const (
	MsgRuleListReq    = "rule.list.request"
	MsgRuleListResp   = "rule.list.response"
	MsgRuleSaveReq    = "rule.save.request"
	MsgRuleSaveResp   = "rule.save.response"
	MsgRuleDeleteReq  = "rule.delete.request"
	MsgRuleDeleteResp = "rule.delete.response"
	// MsgRulesChangedEvent tells clients that the rules changed, so they list them again; it carries no payload.
	MsgRulesChangedEvent = "rule.changed"
)

// Scopes of a rule. A global rule applies on every host its owner works with: each host keeps a copy, which the app carries from one to the next.
const (
	RuleScopeProject = "project"
	RuleScopeHost    = "host"
	RuleScopeGlobal  = "global"
)

const (
	// MaxStoredRules bounds the rules a host keeps, since every one that applies is read by each new session.
	MaxStoredRules = 200
	// MaxStoredRuleChars bounds one rule.
	MaxStoredRuleChars = 4000
)

// StoredRule is a rule a daemon keeps. The version grows with each change, and the higher one wins wherever two copies of a rule meet.
type StoredRule struct {
	ID    string `json:"id"`
	Scope string `json:"scope"`
	// ProjectID is the project of a RuleScopeProject rule.
	ProjectID string `json:"projectId,omitempty"`
	Body      string `json:"body"`
	// Reason is why the user keeps the rule.
	Reason string `json:"reason,omitempty"`
	// Source is the message that gave rise to it, as host/session#row.
	Source   string `json:"source,omitempty"`
	Version  int    `json:"version"`
	Disabled bool   `json:"disabled,omitempty"`
	// AuthorID and Author are the principal who wrote this version and its name, which is empty for the owner of the host. The daemon fills them in from the connection.
	AuthorID  string    `json:"authorId,omitempty"`
	Author    string    `json:"author,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Deleted marks a rule that is gone. Its row stays, without the text, so that an older copy elsewhere does not bring it back.
	Deleted bool `json:"deleted,omitempty"`
}

// Applies reports whether new sessions of project are told the rule.
func (r StoredRule) Applies(project string) bool {
	return !r.Deleted && !r.Disabled && (r.Scope != RuleScopeProject || project != "" && r.ProjectID == project)
}

// Applied is the rule as a session carries it.
func (r StoredRule) Applied() AppliedRule {
	return AppliedRule{ID: r.ID, Scope: r.Scope, Source: r.Source, Body: r.Body, Version: r.Version, Author: r.Author}
}

// Validate rejects a rule no session could follow.
func (r StoredRule) Validate() error {
	switch r.Scope {
	case RuleScopeProject:
		if r.ProjectID == "" {
			return errors.New("a rule of a project needs the project")
		}
	case RuleScopeHost, RuleScopeGlobal:
		if r.ProjectID != "" {
			return errors.New("only a rule of a project has a project")
		}
	default:
		return fmt.Errorf("unknown rule scope %q (want project, host or global)", r.Scope)
	}
	switch {
	case r.Version < 1:
		return errors.New("a rule needs a version")
	case r.Deleted:
		return nil
	case strings.TrimSpace(r.Body) == "":
		return errors.New("the rule is empty")
	case utf8.RuneCountInString(r.Body) > MaxStoredRuleChars:
		return fmt.Errorf("the rule is longer than %d characters", MaxStoredRuleChars)
	}
	return nil
}

// RuleListResponse lists the rules of the host, with those that were deleted, oldest first.
type RuleListResponse struct {
	Rules []StoredRule `json:"rules"`
}

// RuleSaveRequest adds a rule, or replaces it with a newer version. Without an ID the daemon makes a new rule.
type RuleSaveRequest struct {
	Rule StoredRule `json:"rule"`
}

// RuleSaveResponse is the rule as the daemon has it now. It is another version than the one sent when the daemon had that version or a newer one already.
type RuleSaveResponse struct {
	Rule StoredRule `json:"rule"`
}

// RuleDeleteRequest deletes a rule for good.
type RuleDeleteRequest struct {
	ID string `json:"id"`
}
