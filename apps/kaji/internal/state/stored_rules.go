package state

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A host keeps the user's rules and gives them to every session it starts, also those of boards, schedules and the command line. The app writes a rule to its own book first and moves it to the host from there, so nothing is lost while the host is away, is too old to keep rules or does not let this user change them: until then the app sends the rule along with each session it starts. Rules for all hosts stay in the book, which carries them from one host of the user to the next.

// HostRules are the rules that Host keeps, with those that were deleted.
type HostRules struct {
	Host  string
	Rules []protocol.StoredRule
}

// ruleSync is the exchange of rules with the active host (UI goroutine).
type ruleSync struct{ busy, again bool }

// scopedRule is a rule that host keeps as the app's book has it.
func scopedRule(r protocol.StoredRule, host string) ScopedRule {
	out := ScopedRule{AppliedRule: r.Applied(), Project: r.ProjectID, Disabled: r.Disabled, Reason: r.Reason, AuthorID: r.AuthorID, Deleted: r.Deleted}
	if r.Scope != protocol.RuleScopeGlobal {
		out.Host = host
	}
	return out
}

func (r ScopedRule) stored() protocol.StoredRule {
	return protocol.StoredRule{ID: r.ID, Scope: r.Scope, ProjectID: r.Project, Body: r.Body, Reason: r.Reason, Source: r.Source, Version: r.Version, Disabled: r.Disabled, Deleted: r.Deleted}
}

func storedRuleIndex(list []protocol.StoredRule, id string) int {
	return slices.IndexFunc(list, func(r protocol.StoredRule) bool { return r.ID == id })
}

func scopedRuleIndex(list []ScopedRule, id string) int {
	return slices.IndexFunc(list, func(r ScopedRule) bool { return r.ID == id })
}

// keptRules are the rules the active host keeps, as far as they are known (tracked).
func (s *AppState) keptRules() []protocol.StoredRule {
	if s.HostRules == nil {
		return nil
	}
	if h := s.HostRules.Get(); h.Host == s.ActiveHostID.Get() {
		return h.Rules
	}
	return nil
}

// Rules are the rules of the active host, with those switched off: what the host keeps and what only this app has. Of a rule that both have, the newer version counts (tracked).
func (s *AppState) Rules() []ScopedRule {
	host := s.ActiveHostID.Get()
	var out []ScopedRule
	for _, r := range s.keptRules() {
		out = append(out, scopedRule(r, host))
	}
	for _, r := range s.Instructions.Get().Rules {
		if r.Scope != protocol.RuleScopeGlobal && r.Host != host {
			continue
		}
		if i := scopedRuleIndex(out, r.ID); i < 0 {
			out = append(out, r)
		} else if r.Version > out[i].Version {
			out[i] = r
		}
	}
	return slices.DeleteFunc(out, func(r ScopedRule) bool { return r.Deleted })
}

// RuleKept reports whether the active host keeps the rule, so that it also reaches the sessions this app does not start (tracked).
func (s *AppState) RuleKept(id string) bool { return storedRuleIndex(s.keptRules(), id) >= 0 }

// KeepsRules reports whether the active host can keep rules (tracked).
func (s *AppState) KeepsRules() bool { return s.ServerInfo.Get().Features.StoredRules }

// CanChangeRule reports whether this user may change r: one that only the app has always, one of the host with the permission to manage what it applies to (tracked).
func (s *AppState) CanChangeRule(r ScopedRule) bool {
	return !s.RuleKept(r.ID) || s.ServerInfo.Get().Access.Allows(rulePermission(r.Scope))
}

func rulePermission(scope string) protocol.DaemonPermission {
	if scope == protocol.RuleScopeProject {
		return protocol.PermWorkspaceManage
	}
	return protocol.PermDaemonManage
}

