//go:build (!darwin && !windows && !linux) || ios || android

package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func googleEntry(func()) []core.Node                                 { return nil }
func googleWorkspace(*core.Scope, *state.AppState, func()) core.Node { return core.View{} }
