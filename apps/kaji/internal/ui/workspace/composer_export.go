package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// DispatchCompletions are the "@" list and the other trigger lists of Home's dispatch bar, built from the workspace composer's completions (completions) over what a task in a project not opened yet can reference: other sessions after "@" and the host's skills after "$".
func DispatchCompletions(cx *core.Scope, app *state.AppState) (func(query string) []chat.Suggestion, []chat.Trigger) {
	rows := func(trigger string) func(query string) []chat.Suggestion {
		return func(query string) []chat.Suggestion {
			src := completionSources{Sessions: app.SessionRefCandidates, Skills: app.Skills.GetUntracked()}
			var out []chat.Suggestion
			for _, c := range completions(trigger, query, src) {
				out = append(out, c.suggestion(cx))
			}
			return out
		}
	}
	return rows(triggerMention), []chat.Trigger{
		{Text: triggerSkill, Label: locales.ComposerSuggestSkills(cx), Suggest: rows(triggerSkill)},
	}
}
