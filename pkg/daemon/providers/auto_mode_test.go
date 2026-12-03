//go:build !js

package providers

import (
	"testing"

	"github.com/yldm/kaji/pkg/protocol"
)

func TestAutoModeRunsOnTheAgentDefaultMode(t *testing.T) {
	st := &acpSessionState{Modes: []protocol.AgentMode{{ID: "auto"}, {ID: "code"}, {ID: "yolo"}}}
	if got := acpModeAlias(st, protocol.AgentModeAuto); got != "code" {
		t.Fatalf("auto mapped to %q, want the agent's default-like mode, never its native auto", got)
	}
	calls := acpSelectionCalls(&acpSessionState{}, "s1", TurnRequest{Mode: protocol.AgentModeAuto})
	if len(calls) != 0 {
		t.Fatalf("an agent without modes must not be switched to a native auto: %+v", calls)
	}

	modes := withAutoMode([]protocol.AgentMode{{ID: "auto", Label: "Native auto"}, {ID: "build"}, {ID: "plan"}})
	if len(modes) != 3 || modes[0].ID != "build" || modes[1] != autoMode || modes[2].ID != "plan" {
		t.Fatalf("withAutoMode = %+v", modes)
	}
	if got := withAutoMode(nil); got != nil {
		t.Fatalf("withAutoMode(nil) = %+v", got)
	}
	for _, m := range defaultModes() {
		if m.ID == protocol.AgentModeAuto {
			return
		}
	}
	t.Fatal("defaultModes lacks auto")
}
