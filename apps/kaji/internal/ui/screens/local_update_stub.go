//go:build js || ios || android

package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func localUpdateRow(*core.Scope, *state.AppState) core.Node { return core.Group{} }
