package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// ruleSheet is RuleDialog on a phone.
func ruleSheet(cx *core.Scope, f *ruleForm, open func() bool) core.Node {
	colors := phone.ColorsOf(cx)
	return phone.Sheet{TestID: "rule-dialog", Open: open, OnClose: f.save, Title: saying(cx, locales.TaskRuleReview), Children: []core.Node{
		core.View{Style: core.Style{Gap: 16, Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
			phone.OrderField{TestID: "rule-reason", Label: saying(cx, locales.TaskRuleReason), Value: f.reason.Get, OnChange: f.reason.Set, Multiline: true},
			phone.OrderField{TestID: "rule-body", Label: saying(cx, locales.TaskRuleBody), Value: f.body.Get, OnChange: f.body.Set, Multiline: true},
			core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
				phone.Label(saying(cx, locales.TaskRuleScope), phone.TypeMeta, colors.Muted, 2),
				phone.Segments(cx, "rule-scope-", f.scopes(), func(scope string) string { return scopeName(cx, scope) }, func(scope string) string { return scope }, f.scope.Get, f.pickScope),
			}},
		}},
		core.Show{When: func() bool { return len(f.rules()) > 0 }, Then: func(cx *core.Scope) core.Node {
			row := func(id, rule string, text func() string) core.Node {
				return phone.ActionRow{TestID: id, Text: text, Checked: func() bool { return f.ruleID.Get() == rule }, OnPress: func() { f.pickRule(rule) }}
			}
			return core.View{TestID: "rule-destination", Style: core.Style{Padding: core.Edges{Top: 8}}, Children: []core.Node{
				row("rule-destination-new", "", saying(cx, locales.TaskRuleNew)),
				core.Each(f.rules, func(r state.ScopedRule) string { return r.ID }, func(cx *core.Scope, r func() state.ScopedRule, _ func() int) core.Node {
					id := core.Untracked(cx, r).ID
					return core.Group{phone.Hairline(cx, phone.Inset), row("rule-destination-"+id, id, func() string { return oneLine(r().Body) })}
				}),
			}}
		}},
		core.View{Style: core.Style{Gap: 10, Padding: core.Edges{Top: 16, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
			core.Show{When: func() bool { return f.ruleID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "rule-before", Style: core.Style{Gap: 6}, Children: []core.Node{
					phone.Label(saying(cx, locales.TaskRuleBefore), phone.TypeMeta, colors.Muted, 1), phone.Label(func() string { return f.current().Body }, phone.TypeBody, colors.Text, 0),
				}}
			}},
			core.Show{When: f.stale.Get, Then: func(cx *core.Scope) core.Node {
				return phone.Label(saying(cx, locales.TaskRuleChanged), phone.TypeBody, colors.Danger, 0)
			}},
			phone.Button{TestID: "rule-adopt", Kind: phone.Primary, Text: saying(cx, locales.TaskRuleAdopt), Disabled: f.incomplete, OnPress: f.adopt},
			core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{phone.Halves(cx,
				phone.Button{TestID: "rule-reject", Text: saying(cx, locales.TaskRuleReject), OnPress: f.reject},
				phone.Button{TestID: "rule-later", Text: saying(cx, locales.TaskRuleLater), OnPress: f.save},
			)}},
		}},
	}}
}

// rulingSheet reviews the rule a message gave rise to. The form is made anew for each message and stays while the sheet closes.
func (t *phoneThread) rulingSheet(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		row := t.ruling.row.Get()
		var p state.RuleSuggestion
		ok := false
		if row.Item.Type != "" {
			cx.Untrack(func() { p, ok = suggestionFor(t.app, t.sessionID(), row) })
		}
		if !ok {
			return core.Group(nil)
		}
		return ruleSheet(cx, newRuleForm(cx, t.app, p, t.ruling.close), t.ruling.open.Get)
	})
}
