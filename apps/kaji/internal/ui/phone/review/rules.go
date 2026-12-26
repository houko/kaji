package review

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// RuleSheet is RuleDialog on a phone.
func RuleSheet(cx *core.Scope, f *reviewdata.RuleForm, open func() bool) core.Node {
	colors := phone.ColorsOf(cx)
	return phone.Sheet{TestID: "rule-dialog", Open: open, OnClose: f.Save, Title: reviewdata.Saying(cx, locales.TaskRuleReview), Children: []core.Node{
		core.View{Style: core.Style{Gap: 16, Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
			phone.OrderField{TestID: "rule-reason", Label: reviewdata.Saying(cx, locales.TaskRuleReason), Value: f.Reason.Get, OnChange: f.Reason.Set, Multiline: true},
			phone.OrderField{TestID: "rule-body", Label: reviewdata.Saying(cx, locales.TaskRuleBody), Value: f.Body.Get, OnChange: f.Body.Set, Multiline: true},
			core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
				phone.Label(reviewdata.Saying(cx, locales.TaskRuleScope), phone.TypeMeta, colors.Muted, 2),
				phone.Segments(cx, "rule-scope-", f.Scopes(), func(scope string) string { return reviewdata.ScopeName(cx, scope) }, func(scope string) string { return scope }, f.Scope.Get, f.PickScope),
			}},
		}},
		core.Show{When: func() bool { return len(f.Rules()) > 0 }, Then: func(cx *core.Scope) core.Node {
			row := func(id, rule string, text func() string) core.Node {
				return phone.ActionRow{TestID: id, Text: text, Checked: func() bool { return f.RuleID.Get() == rule }, OnPress: func() { f.PickRule(rule) }}
			}
			return core.View{TestID: "rule-destination", Style: core.Style{Padding: core.Edges{Top: 8}}, Children: []core.Node{
				row("rule-destination-new", "", reviewdata.Saying(cx, locales.TaskRuleNew)),
				core.Each(f.Rules, func(r state.ScopedRule) string { return r.ID }, func(cx *core.Scope, r func() state.ScopedRule, _ func() int) core.Node {
					id := core.Untracked(cx, r).ID
					return core.Group{phone.Hairline(cx, phone.Inset), row("rule-destination-"+id, id, func() string { return OneLine(r().Body) })}
				}),
			}}
		}},
		core.View{Style: core.Style{Gap: 10, Padding: core.Edges{Top: 16, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
			core.Show{When: func() bool { return f.RuleID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "rule-before", Style: core.Style{Gap: 6}, Children: []core.Node{
					phone.Label(reviewdata.Saying(cx, locales.TaskRuleBefore), phone.TypeMeta, colors.Muted, 1), phone.Label(func() string { return f.Current().Body }, phone.TypeBody, colors.Text, 0),
				}}
			}},
			core.Show{When: f.Stale.Get, Then: func(cx *core.Scope) core.Node {
				return phone.Label(reviewdata.Saying(cx, locales.TaskRuleChanged), phone.TypeBody, colors.Danger, 0)
			}},
			phone.Button{TestID: "rule-adopt", Kind: phone.Primary, Text: reviewdata.Saying(cx, locales.TaskRuleAdopt), Disabled: f.Incomplete, OnPress: f.Adopt},
			core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{phone.Halves(cx,
				phone.Button{TestID: "rule-reject", Text: reviewdata.Saying(cx, locales.TaskRuleReject), OnPress: f.Reject},
				phone.Button{TestID: "rule-later", Text: reviewdata.Saying(cx, locales.TaskRuleLater), OnPress: f.Save},
			)}},
		}},
	}}
}
