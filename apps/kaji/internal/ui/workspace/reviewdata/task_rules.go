package reviewdata

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func ScopeName(cx *core.Scope, scope string) string {
	switch scope {
	case "project":
		return locales.TaskRuleProject(cx)
	case "host":
		return locales.TaskRuleHost(cx)
	case "global":
		return locales.TaskRuleGlobal(cx)
	}
	return locales.TaskRuleScope(cx)
}

// RuleForm is what the dialog that reviews a rule and its phone sheet share.
type RuleForm struct {
	Cx                          *core.Scope
	App                         *state.AppState
	Suggestion                  state.RuleSuggestion
	Reason, Body, Scope, RuleID *core.Signal[string]
	// stale is on once the rule to change turned out to have changed itself.
	Stale *core.Signal[bool]
	Close func()
}

func (f *RuleForm) value() state.RuleSuggestion {
	v := f.Suggestion
	v.Scope, v.RuleID, v.Reason, v.Body = f.Scope.GetUntracked(), f.RuleID.GetUntracked(), f.Reason.GetUntracked(), f.Body.GetUntracked()
	return v
}

// save keeps the suggestion for later.
func (f *RuleForm) Save() {
	if f.App.SaveSuggestion(f.value()) {
		f.Close()
	}
}

func (f *RuleForm) Reject() {
	source := f.Suggestion.Source
	if _, ok := f.App.Instructions.GetUntracked().Suggestions[source]; !ok || f.App.ReviewSuggestion(source, false) {
		f.Close()
	}
}

func (f *RuleForm) Adopt() {
	if f.App.SaveSuggestion(f.value()) && f.App.ReviewSuggestion(f.Suggestion.Source, true) {
		f.Close()
	} else {
		f.Stale.Set(true)
	}
}

// incomplete reports whether something is missing that a rule needs (tracked).
func (f *RuleForm) Incomplete() bool {
	return strings.TrimSpace(f.Body.Get()) == "" || strings.TrimSpace(f.Reason.Get()) == "" || f.Scope.Get() == ""
}

// current is the rule to change, zero for a new one (tracked).
func (f *RuleForm) Current() state.ScopedRule {
	for _, r := range f.App.Instructions.Get().Rules {
		if r.ID == f.RuleID.Get() {
			return r
		}
	}
	return state.ScopedRule{}
}

// scopes are where the rule can apply: the project only for work that has one.
func (f *RuleForm) Scopes() []string {
	if f.Suggestion.Project == "" {
		return []string{"host", "global"}
	}
	return []string{"project", "host", "global"}
}

// rules are the rules of the chosen scope, which this one can change (tracked).
func (f *RuleForm) Rules() []state.ScopedRule {
	var out []state.ScopedRule
	for _, r := range f.App.Instructions.Get().Rules {
		if !r.Disabled && r.Scope == f.Scope.Get() && (r.Scope == "global" || r.Host == f.Suggestion.Host && (r.Scope == "host" || r.Project == f.Suggestion.Project)) {
			out = append(out, r)
		}
	}
	return out
}

func (f *RuleForm) PickScope(scope string) {
	f.Scope.Set(scope)
	f.RuleID.Set("")
	f.Suggestion.Version = 0
	f.Stale.Set(false)
}

func (f *RuleForm) PickRule(id string) {
	f.RuleID.Set(id)
	f.Suggestion.Version = core.Untracked(f.Cx, f.Current).Version
	f.Stale.Set(false)
}
