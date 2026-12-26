//go:build !js

package providers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestReadOnlyTurn holds turns in full access to reading in the way each harness offers.
func TestReadOnlyTurn(t *testing.T) {
	req := TurnRequest{Mode: protocol.SessionModeFullAccess, ReadOnly: true, Launch: LaunchOverride{DisallowedTools: []string{"WebSearch"}}}
	args := strings.Join(claudeInteractiveArgs(nil, req, false), " ")
	if !strings.Contains(args, "--disallowedTools WebSearch,Bash,PowerShell,Edit,MultiEdit,Write,NotebookEdit") || !strings.Contains(args, "--permission-mode default") {
		t.Errorf("Claude Code starts with %s", args)
	}
	if len(req.Launch.DisallowedTools) != 1 {
		t.Errorf("the provider's own list became %q", req.Launch.DisallowedTools)
	}
	if got := req.heldMode(); got != protocol.SessionModePlan {
		t.Errorf("Codex and Muse run in mode %q", got)
	}
	for _, c := range []struct {
		name  string
		modes []protocol.SessionMode
		want  string
	}{
		{"with a mode for reading", []protocol.SessionMode{{ID: "yolo"}, {ID: "default"}, {ID: "plan"}}, "plan"},
		{"with a mode that asks", []protocol.SessionMode{{ID: "yolo"}, {ID: "default"}}, "default"},
		{"without modes", nil, "plan"},
	} {
		calls := acpSelectionCalls(&acpSessionState{Modes: c.modes, CurrentModeID: "yolo"}, "s1", req)
		if len(calls) != 1 || calls[0].params["modeId"] != c.want {
			t.Errorf("an ACP agent %s gets %+v, want mode %s", c.name, calls, c.want)
		}
	}
	for id, want := range map[string]string{"pi": "read,grep,find,ls", "omp": "read,grep"} {
		if got := piReadTools(id); got != want {
			t.Errorf("%s gets the tools %q", id, got)
		}
	}
}

// TestReadOnlyTurnRefusesAnACPWrite has an ACP agent ask Kaji to write a file.
func TestReadOnlyTurnRefusesAnACPWrite(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "input.txt"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := writeHelperWrapper(t, "acp")
	p := NewACPProvider(ACPProviderSpec{ID: "cursor", Label: "Cursor", Command: bin, Args: []string{"acp"}}, protocol.ProviderUserConf{BinaryPath: bin})
	sink := newRecordingSink()
	if _, err := p.RunTurn(t.Context(), TurnRequest{Cwd: cwd, Prompt: "check files", Mode: protocol.SessionModeFullAccess, ReadOnly: true}, sink); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sink.assistant, "read=true write=false") {
		t.Errorf("the agent says %q", sink.assistant)
	}
	if _, err := os.Stat(filepath.Join(cwd, "out.txt")); err == nil {
		t.Error("the file was written")
	}
}
