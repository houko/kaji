package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// savedPromptDetail is a saved prompt's suggestion detail: its title and where it comes from.
func savedPromptDetail(cx *core.Scope, sp protocol.SavedPrompt) string {
	return sp.DisplayTitle() + " · " + state.SavedPromptScopeLabel(cx, sp)
}

// composerPromptItems lists the saved prompts in the send options menu; choosing one runs it in the session on screen, or starts a session with it from a new-session draft, after the form sheet when it has fields.
func composerPromptItems(cx *core.Scope, app *state.AppState, closeMenu func()) core.Node {
	return core.Show{
		When: func() bool { return len(app.Prompts.List.Get()) > 0 && app.SelectedWorkspaceID.Get() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.Group{
				ui.MenuSeparator{},
				ui.MenuLabel{Text: locales.SavedPromptsSection(cx)},
				core.Each(app.Prompts.List.Get, func(sp protocol.SavedPrompt) string { return sp.Name },
					func(cx *core.Scope, item func() protocol.SavedPrompt, _ func() int) core.Node {
						return motion.MenuItem{
							TestID:   "composer-prompt-" + item().Name,
							Icon:     lucide.ScrollText,
							TextFunc: func() string { return item().DisplayTitle() },
							Trailing: theme.Textf(func() string { return "/" + item().Name }, 11.5, ui.Regular, ui.ColorsOf(cx).Faint),
							OnSelect: func() {
								closeMenu()
								app.Prompts.Start(item().Name, state.PromptRun, nil)
							},
						}
					}),
			}
		},
	}
}
