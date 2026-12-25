//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestHostSyncRefusesMissingSourceAndUnknownDirection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	here, there := startTestDaemon(t, t.TempDir()), startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: here.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	host, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Peer", URL: there.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	full, typo := t.TempDir(), filepath.Join(t.TempDir(), "typo")
	writeT(t, full, "p1", "1")
	for _, tc := range []struct{ source, target, direction, want string }{
		{typo, full, "push", "not found"},
		{full, typo, "pull", "not found on Peer"},
		{full, t.TempDir(), "pul", "push or pull"},
		{"rel", full, "push", "absolute"},
		{full, "rel", "pull", "absolute"},
	} {
		_, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{SourceDir: tc.source, TargetDir: tc.target, TargetHostID: host.ID, Direction: tc.direction, DeleteExtra: true})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %s to %s: %v, want %q", tc.direction, tc.source, tc.target, err, tc.want)
		}
	}
	if _, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{SourceDir: full, TargetDir: typo, Direction: "pull"}); err == nil {
		t.Error("a pull without a host succeeded")
	}
	if entries, err := os.ReadDir(full); err != nil || len(entries) != 1 {
		t.Fatalf("a refused sync deleted files: %v %v", entries, err)
	}

	// An empty source that exists is a real one.
	if _, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{SourceDir: t.TempDir(), TargetDir: full, TargetHostID: host.ID, DeleteExtra: true}); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(full); len(entries) != 0 {
		t.Fatalf("--delete kept %v", entries)
	}
}
