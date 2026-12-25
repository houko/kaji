//go:build !js

package mcp

import (
	"context"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestScheduleNotifyTool(t *testing.T) {
	srv, am, ops := newTestServer(t, protocol.DaemonConfig{})
	ag, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Notified bool   `json:"notified"`
		RunID    string `json:"runId"`
	}
	call(t, connect(t, srv, ag.ID), "schedule_notify", map[string]any{"message": "CI is red on main"}, &out)
	if !out.Notified || out.RunID != "run-1" || len(ops.notified) != 1 || ops.notified[0] != ag.ID+": CI is red on main" {
		t.Fatalf("notify: %+v %v", out, ops.notified)
	}

	res, err := connect(t, srv, "").CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "schedule_notify", Arguments: map[string]any{"message": "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("schedule_notify without a calling session should fail")
	}
}

func TestScheduleToolsPreRunAndSilent(t *testing.T) {
	srv, am, ops := newTestServer(t, protocol.DaemonConfig{})
	ag, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, srv, ag.ID)

	var sc protocol.Schedule
	call(t, cs, "create_schedule", map[string]any{"every": "30m", "prompt": "Fix CI when it is red", "preRun": "./ci-red.sh", "preRunTimeout": "2m"}, &sc)
	if sc.PreRun == nil || sc.PreRun.Command != "./ci-red.sh" || sc.PreRun.TimeoutMs != 120000 || !sc.Silent {
		t.Fatalf("a gated schedule should default to silent: %+v %+v", sc, sc.PreRun)
	}
	var updated protocol.Schedule
	call(t, cs, "update_schedule", map[string]any{"id": sc.ID, "preRun": "", "silent": false}, &updated)
	if updated.PreRun != nil || updated.Silent || ops.schedules[0].PreRun != nil {
		t.Fatalf("update did not clear the gate and silence: %+v", updated)
	}

	ops.schedules = nil
	var explicit protocol.Schedule
	call(t, cs, "create_schedule", map[string]any{"every": "1h", "prompt": "Report", "silent": true}, &explicit)
	if explicit.PreRun != nil || !explicit.Silent {
		t.Fatalf("explicit silent: %+v", explicit)
	}
	var beat protocol.Schedule
	call(t, cs, "create_heartbeat", map[string]any{"every": "15m", "prompt": "Review new comments", "preRun": "./has-comments.sh"}, &beat)
	if beat.TargetSessionID != ag.ID || beat.PreRun == nil || beat.PreRun.Command != "./has-comments.sh" || !beat.Silent {
		t.Fatalf("a gated heartbeat should default to silent: %+v %+v", beat, beat.PreRun)
	}
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "create_schedule", Arguments: map[string]any{"every": "1h", "prompt": "x", "preRunTimeout": "2m"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("a pre-run timeout without a command should fail")
	}
}
