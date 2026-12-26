package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// inboxSectionTitle names a group of the list grouped by status.
func inboxSectionTitle(cx *core.Scope, name string) string {
	switch name {
	case state.InboxDrafts:
		return locales.InboxDrafts(cx)
	case state.InboxPinned:
		return locales.ShellPinned(cx)
	case state.InboxNeedsYou:
		return locales.InboxNeedsYou(cx)
	case state.InboxFailed:
		return locales.AttentionFailed(cx)
	case state.InboxReady:
		return locales.HomeReady(cx)
	case state.InboxWorking:
		return locales.InboxWorking(cx)
	case state.InboxSnoozed:
		return locales.InboxSnoozed(cx)
	}
	return locales.InboxDone(cx)
}

// snoozeSubmenu is the row context menu's Snooze entry.
func snoozeSubmenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	return motion.Submenu{
		TestID:   "ws-menu-snooze-" + item().ID,
		Text:     locales.InboxSnooze(cx),
		Icon:     lucide.AlarmClock,
		Back:     locales.ShellBack(cx),
		Children: []core.Node{shellkit.SnoozeItems(cx, app, item, nil, nil)},
	}
}
