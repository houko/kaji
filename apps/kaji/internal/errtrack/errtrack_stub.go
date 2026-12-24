//go:build js || ios || android

package errtrack

import "github.com/nsgo-dev/nsgo/core"

// Supported reports whether this platform's app sends reports: only the desktop one does.
const Supported = false

func Start(*core.Scope)     {}
func Failure(string, error) {}
func stop()                 {}