// RuleAuthor names who wrote a rule of the active host, if that is somebody else (tracked). A session still names the author of a rule that the host changed since.
func (s *AppState) RuleAuthor(r protocol.AppliedRule, ownerName string) string {
	access := s.ServerInfo.Get().Access
	if access == nil {
		return r.Author
	}
	kept := s.keptRules()
	if i := storedRuleIndex(kept, r.ID); i >= 0 && kept[i].Version == r.Version {
		switch kept[i].AuthorID {
		case access.PrincipalID:
			return ""
		case protocol.OwnerPrincipalID:
			return ownerName
		}
	}
	return r.Author
}

// WriteRule adds a rule, or changes the one with its ID, for the sessions that start from now on. It is false when the rule changed since r was read.
func (s *AppState) WriteRule(r ScopedRule) bool {
	r.Body, r.Reason = strings.TrimSpace(r.Body), strings.TrimSpace(r.Reason)
	r.Author, r.AuthorID = "", ""
	if r.Body == "" && !r.Deleted {
		return false
	}
	switch r.Scope {
	case protocol.RuleScopeProject:
		if r.Project == "" {
			return false
		}
		r.Host = s.ActiveHostID.GetUntracked()
	case protocol.RuleScopeHost:
		r.Host, r.Project = s.ActiveHostID.GetUntracked(), ""
	case protocol.RuleScopeGlobal:
		r.Host, r.Project = "", ""
	default:
		return false
	}
	b := s.Instructions.GetUntracked()
	b.Rules = slices.Clone(b.Rules)
	if r.ID == "" {
		r.ID, r.Version = newClientMessageID(), 1
		b.Rules = append(b.Rules, r)
	} else {
		var old ScopedRule
		s.Scope.Untrack(func() {
			all := s.Rules()
			if i := scopedRuleIndex(all, r.ID); i >= 0 && s.CanChangeRule(all[i]) {
				old = all[i]
			}
		})
		if old.ID == "" || old.Version != r.Version || old.Scope != r.Scope || old.Project != r.Project {
			return false
		}
		r.Version++
		i := scopedRuleIndex(b.Rules, r.ID)
		if i < 0 {
			i, b.Rules = len(b.Rules), append(b.Rules, r)
		}
		b.Rules[i] = r
		// Nobody else has a rule that only this app had, unless it was for all hosts.
		if r.Deleted && r.Scope != protocol.RuleScopeGlobal && !s.ruleKeptUntracked(r.ID) {
			b.Rules = slices.Delete(b.Rules, i, i+1)
		}
	}
	if !s.storeRules(b) {
		return false
	}
	s.LoadRules()
	return true
}

func (s *AppState) ruleKeptUntracked(id string) (kept bool) {
	s.Scope.Untrack(func() { kept = s.RuleKept(id) })
	return kept
}

func (s *AppState) ToggleRule(r ScopedRule) {
	r.Disabled = !r.Disabled
	s.WriteRule(r)
}

func (s *AppState) DeleteRule(r ScopedRule) {
	r.Deleted = true
	s.WriteRule(r)
}

