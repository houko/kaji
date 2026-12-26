package state

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type InstructionBook struct {
	Rules       []ScopedRule
	Suggestions map[string]RuleSuggestion
}

type ScopedRule struct {
	protocol.AppliedRule
	Host, Project string
	Disabled      bool
}

type RuleSuggestion struct {
	Host, Project, Source, Reason, Body, Scope, RuleID string
	Version                                            int
}

func (s *AppState) initTaskRecords() {
	s.Instructions = core.NewPersisted(s.Scope, "kaji.task.rules", InstructionBook{}, core.PersistOptions{})
	s.Deliveries = core.NewPersisted(s.Scope, "kaji.design.deliveries", map[string]DesignDelivery{}, core.PersistOptions{})
}

func (s *AppState) projectForTask(ws, path string) string {
	if s.Instructions == nil {
		return ""
	}
	if ws != "" {
		for _, w := range s.Workspaces.GetUntracked() {
			if w.ID == ws {
				return w.ProjectID
			}
		}
	}
	if path != "" {
		for _, p := range s.Projects.GetUntracked() {
			if p.Path == path {
				return p.ID
			}
		}
	}
	return ""
}

func (s *AppState) applyCreationRules(req *protocol.CreateWorkspaceRequest) {
	if s.Instructions == nil || req.InitialSession == nil && req.InitialPrompt == "" {
		return
	}
	// The daemon starts the demo agent for a prompt without a session, and the rules must not change that.
	cfg := protocol.SessionConfig{Provider: "demo"}
	if req.InitialSession != nil {
		cfg = *req.InitialSession
	}
	if cfg.Rules != nil {
		return
	}
	project := req.ProjectID
	if project == "" {
		project = s.projectForTask("", req.Cwd)
	}
	if cfg.Rules = s.taskRules(project); len(cfg.Rules) > 0 {
		req.InitialSession = &cfg
	}
}

func (s *AppState) taskRules(project string) []protocol.AppliedRule {
	if s.Instructions == nil {
		return nil
	}
	host := s.ActiveHostID.GetUntracked()
	var result []protocol.AppliedRule
	for _, r := range s.Instructions.GetUntracked().Rules {
		if r.Disabled {
			continue
		}
		if r.Scope == "global" || r.Host == host && (r.Scope == "host" || r.Scope == "project" && project != "" && r.Project == project) {
			result = append(result, r.AppliedRule)
		}
	}
	return result
}

func (s *AppState) storeRules(b InstructionBook) bool {
	if err := s.Instructions.Set(b); err != nil {
		s.NotifyError(err.Error())
		return false
	}
	return true
}

func (s *AppState) RuleOrigin(session string, seq int64) string {
	return fmt.Sprintf("%s/%s#%d", s.ActiveHostID.Get(), session, seq)
}

// ProposedRule is proposal p of session a as a suggestion to review: a rule of the project, or of the host for work without one.
func (s *AppState) ProposedRule(a *protocol.SessionSnapshot, p protocol.RuleProposal) RuleSuggestion {
	out := RuleSuggestion{Host: s.ActiveHostID.GetUntracked(), Project: a.ProjectID, Source: fmt.Sprintf("%s/%s#%s", s.ActiveHostID.GetUntracked(), a.ID, p.ID), Reason: p.Reason, Body: p.Text, Scope: "project"}
	if out.Project == "" {
		out.Project = s.projectForTask(a.WorkspaceID, "")
	}
	if out.Project == "" {
		out.Scope = "host"
	}
	return out
}

// ResolveRuleProposal takes a proposed rule off its session: the user adopted or declined it, or keeps it among the suggestions for later.
func (s *AppState) ResolveRuleProposal(sessionID, proposalID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a, err := cl.ResolveRuleProposal(ctx, sessionID, proposalID)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(a)
		})
	}()
}

// Saving a proposal never changes the rules used for dispatch.
func (s *AppState) SaveSuggestion(p RuleSuggestion) bool {
	if p.Host != s.ActiveHostID.GetUntracked() || p.Source == "" {
		return false
	}
	b := s.Instructions.GetUntracked()
	b.Suggestions = maps.Clone(b.Suggestions)
	if b.Suggestions == nil {
		b.Suggestions = map[string]RuleSuggestion{}
	}
	b.Suggestions[p.Source] = p
	return s.storeRules(b)
}

func (s *AppState) ReviewSuggestion(key string, accept bool) bool {
	b := s.Instructions.GetUntracked()
	p, ok := b.Suggestions[key]
	if !ok || p.Host != s.ActiveHostID.GetUntracked() {
		return false
	}
	if accept {
		r := ScopedRule{AppliedRule: protocol.AppliedRule{ID: p.RuleID, Source: p.Source, Scope: p.Scope, Body: strings.TrimSpace(p.Body), Version: p.Version + 1}}
		if r.Body == "" || strings.TrimSpace(p.Reason) == "" {
			return false
		}
		switch p.Scope {
		case "project":
			if p.Project == "" {
				return false
			}
			r.Project = p.Project
			r.Host = p.Host
		case "host":
			r.Host = p.Host
		case "global":
		default:
			return false
		}
		b.Rules = append([]ScopedRule(nil), b.Rules...)
		if p.RuleID == "" {
			r.ID = newClientMessageID()
			b.Rules = append(b.Rules, r)
		} else {
			found := false
			for i, old := range b.Rules {
				if old.ID != p.RuleID {
					continue
				}
				if old.Version != p.Version || old.Scope != p.Scope || old.Project != r.Project || old.Host != r.Host || old.Disabled {
					return false
				}
				b.Rules[i] = r
				found = true
				break
			}
			if !found {
				return false
			}
		}
	}
	b.Suggestions = maps.Clone(b.Suggestions)
	delete(b.Suggestions, key)
	return s.storeRules(b)
}

func (s *AppState) ToggleRule(r ScopedRule) {
	b := s.Instructions.GetUntracked()
	b.Rules = append([]ScopedRule(nil), b.Rules...)
	for i, v := range b.Rules {
		if v == r && (v.Scope == "global" || v.Host == s.ActiveHostID.GetUntracked()) {
			b.Rules[i].Disabled = !v.Disabled
			b.Rules[i].Version++
			s.storeRules(b)
			return
		}
	}
}
