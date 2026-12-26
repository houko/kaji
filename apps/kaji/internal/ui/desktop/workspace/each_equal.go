package workspace

import (
	"slices"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
)

func equalTerminalTab(a, b state.TerminalTab) bool {
	return a.ID == b.ID &&
		a.Active == b.Active &&
		a.Title == b.Title &&
		slices.EqualFunc(a.Terminals, b.Terminals, workspace.EqualTerminalInfo)
}
