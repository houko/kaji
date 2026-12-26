package screens

import (
	"fmt"
	"sort"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func settingsTaskRules(cx *core.Scope, app *state.AppState) core.Node {
	suggestions := func() []state.RuleSuggestion {
		var list []state.RuleSuggestion
		for _, p := range app.Instructions.Get().Suggestions {
			if p.Host == app.ActiveHostID.Get() {
				list = append(list, p)
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Source < list[j].Source })
		return list
	}
	rules := func() []state.ScopedRule {
		var result []state.ScopedRule
		for _, r := range app.Instructions.Get().Rules {
			if r.Scope == "global" || r.Host == app.ActiveHostID.Get() {
				result = append(result, r)
			}
		}
		return result
	}
	return core.Show{When: func() bool { return len(suggestions())+len(rules()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return motion.FormSection{TitleFunc: func() string { return locales.TaskRuleManage(cx) }, Children: []core.Node{
			core.Each(suggestions, func(p state.RuleSuggestion) string { return p.Source }, func(cx *core.Scope, get func() state.RuleSuggestion, _ func() int) core.Node {
				open := core.NewSignal(cx, false)
				return core.Group([]core.Node{
					motion.Action{Variant: ui.ButtonOutline, TextFunc: func() string { return fmt.Sprintf("%s · %.42s", locales.TaskRuleReview(cx), get().Reason) }, OnPress: func() { open.Set(true) }},
					core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
						return workspace.RuleDialog(cx, app, get(), func() { open.Set(false) })
					}},
				})
			}),
			core.Each(rules, func(r state.ScopedRule) string { return r.ID }, func(cx *core.Scope, get func() state.ScopedRule, _ func() int) core.Node {
				return core.View{Style: core.Style{Gap: 5, Padding: core.All(8), AlignItems: core.AlignStart}, Children: []core.Node{
					theme.Textf(func() string {
						r := get()
						return fmt.Sprintf("%s %s · v%d · %s", r.Scope, r.Project, r.Version, r.Source)
					}, 12, ui.Medium, ui.ColorsOf(cx).Muted),
					reading.Text(cx, app, ui.TextView{MarkdownFunc: func() string { return get().Body }, Selectable: true}),
					motion.Action{Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string {
						if get().Disabled {
							return locales.TaskRuleEnable(cx)
						}
						return locales.TaskRuleDisable(cx)
					}, OnPress: func() { app.ToggleRule(get()) }},
				}}
			}),
		}}
	}}
}
