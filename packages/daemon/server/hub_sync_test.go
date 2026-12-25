//go:build !js

package server

import (
	"context"
	"fmt"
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

func TestHostSyncMovesMoreThanAMessageHolds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	here, there := startTestDaemon(t, t.TempDir()), startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: here.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	host, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Peer", URL: there.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		direction string
		limit     int
	}{{"push", 11}, {"pull", 5}} {
		direction := tc.direction
		src, dst, outside := t.TempDir(), t.TempDir(), t.TempDir()
		mine, theirs := src, dst
		if direction == "pull" {
			mine, theirs = dst, src
		}
		sync := func() (protocol.DirectorySyncResult, error) {
			return cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{SourceDir: mine, TargetDir: theirs, TargetHostID: host.ID, Direction: direction, DeleteExtra: true})
		}
		big := strings.Repeat("0123456789abcdef", (tc.limit-1)<<16)
		largest := strings.Repeat("0123456789abcdef", tc.limit<<16)
		writeT(t, src, "one", big)
		writeT(t, src, "two", big)
		writeT(t, src, "three", largest)
		writeT(t, src, "four", largest)
		writeT(t, src, "Readme", "r")
		writeT(t, src, "file", "was a folder")
		writeT(t, dst, "README", "r")
		writeT(t, dst, "extra", "x")
		if err := os.Mkdir(filepath.Join(dst, "file"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeT(t, filepath.Join(dst, "file"), "inner", "x")
		if err := os.Mkdir(filepath.Join(src, "docs"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeT(t, filepath.Join(src, "docs"), "a", "new")
		writeT(t, outside, "a", "old")
		links := os.Symlink(outside, filepath.Join(dst, "docs")) == nil

		res, err := sync()
		if err != nil {
			t.Fatalf("%s: %v", direction, err)
		}
		if len(res.Deleted) != 3 || links && (len(res.LeftOut) != 1 || readT(t, outside, "a") != "old") {
			t.Errorf("%s: %+v", direction, res)
		}
		for name, want := range map[string]string{"one": big, "two": big, "three": largest, "four": largest, "Readme": "r", "file": "was a folder"} {
			if readT(t, dst, name) != want {
				t.Errorf("%s: %s differs", direction, name)
			}
		}

		writeT(t, src, "one", "changed")
		writeT(t, src, "huge", largest+"x")
		if _, err := sync(); err == nil || !strings.Contains(err.Error(), "huge") || !strings.Contains(err.Error(), fmt.Sprintf("up to %d MiB", tc.limit)) {
			t.Errorf("%s of a file over the limit: %v", direction, err)
		}
		if readT(t, dst, "one") != big {
			t.Errorf("%s: a refused sync changed a file", direction)
		}
	}
}
