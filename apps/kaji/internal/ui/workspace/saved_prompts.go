package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// savedPromptDetail is a saved prompt's suggestion detail: its title and where it comes from.
func savedPromptDetail(cx *core.Scope, sp protocol.SavedPrompt) string {
	return sp.DisplayTitle() + " · " + state.SavedPromptScopeLabel(cx, sp)
}
