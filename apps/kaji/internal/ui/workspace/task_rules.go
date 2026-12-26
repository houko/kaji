package workspace

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func scopeName(cx *core.Scope, scope string) string {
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

func ruleBasis(cx *core.Scope, app *state.AppState, id func() string) core.Node {
	open := core.NewSignal(cx, false)
	rules := func() []protocol.AppliedRule {
		if a := app.Session(id()); a != nil {
			return a.Rules
		}
		return nil
	}
	return core.Show{When: func() bool { return len(rules()) > 0 || hasBrief(app, id()) }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 6, AlignItems: core.AlignStart}, Children: []core.Node{
			motion.Action{TestID: "task-basis", Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string {
				if n := len(rules()); n > 0 {
					return fmt.Sprintf("%s · %d", locales.TaskRuleBasis(cx), n)
				}
				return locales.TaskRuleBasis(cx)
			}, OnPress: func() { open.Set(!open.GetUntracked()) }},
			core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
				parts, note := briefParts(cx, app, id())
				all := func() []briefPart { return slices.Concat(ruleParts(cx, app, rules()), parts()) }
				return core.View{TestID: "task-basis-content", Style: core.Style{Gap: 10}, Children: []core.Node{
					core.Each(all, func(p briefPart) string { return p.Key }, func(cx *core.Scope, get func() briefPart, _ func() int) core.Node {
						return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
							theme.Textf(func() string { return get().Title }, 12, ui.Medium, ui.ColorsOf(cx).Muted),
							ui.TextView{MarkdownFunc: func() string { return get().Body }, Selectable: true},
						}}
					}),
					core.Show{When: func() bool { return note() != "" }, Then: func(cx *core.Scope) core.Node {
						return theme.Textf(note, 12, ui.Regular, ui.ColorsOf(cx).Muted)
					}},
				}}
			}},
		}}
	}}
}

// briefPart is one titled text of what a session was told at its start.
type briefPart struct{ Key, Title, Body string }

func ruleParts(cx *core.Scope, app *state.AppState, rules []protocol.AppliedRule) []briefPart {
	var parts []briefPart
	for _, r := range rules {
		title := []string{scopeName(cx, r.Scope), fmt.Sprintf("v%d", r.Version)}
		if r.Source != "" {
			title = append(title, r.Source)
		}
		if author := app.RuleAuthor(r, locales.TaskRuleOwner(cx)); author != "" {
			title = append(title, locales.TaskRuleAuthor(cx, author))
		}
		parts = append(parts, briefPart{Key: "rule:" + r.ID, Title: strings.Join(title, " · "), Body: r.Body})
	}
	return parts
}

// hasBrief reports whether session id may have been told more than its task rules, which its host can say: another session or a profile started it.
func hasBrief(app *state.AppState, id string) bool {
	a := app.Session(id)
	return a != nil && (a.ParentSessionID != "" || a.ProfileID != "") && app.ServerInfo.Get().Features.SessionBrief
}

// briefParts asks session id's host what the session was told besides its task rules. note is a line under them: why they are missing, or that the provider reads files of its own.
func briefParts(cx *core.Scope, app *state.AppState, id string) (parts func() []briefPart, note func() string) {
	brief, failed := core.NewSignal(cx, (*protocol.SessionBrief)(nil)), core.NewSignal(cx, "")
	if cl := app.Client(); cl != nil && core.Untracked(cx, func() bool { return app.ServerInfo.Get().Features.SessionBrief }) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			b, err := cl.SessionBrief(ctx, id)
			cx.Post(func() {
				if err != nil {
					failed.Set(err.Error())
				} else {
					brief.Set(&b)
				}
			})
		}()
	}
	parts = func() []briefPart {
		b := brief.Get()
		if b == nil {
			return nil
		}
		var out []briefPart
		if b.Instructions != "" {
			title := locales.TaskBriefInstructions(cx)
			if a := app.Session(id); a != nil && a.ProfileName != "" {
				title += " · " + a.ProfileName
			}
			out = append(out, briefPart{Key: "instructions", Title: title, Body: b.Instructions})
		}
		if len(b.McpServers) > 0 {
			out = append(out, briefPart{Key: "mcp", Title: locales.TaskBriefMcp(cx), Body: strings.Join(b.McpServers, ", ")})
		}
		return out
	}
	note = func() string {
		if brief.Get() != nil {
			return locales.TaskBriefProviderFiles(cx)
		}
		return failed.Get()
	}
	return parts, note
}

