//go:build (!darwin && !windows && !linux) || ios || android

package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func studioKiln(*core.Scope, *state.AppState, func(), func() bool, func() string, func(string)) func() core.Node {
	return nil
}
