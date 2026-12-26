//go:build !js

package mcp

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReportProgressTool(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	snap, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, snap.ID)
	if got := cs.InitializeResult().Instructions; !strings.Contains(got, reportProgressTool) {
		t.Errorf("the instructions do not ask for reports: %q", got)
	}
	var got protocol.SessionProgress
	call(t, cs, reportProgressTool, map[string]any{"phase": "blocked", "step": 2, "steps": 4, "needs": []map[string]any{{"kind": "credentials", "text": "a staging key"}}}, &got)
	if got.Phase != protocol.PhaseBlocked || got.Steps != 4 || len(got.Needs) != 1 {
		t.Fatalf("progress = %+v", got)
	}
	call(t, cs, reportProgressTool, map[string]any{"activity": "Waiting"}, &got)
	if now, _ := am.Get(snap.ID); len(now.Progress.Needs) != 1 || now.Progress.Activity != "Waiting" {
		t.Errorf("a report without needs changed them: %+v", now.Progress)
	}
	call(t, cs, reportProgressTool, map[string]any{"needs": []any{}}, nil)
	if now, _ := am.Get(snap.ID); len(now.Progress.Needs) != 0 {
		t.Errorf("an empty list did not clear the needs: %+v", now.Progress)
	}
	if msg := callErr(t, cs, reportProgressTool, map[string]any{"phase": "nearly"}); !strings.Contains(msg, "investigating") {
		t.Errorf("error = %q", msg)
	}

	// Only a session has progress of its own, and one that cannot report is not asked to.
	if got := connect(t, srv, "").InitializeResult().Instructions; got != "" {
		t.Errorf("an outside client is asked to report: %q", got)
	}
	off, am, _ := newTestServer(t, protocol.DaemonConfig{DisabledKajiToolGroups: []string{protocol.KajiToolGroupOrchestration}})
	if snap, err = am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}}); err != nil {
		t.Fatal(err)
	}
	if got := connect(t, off, snap.ID).InitializeResult().Instructions; got != "" {
		t.Errorf("a session without the tool is asked to report: %q", got)
	}
}
