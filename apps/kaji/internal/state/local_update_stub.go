//go:build js || ios || android

package state

import "github.com/nsgo-dev/nsgo/core"

type LocalUpdate struct{}

func (s *AppState) initLocalUpdate(*core.Scope) {}
func (s *AppState) LocalRevision() string       { return "" }
