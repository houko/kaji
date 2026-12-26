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
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func ruleBasis(cx *core.Scope, app *state.AppState, id func() string) core.Node {
	open := core.NewSignal(cx, false)
	rules := func() []protocol.AppliedRule {
		if a := app.Session(id()); a != nil {
			return a.Rules
		}
		return nil
	}
	return core.Show{When: func() bool { return len(rules()) > 0 || HasBrief(app, id()) }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 6, AlignItems: core.AlignStart}, Children: []core.Node{
			motion.Action{TestID: "task-basis", Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string {
				if n := len(rules()); n > 0 {
					return fmt.Sprintf("%s · %d", locales.TaskRuleBasis(cx), n)
				}
				return locales.TaskRuleBasis(cx)
			}, OnPress: func() { open.Set(!open.GetUntracked()) }},
			core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
				parts, note := BriefParts(cx, app, id())
				all := func() []BriefPart { return slices.Concat(RuleParts(cx, app, rules()), parts()) }
				return core.View{TestID: "task-basis-content", Style: core.Style{Gap: 10}, Children: []core.Node{
					core.Each(all, func(p BriefPart) string { return p.Key }, func(cx *core.Scope, get func() BriefPart, _ func() int) core.Node {
						return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
							theme.Textf(func() string { return get().Title }, 12, ui.Medium, ui.ColorsOf(cx).Muted),
							reading.Text(cx, app, ui.TextView{MarkdownFunc: func() string { return get().Body }, Selectable: true}),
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

// BriefPart is one titled text of what a session was told at its start.
type BriefPart struct{ Key, Title, Body string }

func RuleParts(cx *core.Scope, app *state.AppState, rules []protocol.AppliedRule) []BriefPart {
	var parts []BriefPart
	for _, r := range rules {
		title := []string{reviewdata.ScopeName(cx, r.Scope), fmt.Sprintf("v%d", r.Version)}
		if r.Source != "" {
			title = append(title, r.Source)
		}
		if author := app.RuleAuthor(r, locales.TaskRuleOwner(cx)); author != "" {
			title = append(title, locales.TaskRuleAuthor(cx, author))
		}
		parts = append(parts, BriefPart{Key: "rule:" + r.ID, Title: strings.Join(title, " · "), Body: r.Body})
	}
	return parts
}

// HasBrief reports whether session id may have been told more than its task rules, which its host can say: another session or a profile started it.
func HasBrief(app *state.AppState, id string) bool {
	a := app.Session(id)
	return a != nil && (a.ParentSessionID != "" || a.ProfileID != "") && app.ServerInfo.Get().Features.SessionBrief
}

// BriefParts asks session id's host what the session was told besides its task rules. note is a line under them: why they are missing, or that the provider reads files of its own.
func BriefParts(cx *core.Scope, app *state.AppState, id string) (parts func() []BriefPart, note func() string) {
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
	parts = func() []BriefPart {
		b := brief.Get()
		if b == nil {
			return nil
		}
		var out []BriefPart
		if b.Instructions != "" {
			title := locales.TaskBriefInstructions(cx)
			if a := app.Session(id); a != nil && a.ProfileName != "" {
				title += " · " + a.ProfileName
			}
			out = append(out, BriefPart{Key: "instructions", Title: title, Body: b.Instructions})
		}
		if len(b.McpServers) > 0 {
			out = append(out, BriefPart{Key: "mcp", Title: locales.TaskBriefMcp(cx), Body: strings.Join(b.McpServers, ", ")})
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
		p, ok := SuggestionFor(app, id(), row())
		if !ok {
			return core.Group(nil)
		}
		return RuleDialog(cx, app, p, func() { open.Set(false) })
	}}
}

// SuggestionFor is the rule under review that row of session id gave rise to, or a new one with row's text as its reason. It is false for a session that is gone.
func SuggestionFor(app *state.AppState, id string, row protocol.TimelineRow) (state.RuleSuggestion, bool) {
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

func NewRuleForm(cx *core.Scope, app *state.AppState, p state.RuleSuggestion, close func()) *reviewdata.RuleForm {
	return &reviewdata.RuleForm{Cx: cx, App: app, Suggestion: p, Close: close, Reason: core.NewSignal(cx, p.Reason), Body: core.NewSignal(cx, p.Body),
		Scope: core.NewSignal(cx, p.Scope), RuleID: core.NewSignal(cx, p.RuleID), Stale: core.NewSignal(cx, false)}
}

// RuleDialog reviews p before it becomes a rule. Closing it keeps p for later.
func RuleDialog(cx *core.Scope, app *state.AppState, p state.RuleSuggestion, close func()) core.Node {
	f := NewRuleForm(cx, app, p, close)
	if cx.Env().Idiom() == core.IdiomPhone {
		return reviewui.RuleSheet(cx, f, func() bool { return true })
	}
	colors := ui.ColorsOf(cx)
	return motion.Dialog{TestID: "rule-dialog", Open: func() bool { return true }, TitleFunc: func() string { return locales.TaskRuleReview(cx) }, OnOpenChange: func(on bool, _ base.Reason) {
		if !on {
			f.Save()
		}
	},
		StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(570), MaxWidth: core.Pct(100), MinWidth: core.Pt(0)}
		},
		Children: []core.Node{
			core.Scroll{Style: core.Style{MaxHeight: core.Pt(440)}, Children: []core.Node{core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				theme.Textf(func() string { return locales.TaskRuleReason(cx) }, 12, ui.Medium, colors.Muted),
				ruleText(cx, "rule-reason", f.Reason, locales.TaskRuleReason),
				motion.Select[string]{TestID: "rule-scope", Value: f.Scope.Get, LabelFunc: func() string { return locales.TaskRuleScope(cx) }, OptionsFunc: func() []ui.Option[string] {
					opts := []ui.Option[string]{{Value: "", Label: locales.TaskRuleScope(cx)}}
					for _, sc := range f.Scopes() {
						opts = append(opts, ui.Option[string]{TestID: "rule-scope-" + sc, Value: sc, Label: reviewdata.ScopeName(cx, sc)})
					}
					return opts
				}, OnChange: f.PickScope},
				motion.Select[string]{TestID: "rule-destination", Value: f.RuleID.Get, LabelFunc: func() string { return locales.TaskRuleManage(cx) }, OptionsFunc: func() []ui.Option[string] {
					opts := []ui.Option[string]{{Value: "", Label: locales.TaskRuleNew(cx)}}
					for _, r := range f.Rules() {
						opts = append(opts, ui.Option[string]{Value: r.ID, Label: fmt.Sprintf("v%d · %.42s", r.Version, r.Body)})
					}
					return opts
				}, OnChange: f.PickRule},
				core.Show{When: func() bool { return f.RuleID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.TaskRuleBefore(cx) + "  − " + f.Current().Body }, 13, ui.Regular, colors.Muted)
				}},
				theme.Textf(func() string { return locales.TaskRuleBody(cx) + "  +" }, 12, ui.Medium, colors.Text),
				ruleText(cx, "rule-body", f.Body, locales.TaskRuleBody),
				core.Show{When: f.Stale.Get, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.TaskRuleChanged(cx) }, 12, ui.Medium, colors.Text)
				}},
			}}}},
			core.View{Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap}, Children: []core.Node{
				motion.Action{TestID: "rule-reject", Variant: ui.ButtonGhost, TextFunc: func() string { return locales.TaskRuleReject(cx) }, OnPress: f.Reject},
				motion.Action{TestID: "rule-later", Variant: ui.ButtonOutline, TextFunc: func() string { return locales.TaskRuleLater(cx) }, OnPress: f.Save},
				motion.Action{TestID: "rule-adopt", TextFunc: func() string { return locales.TaskRuleAdopt(cx) }, Disabled: f.Incomplete, OnPress: f.Adopt},
			}},
		}}
}

func ruleText(cx *core.Scope, id string, s *core.Signal[string], label func(*core.Scope) string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Input{TestID: id, Value: s.Get, OnChange: s.Set, LabelFunc: func() string { return label(cx) }, Multiline: true, Style: core.Style{Height: core.Pt(84), Padding: core.All(8), CornerRadius: 7, FontSize: 14, TextAlignVertical: core.TextAlignVerticalTop}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text(), Background: colors.Inset()} }}
}
