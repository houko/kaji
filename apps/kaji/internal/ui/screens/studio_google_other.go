//go:build (!darwin && !windows && !linux) || ios || android

package screens

import "github.com/nsgo-dev/nsgo/core"

func googleEntry(func()) []core.Node                { return nil }
func googleWorkspace(*core.Scope, func()) core.Node { return core.View{} }
