package screens

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// settingsTaskRules lists the rules that new sessions of the active host are told, and the suggestions that wait for a review.
func settingsTaskRules(cx *core.Scope, app *state.AppState) core.Node {
	edit := core.NewSignalFunc(cx, (*state.ScopedRule)(nil), nil)
	ask := core.NewSignalFunc(cx, (*settingsQuestion)(nil), nil)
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
	return core.Group{
		motion.FormSection{TestID: "settings-rules", TitleFunc: func() string { return locales.TaskRuleManage(cx) }, Children: []core.Node{
			settingItem(cx, app, "rules", core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Padding: core.Symmetric(10, 12)},
				Children: []core.Node{motion.Action{
					TestID:   "settings-rule-new",
					TextFunc: func() string { return locales.TaskRuleNew(cx) },
					Icon:     lucide.Plus,
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					OnPress:  func() { edit.Set(&state.ScopedRule{}) },
				}},
			}),
			core.Each(suggestions, func(p state.RuleSuggestion) string { return p.Source }, func(cx *core.Scope, get func() state.RuleSuggestion, _ func() int) core.Node {
				open := core.NewSignal(cx, false)
				return core.Group([]core.Node{
					motion.Action{Variant: ui.ButtonOutline, TextFunc: func() string { return fmt.Sprintf("%s · %.42s", locales.TaskRuleReview(cx), get().Reason) }, OnPress: func() { open.Set(true) }},
					core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
						return workspace.RuleDialog(cx, app, get(), func() { open.Set(false) })
					}},
				})
			}),
			core.Each(app.Rules, func(r state.ScopedRule) string { return r.ID }, func(cx *core.Scope, get func() state.ScopedRule, _ func() int) core.Node {
				id := core.Untracked(cx, get).ID
				locked := func() bool { return !app.CanChangeRule(get()) }
				return motion.FormRow{
					TestID:    "settings-rule-" + id,
					TitleFunc: func() string { return get().Body },
					DetailFunc: func() string {
						r := get()
						parts := []string{workspace.RuleScopeText(cx, app, r)}
						if author := app.RuleAuthor(r.AppliedRule, locales.TaskRuleOwner(cx)); author != "" {
							parts = append(parts, locales.TaskRuleAuthor(cx, author))
						}
						if r.Reason != "" {
							parts = append(parts, r.Reason)
						}
						if app.KeepsRules() && !app.RuleKept(id) {
							parts = append(parts, locales.TaskRuleAppOnly(cx))
						}
						return strings.Join(parts, " · ")
					},
					Control: core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
						core.Show{When: func() bool { return !locked() }, Then: func(cx *core.Scope) core.Node {
							return core.Group{
								motion.IconButton{TestID: "settings-rule-edit-" + id, Icon: lucide.Pencil, Size: 28, LabelFunc: func() string { return locales.TaskRuleEdit(cx) }, OnPress: func() {
									r := get()
									edit.Set(&r)
								}},
								motion.IconButton{TestID: "settings-rule-delete-" + id, Icon: lucide.Trash, Size: 28, LabelFunc: func() string { return locales.ActionDelete(cx) }, OnPress: func() {
									r := get()
									ask.Set(&settingsQuestion{Title: locales.TaskRuleDeleteTitle(cx), Text: r.Body, Action: locales.ActionDelete(cx), Go: func() { app.DeleteRule(r) }})
								}},
							}
						}},
						motion.Switch{TestID: "settings-rule-on-" + id, Checked: func() bool { return !get().Disabled }, Disabled: locked, LabelFunc: func() string { return locales.TaskRuleEnable(cx) }, OnChange: func(bool) { app.ToggleRule(get()) }},
					}},
				}
			}),
		}},
		workspace.RuleEditor(cx, app, edit),
		settingsAsk(cx, "settings-rule-delete", ask),
	}
}
