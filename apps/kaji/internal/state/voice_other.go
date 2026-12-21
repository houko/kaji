//go:build !(((darwin && !ios) || (linux && !android) || windows) && (amd64 || arm64))

package state

import "github.com/nsgo-dev/nsgo/core"

const LocalVoiceSupported = false

func (s *AppState) initLocalVoice(cx *core.Scope) {}
