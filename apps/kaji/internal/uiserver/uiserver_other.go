//go:build !darwin || ios

package uiserver

import "github.com/nsgo-dev/nsgo/core"

// Start does nothing: kaji ui is for macOS.
func Start(*core.Scope) {}

// Window does nothing: kaji ui is for macOS.
func Window(*core.Scope) {}
