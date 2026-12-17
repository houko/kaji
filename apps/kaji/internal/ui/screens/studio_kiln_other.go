//go:build (!darwin && !windows && !linux) || ios || android

package screens

import "github.com/nsgo-dev/nsgo/core"

func studioKiln(*core.Scope, func(), func() bool, func() string, func(string)) func() core.Node {
	return nil
}