// ruleReview is the dialog that turns row, a reply of session id, into a rule while open holds.
func ruleReview(cx *core.Scope, app *state.AppState, id func() string, row func() protocol.TimelineRow, open *core.Signal[bool]) core.Node {
	return core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
		p, ok := suggestionFor(app, id(), row())
		if !ok {
			return core.Group(nil)
		}
		return RuleDialog(cx, app, p, func() { open.Set(false) })
	}}
}

// suggestionFor is the rule under review that row of session id gave rise to, or a new one with row's text as its reason. It is false for a session that is gone.
func suggestionFor(app *state.AppState, id string, row protocol.TimelineRow) (state.RuleSuggestion, bool) {
	key := app.RuleOrigin(id, row.Sequence)
	p, ok := app.Instructions.GetUntracked().Suggestions[key]
	if ok {
		return p, true
	}
	a := app.Session(id)
	if a == nil {
		return p, false
	}
	p = state.RuleSuggestion{Host: app.ActiveHostID.GetUntracked(), Project: a.ProjectID, Source: key, Reason: row.Item.Text}
	if p.Project == "" {
		for _, w := range app.Workspaces.GetUntracked() {
			if w.ID == a.WorkspaceID {
				p.Project = w.ProjectID
			}
		}
	}
	return p, true
}

// ruleForm is what the dialog that reviews a rule and its phone sheet share.
type ruleForm struct {
	cx                          *core.Scope
	app                         *state.AppState
	suggestion                  state.RuleSuggestion
	reason, body, scope, ruleID *core.Signal[string]
	// stale is on once the rule to change turned out to have changed itself.
	stale *core.Signal[bool]
	close func()
}

func newRuleForm(cx *core.Scope, app *state.AppState, p state.RuleSuggestion, close func()) *ruleForm {
	return &ruleForm{cx: cx, app: app, suggestion: p, close: close, reason: core.NewSignal(cx, p.Reason), body: core.NewSignal(cx, p.Body),
		scope: core.NewSignal(cx, p.Scope), ruleID: core.NewSignal(cx, p.RuleID), stale: core.NewSignal(cx, false)}
}

func (f *ruleForm) value() state.RuleSuggestion {
	v := f.suggestion
	v.Scope, v.RuleID, v.Reason, v.Body = f.scope.GetUntracked(), f.ruleID.GetUntracked(), f.reason.GetUntracked(), f.body.GetUntracked()
	return v
}

// save keeps the suggestion for later.
func (f *ruleForm) save() {
	if f.app.SaveSuggestion(f.value()) {
		f.close()
	}
}

func (f *ruleForm) reject() {
	source := f.suggestion.Source
	if _, ok := f.app.Instructions.GetUntracked().Suggestions[source]; !ok || f.app.ReviewSuggestion(source, false) {
		f.close()
	}
}

func (f *ruleForm) adopt() {
	if f.app.SaveSuggestion(f.value()) && f.app.ReviewSuggestion(f.suggestion.Source, true) {
		f.close()
	} else {
		f.stale.Set(true)
	}
}

// incomplete reports whether something is missing that a rule needs (tracked).
func (f *ruleForm) incomplete() bool {
	return strings.TrimSpace(f.body.Get()) == "" || strings.TrimSpace(f.reason.Get()) == "" || f.scope.Get() == ""
}

// current is the rule to change, zero for a new one (tracked).
func (f *ruleForm) current() state.ScopedRule {
	for _, r := range f.app.Rules() {
		if r.ID == f.ruleID.Get() {
			return r
		}
	}
	return state.ScopedRule{}
}

// scopes are where the rule can apply: the project only for work that has one.
func (f *ruleForm) scopes() []string {
	if f.suggestion.Project == "" {
		return []string{"host", "global"}
	}
	return []string{"project", "host", "global"}
}

// rules are the rules of the chosen scope, which this one can change (tracked).
func (f *ruleForm) rules() []state.ScopedRule {
	var out []state.ScopedRule
	for _, r := range f.app.Rules() {
		if !r.Disabled && r.Scope == f.scope.Get() && (r.Scope != protocol.RuleScopeProject || r.Project == f.suggestion.Project) && f.app.CanChangeRule(r) {
			out = append(out, r)
		}
	}
	return out
}

