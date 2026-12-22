//go:build !darwin || ios

package shell

import "github.com/nsgo-dev/nsgo/core"

func cliActivity(*core.Scope) core.Node { return core.Group{} }
