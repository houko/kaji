//go:build !js

package providers

import (
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// autoMode is Kaji's cross-provider auto permission mode. Providers run it like their default mode, so every tool request still reaches the daemon's permission gate, where auto review decides it (see pkg/daemon/agent/autoreview).
var autoMode = protocol.AgentMode{ID: protocol.AgentModeAuto, Label: "Auto", Description: "Approve safe actions, review the rest, ask only when risky"}

// withAutoMode adds the auto mode to a provider's own mode list, after its default-like mode. A native mode with the same id is replaced: Kaji maps "auto" onto the default mode so its own review applies instead of the harness's. A list without a default-like mode is returned as it is, because auto has no mode to run on there (codex-acp offers read-only, auto and full-access, and its native auto is its ask-before-acting mode).
func withAutoMode(modes []protocol.AgentMode) []protocol.AgentMode {
	if !slices.ContainsFunc(modes, func(m protocol.AgentMode) bool { return IsDefaultLikeMode(m.ID) }) {
		return modes
	}
	out := make([]protocol.AgentMode, 0, len(modes)+1)
	at := -1
	for _, m := range modes {
		if m.ID == protocol.AgentModeAuto {
			continue
		}
		out = append(out, m)
		if at < 0 && IsDefaultLikeMode(m.ID) {
			at = len(out)
		}
	}
	out = append(out[:at], append([]protocol.AgentMode{autoMode}, out[at:]...)...)
	return out
}

// defaultLikeModes are the ids harnesses give their ask-before-acting mode; auto runs on the first one a harness offers.
var defaultLikeModes = protocol.AgentModeAliases(protocol.AgentModeAuto)

// IsDefaultLikeMode reports whether a harness mode id is one auto mode runs on, so a harness reporting it while the agent is in auto mode is not a switch away from auto.
func IsDefaultLikeMode(id string) bool {
	for _, c := range defaultLikeModes {
		if strings.EqualFold(c, id) {
			return true
		}
	}
	return false
}
