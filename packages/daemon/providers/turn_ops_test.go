//go:build !js

package providers

import (
	"context"
	"os/exec"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestApplyTurnEnvAppendsSortedOverrides(t *testing.T) {
	cmd := exec.Command("true")
	cmd.Env = []string{"PATH=/usr/bin", "B=old"}
	applyTurnEnv(cmd, map[string]string{"B": "new", "A": "1"})
	want := []string{"PATH=/usr/bin", "B=old", "A=1", "B=new"}
	if len(cmd.Env) != len(want) {
		t.Fatalf("env = %v", cmd.Env)
	}
	for i := range want {
		if cmd.Env[i] != want[i] {
			t.Fatalf("env = %v, want %v", cmd.Env, want)
		}
	}

	untouched := exec.Command("true")
	applyTurnEnv(untouched, nil)
	if untouched.Env != nil {
		t.Fatalf("empty overrides must keep the inherited environment, got %v", untouched.Env)
	}
}

func TestAskPermissionDetailedFallsBackToDecision(t *testing.T) {
	req := TurnRequest{
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			return protocol.PermissionDeny, nil
		},
	}
	resp, err := req.AskPermissionDetailed(context.Background(), protocol.SessionPermissionRequest{ID: "perm-1", SessionID: "se-1"})
	if err != nil || resp.Decision != protocol.PermissionDeny || resp.PermissionID != "perm-1" {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}

	req.AskPermissionResponse = func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
		return protocol.PermissionResponseRequest{Decision: protocol.PermissionDeny, Message: "no"}, nil
	}
	resp, _ = req.AskPermissionDetailed(context.Background(), protocol.SessionPermissionRequest{})
	if resp.Message != "no" {
		t.Fatalf("detailed callback not preferred: %+v", resp)
	}
}
