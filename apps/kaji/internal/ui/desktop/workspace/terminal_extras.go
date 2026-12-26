package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// terminalRenameDialog renames terminal id while there is one (Paseo terminal.rename).
func terminalRenameDialog(cx *core.Scope, app *state.AppState, id, draft *core.Signal[string]) core.Node {
	submit := func() {
		title := strings.TrimSpace(draft.GetUntracked())
		if title == "" {
			return
		}
		app.RenameTerminal(id.GetUntracked(), title)
		id.Set("")
	}
	return motion.Dialog{
		TestID:    "terminal-rename-dialog",
		Open:      func() bool { return id.Get() != "" },
		TitleFunc: func() string { return locales.TerminalRename(cx) },
		OnOpenChange: func(v bool, _ base.Reason) {
			if !v {
				id.Set("")
			}
		},
		OnConfirm: submit,
		Children: []core.Node{
			core.View{
				Style: core.Style{MinWidth: core.Pt(300)},
				Children: []core.Node{
					motion.Input{
						TestID:    "terminal-rename-input",
						Value:     draft.Get,
						OnChange:  draft.Set,
						OnSubmit:  func(string) { submit() },
						AutoFocus: true,
						LabelFunc: func() string { return locales.TerminalName(cx) },
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonSecondary,
				OnPress:  func() { id.Set("") },
			},
			motion.Action{
				TestID:   "terminal-rename-submit",
				TextFunc: func() string { return locales.TerminalRename(cx) },
				Variant:  ui.ButtonPrimary,
				Disabled: func() bool { return strings.TrimSpace(draft.Get()) == "" },
				OnPress:  submit,
			},
		},
	}
}

// terminalProfileMenu launches a terminal from one of the daemon's terminal profiles; it shows only when there is more than the default.
func terminalProfileMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	return core.Show{
		When: func() bool { return len(app.TerminalProfiles()) > 1 },
		Then: func(cx *core.Scope) core.Node {
			return motion.Menu{
				TestID:       "btn-new-terminal-profile",
				Open:         open.Get,
				OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
				LabelFunc:    func() string { return locales.TerminalNewFromProfile(cx) },
				Trigger: ui.Button{
					Icon:    lucide.ChevronDown,
					Variant: ui.ButtonOutline,
					Size:    ui.SizeSmall,
				},
				Children: []core.Node{
					core.Each(app.TerminalProfiles, func(p protocol.TerminalProfile) string { return p.ID },
						func(cx *core.Scope, item func() protocol.TerminalProfile, _ func() int) core.Node {
							return motion.MenuItem{
								TestID:   "terminal-profile-" + item().ID,
								TextFunc: func() string { return workspace.ProfileLabel(item()) },
								Icon:     lucide.Terminal,
								OnSelect: func() {
									open.Set(false)
									app.CreateAndAttachTerminalWithProfile(item().ID)
								},
							}
						}),
				},
			}
		},
	}
}