func (f *ruleForm) pickScope(scope string) {
	f.scope.Set(scope)
	f.ruleID.Set("")
	f.suggestion.Version = 0
	f.stale.Set(false)
}

func (f *ruleForm) pickRule(id string) {
	f.ruleID.Set(id)
	f.suggestion.Version = core.Untracked(f.cx, f.current).Version
	f.stale.Set(false)
}

// RuleDialog reviews p before it becomes a rule. Closing it keeps p for later.
func RuleDialog(cx *core.Scope, app *state.AppState, p state.RuleSuggestion, close func()) core.Node {
	f := newRuleForm(cx, app, p, close)
	if cx.Env().Idiom() == core.IdiomPhone {
		return ruleSheet(cx, f, func() bool { return true })
	}
	colors := ui.ColorsOf(cx)
	return motion.Dialog{TestID: "rule-dialog", Open: func() bool { return true }, TitleFunc: func() string { return locales.TaskRuleReview(cx) }, OnOpenChange: func(on bool, _ base.Reason) {
		if !on {
			f.save()
		}
	},
		StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(570), MaxWidth: core.Pct(100), MinWidth: core.Pt(0)}
		},
		Children: []core.Node{
			core.Scroll{Style: core.Style{MaxHeight: core.Pt(440)}, Children: []core.Node{core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				theme.Textf(func() string { return locales.TaskRuleReason(cx) }, 12, ui.Medium, colors.Muted),
				ruleText(cx, "rule-reason", f.reason, locales.TaskRuleReason),
				motion.Select[string]{TestID: "rule-scope", Value: f.scope.Get, LabelFunc: func() string { return locales.TaskRuleScope(cx) }, OptionsFunc: func() []ui.Option[string] {
					opts := []ui.Option[string]{{Value: "", Label: locales.TaskRuleScope(cx)}}
					for _, sc := range f.scopes() {
						opts = append(opts, ui.Option[string]{TestID: "rule-scope-" + sc, Value: sc, Label: scopeName(cx, sc)})
					}
					return opts
				}, OnChange: f.pickScope},
				motion.Select[string]{TestID: "rule-destination", Value: f.ruleID.Get, LabelFunc: func() string { return locales.TaskRuleManage(cx) }, OptionsFunc: func() []ui.Option[string] {
					opts := []ui.Option[string]{{Value: "", Label: locales.TaskRuleNew(cx)}}
					for _, r := range f.rules() {
						opts = append(opts, ui.Option[string]{Value: r.ID, Label: fmt.Sprintf("v%d · %.42s", r.Version, r.Body)})
					}
					return opts
				}, OnChange: f.pickRule},
				core.Show{When: func() bool { return f.ruleID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.TaskRuleBefore(cx) + "  − " + f.current().Body }, 13, ui.Regular, colors.Muted)
				}},
				theme.Textf(func() string { return locales.TaskRuleBody(cx) + "  +" }, 12, ui.Medium, colors.Text),
				ruleText(cx, "rule-body", f.body, locales.TaskRuleBody),
				core.Show{When: f.stale.Get, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.TaskRuleChanged(cx) }, 12, ui.Medium, colors.Text)
				}},
			}}}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap}, Children: []core.Node{
				motion.Action{TestID: "rule-reject", Variant: ui.ButtonGhost, TextFunc: func() string { return locales.TaskRuleReject(cx) }, OnPress: f.reject},
				motion.Action{TestID: "rule-later", Variant: ui.ButtonOutline, TextFunc: func() string { return locales.TaskRuleLater(cx) }, OnPress: f.save},
				motion.Action{TestID: "rule-adopt", TextFunc: func() string { return locales.TaskRuleAdopt(cx) }, Disabled: f.incomplete, OnPress: f.adopt},
			}},
		}}
}

func ruleText(cx *core.Scope, id string, s *core.Signal[string], label func(*core.Scope) string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Input{TestID: id, Value: s.Get, OnChange: s.Set, LabelFunc: func() string { return label(cx) }, Multiline: true, Style: core.Style{Height: core.Pt(84), Padding: core.All(8), CornerRadius: 7, FontSize: 14, TextAlignVertical: core.TextAlignVerticalTop}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text(), Background: colors.Inset()} }}
}
