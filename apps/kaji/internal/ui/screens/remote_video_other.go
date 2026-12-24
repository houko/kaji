//go:build js || android

package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// remoteVideo is never shown: this build views a remote desktop as JPEG frames.
func remoteVideo(*core.Scope, *state.AppState, bool) core.Node { return nil }
