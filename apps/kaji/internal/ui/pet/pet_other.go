//go:build js || ios || android

package pet

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// Supported reports whether this build carries the pet.
const Supported = false

// Run does nothing in a build without the pet.
func Run(*core.Scope, *state.AppState, func()) {}
