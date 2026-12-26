//go:build js

package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func CloudflareView(*core.Scope, *state.AppState) core.Node     { return core.Group{} }
func settingsCloudflare(*core.Scope, *state.AppState) core.Node { return core.Group{} }
