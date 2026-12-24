package workspace

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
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
		if a := app.Agent(id()); a != nil {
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
				all := func() []briefPart { return slices.Concat(ruleParts(cx, rules()), parts()) }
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

// briefPart is one titled text of what an agent was told at its start.
type briefPart struct{ Key, Title, Body string }

func ruleParts(cx *core.Scope, rules []protocol.AppliedRule) []briefPart {
	var parts []briefPart
	for _, r := range rules {
		parts = append(parts, briefPart{Key: "rule:" + r.ID, Title: fmt.Sprintf("%s · v%d · %s", scopeName(cx, r.Scope), r.Version, r.Source), Body: r.Body})
	}
	return parts
}

// hasBrief reports whether agent id may have been told more than its task rules, which its host can say: another agent or a profile started it.
func hasBrief(app *state.AppState, id string) bool {
	a := app.Agent(id)
	return a != nil && (a.ParentAgentID != "" || a.ProfileID != "") && app.ServerInfo.Get().Features.AgentBrief
}

// briefParts asks agent id's host what the agent was told besides its task rules. note is a line under them: why they are missing, or that the provider reads files of its own.
func briefParts(cx *core.Scope, app *state.AppState, id string) (parts func() []briefPart, note func() string) {
	brief, failed := core.NewSignal(cx, (*protocol.AgentBrief)(nil)), core.NewSignal(cx, "")
	if cl := app.Client(); cl != nil && core.Untracked(cx, func() bool { return app.ServerInfo.Get().Features.AgentBrief }) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			b, err := cl.AgentBrief(ctx, id)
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
			if a := app.Agent(id); a != nil && a.ProfileName != "" {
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

func ruleReviewButton(cx *core.Scope, app *state.AppState, id func() string, row func() protocol.TimelineRow) core.Node {
	open := core.NewSignal(cx, false)
	return core.Group([]core.Node{
		motion.IconButton{TestID: "rule-review", Size: 24, Icon: lucide.BookOpen, LabelFunc: func() string { return locales.TaskRuleReview(cx) }, OnPress: func() { open.Set(true) }},
		core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
			p, ok := suggestionFor(app, id(), row())
			if !ok {
				return core.Group(nil)
			}
			return RuleDialog(cx, app, p, func() { open.Set(false) })
		}},
	})
}

// suggestionFor is the rule under review that row of agent id gave rise to, or a new one with row's text as its reason. It is false for an agent that is gone.
func suggestionFor(app *state.AppState, id string, row protocol.TimelineRow) (state.RuleSuggestion, bool) {
	key := app.RuleOrigin(id, row.Sequence)
	p, ok := app.Instructions.GetUntracked().Suggestions[key]
	if ok {
		return p, true
	}
	a := app.Agent(id)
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

func RuleDialog(cx *core.Scope, app *state.AppState, p state.RuleSuggestion, close func()) core.Node {
	colors := ui.ColorsOf(cx)
	reason, body := core.NewSignal(cx, p.Reason), core.NewSignal(cx, p.Body)
	scope, ruleID := core.NewSignal(cx, p.Scope), core.NewSignal(cx, p.RuleID)
	stale := core.NewSignal(cx, false)
	value := func() state.RuleSuggestion {
		v := p
		v.Scope = scope.GetUntracked()
		v.RuleID = ruleID.GetUntracked()
		v.Reason = reason.GetUntracked()
		v.Body = body.GetUntracked()
		return v
	}
	save := func() {
		if app.SaveSuggestion(value()) {
			close()
		}
	}
	current := func() state.ScopedRule {
		for _, r := range app.Instructions.Get().Rules {
			if r.ID == ruleID.Get() {
				return r
			}
		}
		return state.ScopedRule{}
	}
	return motion.Dialog{TestID: "rule-dialog", Open: func() bool { return true }, TitleFunc: func() string { return locales.TaskRuleReview(cx) }, OnOpenChange: func(on bool, _ base.Reason) {
		if !on {
			save()
		}
	},
		StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(570), MaxWidth: core.Pct(100), MinWidth: core.Pt(0)}
		},
		Children: []core.Node{
			core.Scroll{Style: core.Style{MaxHeight: core.Pt(440)}, Children: []core.Node{core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				theme.Textf(func() string { return locales.TaskRuleReason(cx) }, 12, ui.Medium, colors.Muted),
				ruleText(cx, "rule-reason", reason, locales.TaskRuleReason),
				motion.Select[string]{TestID: "rule-scope", Value: scope.Get, LabelFunc: func() string { return locales.TaskRuleScope(cx) }, OptionsFunc: func() []ui.Option[string] {
					opts := []ui.Option[string]{{Value: "", Label: locales.TaskRuleScope(cx)}}
					for _, sc := range []string{"project", "host", "global"} {
						if sc != "project" || p.Project != "" {
							opts = append(opts, ui.Option[string]{TestID: "rule-scope-" + sc, Value: sc, Label: scopeName(cx, sc)})
						}
					}
					return opts
				}, OnChange: func(sc string) { scope.Set(sc); ruleID.Set(""); p.Version = 0; stale.Set(false) }},
				motion.Select[string]{TestID: "rule-destination", Value: ruleID.Get, LabelFunc: func() string { return locales.TaskRuleManage(cx) }, OptionsFunc: func() []ui.Option[string] {
					opts := []ui.Option[string]{{Value: "", Label: locales.TaskRuleNew(cx)}}
					for _, r := range app.Instructions.Get().Rules {
						if !r.Disabled && r.Scope == scope.Get() && (r.Scope == "global" || r.Host == p.Host && (r.Scope == "host" || r.Project == p.Project)) {
							opts = append(opts, ui.Option[string]{Value: r.ID, Label: fmt.Sprintf("v%d · %.42s", r.Version, r.Body)})
						}
					}
					return opts
				}, OnChange: func(id string) { ruleID.Set(id); p.Version = current().Version; stale.Set(false) }},
				core.Show{When: func() bool { return ruleID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.TaskRuleBefore(cx) + "  − " + current().Body }, 13, ui.Regular, colors.Muted)
				}},
				theme.Textf(func() string { return locales.TaskRuleBody(cx) + "  +" }, 12, ui.Medium, colors.Text),
				ruleText(cx, "rule-body", body, locales.TaskRuleBody),
				core.Show{When: stale.Get, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.TaskRuleChanged(cx) }, 12, ui.Medium, colors.Text)
				}},
			}}}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap}, Children: []core.Node{
				motion.Action{TestID: "rule-reject", Variant: ui.ButtonGhost, TextFunc: func() string { return locales.TaskRuleReject(cx) }, OnPress: func() {
					if _, ok := app.Instructions.GetUntracked().Suggestions[p.Source]; !ok || app.ReviewSuggestion(p.Source, false) {
						close()
					}
				}},
				motion.Action{TestID: "rule-later", Variant: ui.ButtonOutline, TextFunc: func() string { return locales.TaskRuleLater(cx) }, OnPress: save},
				motion.Action{TestID: "rule-adopt", TextFunc: func() string { return locales.TaskRuleAdopt(cx) }, Disabled: func() bool {
					return strings.TrimSpace(body.Get()) == "" || strings.TrimSpace(reason.Get()) == "" || scope.Get() == ""
				}, OnPress: func() {
					if app.SaveSuggestion(value()) && app.ReviewSuggestion(p.Source, true) {
						close()
					} else {
						stale.Set(true)
					}
				}},
			}},
		}}
}

func ruleText(cx *core.Scope, id string, s *core.Signal[string], label func(*core.Scope) string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Input{TestID: id, Value: s.Get, OnChange: s.Set, LabelFunc: func() string { return label(cx) }, Multiline: true, Style: core.Style{Height: core.Pt(84), Padding: core.All(8), CornerRadius: 7, FontSize: 14, TextAlignVertical: core.TextAlignVerticalTop}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text(), Background: colors.Inset()} }}
}
