package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// runningPlaceholder says what the keys do with a message while a session of providerID runs its turn: Return queues it, unless the "Press Enter to send" setting makes it start a line, and another key steers the turn where the provider can take a message into it.
func runningPlaceholder(cx *core.Scope, app *state.AppState, providerID string) string {
	enter, alternate := cx.KeyLabel("enter"), shortcuts.Display(cx, app.Shell.ShortcutCombo("composer.send.alternate"))
	p := app.ProviderByID(providerID)
	steers := p != nil && p.Steers
	if !app.EnterToSend.Get() {
		switch {
		case alternate == "":
			return locales.ComposerPlaceholder(cx)
		case steers:
			return locales.ComposerSteers(cx, alternate)
		}
		return locales.ComposerQueues(cx, alternate)
	}
	if !steers || alternate == "" {
		return locales.ComposerQueues(cx, enter)
	}
	return locales.ComposerQueuesOrSteers(cx, enter, alternate)
}
