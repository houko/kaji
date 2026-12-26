package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RuleScopeText says where a rule applies, a rule of a project with the project's name (tracked).
func RuleScopeText(cx *core.Scope, app *state.AppState, r state.ScopedRule) string {
	if r.Scope == protocol.RuleScopeProject {
		for _, p := range app.Projects.Get() {
			if p.ID == r.Project {
				return p.Name
			}
		}
	}
	return reviewdata.ScopeName(cx, r.Scope)
}

const ruleOfProject = protocol.RuleScopeProject + ":"

// RuleEditor writes the rule that edit holds: a new one, or a change of one that exists, which stays where it applies.
func RuleEditor(cx *core.Scope, app *state.AppState, edit *core.Signal[*state.ScopedRule]) core.Node {
	colors := ui.ColorsOf(cx)
	body, reason, where := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	stale, fresh := core.NewSignal(cx, false), core.NewSignal(cx, true)
	cx.Effect(func() {
		r := edit.Get()
		if r == nil {
			return
		}
		cx.Untrack(func() {
			app.Scope.Batch(func() {
				body.Set(r.Body)
				reason.Set(r.Reason)
				where.Set(protocol.RuleScopeHost)
				stale.Set(false)
				fresh.Set(r.ID == "")
			})
		})
	})
	save := func() {
		r := *edit.GetUntracked()
		if r.ID == "" {
			r.Scope = where.GetUntracked()
			if project, ok := strings.CutPrefix(r.Scope, ruleOfProject); ok {
				r.Scope, r.Project = protocol.RuleScopeProject, project
			}
		}
		r.Body, r.Reason = body.GetUntracked(), reason.GetUntracked()
		if app.WriteRule(r) {
			edit.Set(nil)
		} else {
			stale.Set(true)
		}
	}
	label := func(text func(*core.Scope) string) core.Node {
		return theme.Textf(func() string { return text(cx) }, 12, ui.Medium, colors.Muted)
	}
	return motion.Dialog{
		TestID: "rule-editor",
		Open:   func() bool { return edit.Get() != nil },
		TitleFunc: func() string {
			if fresh.Get() {
				return locales.TaskRuleNew(cx)
			}
			return locales.TaskRuleEdit(cx)
		},
		OnOpenChange: func(on bool, _ base.Reason) {
			if !on {
				edit.Set(nil)
			}
		},
		StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(520), MaxWidth: core.Pct(100), MinWidth: core.Pt(0)}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				label(locales.TaskRuleText),
				ruleText(cx, "rule-editor-body", body, locales.TaskRuleText),
				label(locales.TaskRuleReason),
				ruleText(cx, "rule-editor-reason", reason, locales.TaskRuleReason),
				core.Show{When: fresh.Get, Then: func(cx *core.Scope) core.Node {
					return motion.Select[string]{TestID: "rule-editor-scope", Value: where.Get, LabelFunc: func() string { return locales.TaskRuleScope(cx) }, OnChange: where.Set, OptionsFunc: func() []ui.Option[string] {
						opts := []ui.Option[string]{
							{TestID: "rule-editor-scope-host", Value: protocol.RuleScopeHost, Label: locales.TaskRuleHost(cx)},
							{TestID: "rule-editor-scope-global", Value: protocol.RuleScopeGlobal, Label: locales.TaskRuleGlobal(cx)},
						}
						for _, p := range app.Projects.Get() {
							opts = append(opts, ui.Option[string]{TestID: "rule-editor-scope-" + p.ID, Value: ruleOfProject + p.ID, Label: p.Name})
						}
						return opts
					}}
				}},
				core.Show{When: stale.Get, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.TaskRuleChanged(cx) }, 12, ui.Medium, colors.Text)
				}},
			}},
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6}, Children: []core.Node{
				motion.Action{TestID: "rule-editor-cancel", Variant: ui.ButtonGhost, TextFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() { edit.Set(nil) }},
				motion.Action{TestID: "rule-editor-save", Variant: ui.ButtonPrimary, TextFunc: func() string { return locales.ActionSave(cx) }, Disabled: func() bool { return strings.TrimSpace(body.Get()) == "" }, OnPress: save},
			}},
		},
	}
}
