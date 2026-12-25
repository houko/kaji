//go:build !js

package providers

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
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
	// codex-acp has no default-like mode; its native auto is its ask mode and stays, and Kaji's auto selects it.
	codexACP := []protocol.AgentMode{{ID: "read-only"}, {ID: "auto", Label: "Native auto"}, {ID: "full-access"}}
	if got := withAutoMode(codexACP); len(got) != 3 || got[1].Label != "Native auto" {
		t.Fatalf("withAutoMode without a default-like mode = %+v, want the list unchanged", got)
	}
	if got := acpModeAlias(&acpSessionState{Modes: codexACP}, protocol.AgentModeAuto); got != "auto" {
		t.Fatalf("auto on codex-acp mapped to %q, want its native auto", got)
	}
	if got := acpModeAlias(&acpSessionState{Modes: []protocol.AgentMode{{ID: "yolo"}, {ID: "plan"}}}, protocol.AgentModeAuto); got != "" {
		t.Fatalf("auto on an agent without an ask mode mapped to %q, want no switch", got)
	}
	for _, m := range defaultModes() {
		if m.ID == protocol.AgentModeAuto {
			return
		}
	}
	t.Fatal("defaultModes lacks auto")
}

// What a client resolves a generic mode to must be what the provider runs it as.
func TestGenericModesResolveAsProvidersRunThem(t *testing.T) {
	for _, mode := range []string{protocol.AgentModeDefault, protocol.AgentModePlan, protocol.AgentModeFullAccess} {
		if got, want := protocol.ResolveAgentMode(museModes, mode), museApprovalMode(mode); got != want {
			t.Errorf("Muse: %s resolves to %q, but runs as %q", mode, got, want)
		}
		native := []protocol.AgentMode{{ID: "agent"}, {ID: "plan"}, {ID: "yolo"}}
		if got, want := protocol.ResolveAgentMode(withAutoMode(native), mode), acpModeAlias(&acpSessionState{Modes: native}, mode); got != want || got == "" {
			t.Errorf("ACP: %s resolves to %q, but runs as %q", mode, got, want)
		}
	}
}
