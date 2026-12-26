package sidebar

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// HostGroupKind is the most urgent of what a host's workspaces wait on, which its name shows while they are folded (tracked).
func HostGroupKind(app *state.AppState, h state.HostGroup) state.AttentionKind {
	kind := state.AttentionIdle
	for _, hw := range h.Workspaces {
		k, _ := app.HostWorkspaceAttention(hw)
		kind = min(kind, k)
	}
	return kind
}

// HostGroupLabel is what assistive technology reads for a host's group.
func HostGroupLabel(cx *core.Scope, h state.HostGroup) string {
	label := h.Name
	if n := len(h.Workspaces); n > 0 {
		label += ", " + strconv.Itoa(n)
	}
	if h.Offline {
		label += ", " + locales.HostDisconnected(cx)
	}
	return label
}
