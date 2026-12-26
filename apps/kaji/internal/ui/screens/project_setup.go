package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// setupSuggestion offers the command that installs the dependencies of project in its new worktrees while draft, its setup command, is empty. A press fills the draft in; nothing runs and nothing is saved.
func setupSuggestion(cx *core.Scope, app *state.AppState, project func() *protocol.Project, draft *core.Signal[string]) core.Node {
	type subject struct{ id, shared string }
	of := core.NewMemo(cx, func() subject {
		p := project()
		if p == nil || p.WorktreeSetup != "" || !app.ServerInfo.Get().Features.ProjectSetupSuggest {
			return subject{}
		}
		return subject{p.ID, strings.Join(p.SharedPaths, "\n")}
	})
	command := core.NewSignal(cx, "")
	cx.Effect(func() {
		s := of.Get()
		command.Set("")
		cl := app.Client()
		if s.id == "" || cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			// Without an answer there is no suggestion, and the field works as before.
			found, err := cl.SuggestProjectSetup(ctx, s.id)
			if err != nil {
				return
			}
			app.Scope.Post(func() {
				if of.GetUntracked() == s {
					command.Set(found)
				}
			})
		}()
	})
	return core.Show{
		When: func() bool { return command.Get() != "" && strings.TrimSpace(draft.Get()) == "" },
		Then: func(cx *core.Scope) core.Node {
			return motion.Action{
				TestID:    "projects-setup-suggestion",
				TextFunc:  command.Get,
				TextStyle: core.Style{FontFamily: ui.Mono, FontSize: 11.5},
				LabelFunc: func() string { return locales.ProjectsUseSetup(cx) + ": " + command.Get() },
				Variant:   ui.ButtonGhost,
				Size:      ui.SizeSmall,
				Style:     core.Style{AlignSelf: core.AlignStart, MaxWidth: core.Pct(100)},
				OnPress:   func() { draft.Set(command.GetUntracked()) },
			}
		},
	}
}
