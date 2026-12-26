//go:build !js

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A command that waits for the daemon's events must fail when the daemon goes away. It used to wait for events that could no longer come, and file watch ended as if it had been interrupted.
func TestWaitingCommandsFailWhenTheDaemonIsLost(t *testing.T) {
	for _, tc := range []struct {
		name    string
		last    string
		replies map[string]any
		args    []string
	}{
		{
			name: "session move",
			last: protocol.MsgSessionMoveStartReq,
			replies: map[string]any{
				protocol.MsgFetchSessionReq:        protocol.SessionSnapshot{ID: "se-1"},
				protocol.MsgSessionMoveEstimateReq: protocol.SessionMoveEstimate{HostName: "studio"},
				protocol.MsgSessionMoveStartReq:    protocol.SessionMoveSnapshot{ID: "move-1", SessionID: "se-1", Phase: protocol.SessionMoveSending},
			},
			args: []string{"session", "move", "se-1", "--to", "studio"},
		},
		{
			name: "creation status",
			last: protocol.MsgCreationSubscribeReq,
			replies: map[string]any{
				protocol.MsgCreationSubscribeReq: protocol.CreationSubscribeResponse{Snapshot: &protocol.CreationSnapshot{Kind: protocol.CreationKindSession, IdempotencyKey: "key", Phase: protocol.CreationAccepted}},
			},
			args: []string{"creation", "status", "session", "key", "--follow"},
		},
		{
			name: "live mirror",
			last: protocol.MsgMirrorStartReq,
			replies: map[string]any{
				protocol.MsgMirrorStartReq: protocol.MirrorSnapshot{ID: "mirror-1", State: protocol.MirrorSyncing},
			},
			args: []string{"mirror", "se-1", "."},
		},
		{
			name: "file watch",
			last: protocol.MsgFileSubscribeReq,
			replies: map[string]any{
				protocol.MsgFileSubscribeReq: protocol.FileSubscribeResponse{SubscriptionID: "sub-1", Initial: protocol.FileVersion{Status: protocol.FileVersionReady, Path: "a.txt"}},
			},
			args: []string{"file", "watch", "a.txt"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := startScriptedDaemon(t, tc.last, tc.replies)
			done := make(chan error, 1)
			go func() { done <- runCLIError(addr, tc.args...) }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatalf("kaji %v succeeded although the daemon was lost", tc.args)
				}
				if strings.Contains(err.Error(), "unexpected request") {
					t.Fatal(err)
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("kaji %v still waits after the daemon was lost", tc.args)
			}
		})
	}
}

// With --follow the command waits for the creation, so its exit status tells how that ended. Without it the state was asked for, and a failed creation has one.
func TestCreationStatusFollowsToTheOutcome(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgCreationSubscribeReq: protocol.CreationSubscribeResponse{Snapshot: &protocol.CreationSnapshot{Kind: protocol.CreationKindSession, IdempotencyKey: "key", Phase: protocol.CreationFailed, Error: "setup hook failed"}},
	})
	cliFails(t, addr, "setup hook failed", "creation", "status", "session", "key", "--follow")
	runCLICapture(t, addr, "creation", "status", "session", "key")
}