// LoadRules reads the rules of the active host and moves those there that it should have (UI goroutine).
func (s *AppState) LoadRules() {
	host := s.ActiveHostID.GetUntracked()
	cl := s.HostClient(host)
	if cl == nil || s.HostRules == nil {
		return
	}
	info := s.ServerInfo.GetUntracked()
	if !info.Features.StoredRules {
		s.HostRules.Set(HostRules{Host: host})
		return
	}
	if s.ruleSync.busy {
		s.ruleSync.again = true
		return
	}
	s.ruleSync.busy = true
	done := func() {
		again := s.ruleSync.again
		s.ruleSync = ruleSync{}
		if again {
			s.LoadRules()
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		list, err := cl.ListRules(ctx)
		s.Scope.Post(func() {
			if err != nil || s.HostClient(s.ActiveHostID.GetUntracked()) != cl {
				done()
				return
			}
			s.HostRules.Set(HostRules{Host: host, Rules: list})
			b := s.Instructions.GetUntracked()
			rules, send := mergeRules(b.Rules, host, list, info.Access)
			if !slices.Equal(rules, b.Rules) {
				b.Rules = rules
				s.storeRules(b)
			}
			if len(send) == 0 {
				done()
				return
			}
			go s.sendRules(cl, host, send, done)
		})
	}()
}

// sendRules gives rules to the host. One that it refuses stays with the app, which sends it along with the sessions it starts.
func (s *AppState) sendRules(cl *client.Client, host string, send []protocol.StoredRule, done func()) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	type answer struct{ sent, got protocol.StoredRule }
	var answers []answer
	for _, r := range send {
		if got, err := cl.SaveRule(ctx, r); err == nil {
			answers = append(answers, answer{r, got})
		}
	}
	s.Scope.Post(func() {
		b := s.Instructions.GetUntracked()
		kept := slices.Clone(s.HostRules.GetUntracked().Rules)
		changed := false
		for _, a := range answers {
			if i := storedRuleIndex(kept, a.got.ID); i >= 0 {
				kept[i] = a.got
			} else {
				kept = append(kept, a.got)
			}
			var lost bool
			b, lost = settleRule(b, host, a.sent, a.got)
			changed = changed || lost
		}
		s.Scope.Batch(func() {
			if s.HostRules.GetUntracked().Host == host {
				s.HostRules.Set(HostRules{Host: host, Rules: kept})
			}
			if len(answers) > 0 {
				s.storeRules(b)
			}
		})
		if changed {
			s.NotifyError(locales.TaskRuleChanged(s.Scope))
		}
		done()
	})
}

// mergeRules brings the app's rules and those host keeps together: rules is the app's book with the newer versions of the rules for all hosts that the user wrote elsewhere, and send are the rules the host should get.
func mergeRules(book []ScopedRule, host string, kept []protocol.StoredRule, access *protocol.SessionAccess) (rules []ScopedRule, send []protocol.StoredRule) {
	rules = slices.Clone(book)
	if access == nil {
		return rules, nil
	}
	for _, r := range kept {
		// A rule that somebody else wrote stays on the host where it was written.
		if r.Scope != protocol.RuleScopeGlobal || r.AuthorID != access.PrincipalID {
			continue
		}
		if i := scopedRuleIndex(rules, r.ID); i < 0 {
			if !r.Deleted {
				rules = append(rules, scopedRule(r, host))
			}
		} else if rules[i].Version < r.Version {
			rules[i] = scopedRule(r, host)
		}
	}
	for _, r := range rules {
		i := storedRuleIndex(kept, r.ID)
		switch {
		case !access.Allows(rulePermission(r.Scope)):
			continue
		case r.Scope != protocol.RuleScopeGlobal:
			if r.Host != host {
				continue
			}
		case i >= 0:
			if kept[i].Version >= r.Version {
				continue
			}
		case r.Deleted || access.PrincipalID != protocol.OwnerPrincipalID:
			// The rules a guest brings along are for the guest's own sessions, not for everybody on the host.
			continue
		}
		send = append(send, r.stored())
	}
	return rules, send
}

// settleRule takes a rule that host has now out of the book, unless it is for all hosts. lost reports that the host had another version already: the text the user wrote is kept as a suggestion then.
func settleRule(b InstructionBook, host string, sent, got protocol.StoredRule) (_ InstructionBook, lost bool) {
	i := slices.IndexFunc(b.Rules, func(r ScopedRule) bool { return r.ID == sent.ID && r.Version == sent.Version })
	if i < 0 {
		return b, false
	}
	if sent.Scope != protocol.RuleScopeGlobal {
		b.Rules = slices.Delete(slices.Clone(b.Rules), i, i+1)
	}
	if sent.Deleted || strings.TrimSpace(sent.Body) == got.Body {
		return b, false
	}
	p := RuleSuggestion{Host: host, Project: sent.ProjectID, Source: "rule/" + sent.ID, Reason: cmp.Or(sent.Reason, sent.Body), Body: sent.Body, Scope: sent.Scope}
	if !got.Deleted {
		p.RuleID, p.Version = got.ID, got.Version
	}
	b.Suggestions = maps.Clone(b.Suggestions)
	if b.Suggestions == nil {
		b.Suggestions = map[string]RuleSuggestion{}
	}
	b.Suggestions[p.Source] = p
	return b, true
}
