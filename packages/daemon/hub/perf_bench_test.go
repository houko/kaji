//go:build !js

package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkBuildManifest(b *testing.B) {
	dir := b.TempDir()
	payload := bytes.Repeat([]byte("kaji-directory-sync-benchmark-payload-line\n"), 400) // ~17 KB per file
	for i := 0; i < 160; i++ {
		sub := filepath.Join(dir, fmt.Sprintf("pkg-%02d", i%16), fmt.Sprintf("sub-%02d", (i/16)%4))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			b.Fatal(err)
		}
		f := filepath.Join(sub, fmt.Sprintf("file-%03d.go", i))
		if err := os.WriteFile(f, payload, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	// Add an excluded directory to exercise exclude checks.
	nm := filepath.Join(dir, "node_modules", "dep")
	if err := os.MkdirAll(nm, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nm, "index.js"), payload, 0o644); err != nil {
		b.Fatal(err)
	}

	m := &Manager{}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		man, err := m.BuildManifest(dir, []string{"dist", "build", "tmp"})
		if err != nil {
			b.Fatal(err)
		}
		if len(man.Files) != 160 {
			b.Fatalf("expected 160 files, got %d", len(man.Files))
		}
	}
}

func BenchmarkPlanSync(b *testing.B) {
	from := protocol.DirSyncManifestResponse{
		Found:     true,
		FoldsCase: true,
		FoldsForm: true,
		Files:     make([]protocol.DirSyncFileMeta, 0, 500),
		LeftOut:   []string{".git", "node_modules"},
	}
	to := protocol.DirSyncManifestResponse{
		Found:     true,
		FoldsCase: true,
		FoldsForm: true,
		Files:     make([]protocol.DirSyncFileMeta, 0, 500),
		LeftOut:   []string{".git", "node_modules"},
	}
	for i := 0; i < 500; i++ {
		rel := fmt.Sprintf("packages/module-%02d/sub-%02d/caf\u00e9-file-%03d.ts", i%20, (i/20)%5, i)
		sha := fmt.Sprintf("sha256-%064d", i)
		from.Files = append(from.Files, protocol.DirSyncFileMeta{RelPath: rel, Size: 2048, SHA256: sha, Mode: 0o644})
		if i%10 != 0 {
			toSHA := sha
			if i%25 == 0 {
				toSHA = "different-" + sha
			}
			to.Files = append(to.Files, protocol.DirSyncFileMeta{RelPath: rel, Size: 2048, SHA256: toSHA, Mode: 0o644})
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var res protocol.DirectorySyncResult
		toCopy, toDelete, err := planSync(from, to, true, &res)
		if err != nil {
			b.Fatal(err)
		}
		if len(toCopy) == 0 && len(toDelete) == 0 && res.Skipped == 0 {
			b.Fatal("unexpected empty plan")
		}
	}
}

func BenchmarkProbeHosts(b *testing.B) {
	st, err := store.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(10 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":   "ok",
			"serverId": "srv-bench",
			"version":  "1.0.0",
		})
	}))
	b.Cleanup(srv.Close)

	m := NewManager(st)
	for i := 0; i < 16; i++ {
		_, err := m.AddHost(protocol.ConnectedHost{
			ID:   fmt.Sprintf("host-%02d", i),
			Name: fmt.Sprintf("Host %02d", i),
			URL:  srv.URL,
		})
		if err != nil {
			b.Fatal(err)
		}
	}

	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hosts, err := m.ProbeHosts(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(hosts) != 16 {
			b.Fatalf("expected 16 hosts, got %d", len(hosts))
		}
	}
}

func BenchmarkSendPushNotification(b *testing.B) {
	st, err := store.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(8 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	b.Cleanup(srv.Close)

	m := NewManager(st)
	for i := 0; i < 16; i++ {
		_, err := m.RegisterPushDevice(protocol.PushDevice{
			Token:       fmt.Sprintf("webhook-tok-%02d", i),
			Platform:    "webhook",
			EndpointURL: srv.URL,
		})
		if err != nil {
			b.Fatal(err)
		}
	}

	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sent, err := m.SendPushNotification(ctx, "Session finished", "Completed task", map[string]any{"sessionId": "se-1"})
		if err != nil {
			b.Fatal(err)
		}
		if sent != 16 {
			b.Fatalf("expected 16 sent, got %d", sent)
		}
	}
}

func BenchmarkLinkManagerResolve(b *testing.B) {
	st, err := store.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })

	for i := 0; i < 20; i++ {
		_, err := st.SaveConnectedHost(protocol.ConnectedHost{
			ID:       fmt.Sprintf("host-%02d", i),
			Name:     fmt.Sprintf("Build Box %02d", i),
			URL:      fmt.Sprintf("ws://127.0.0.1:%d/ws", 17000+i),
			ServerID: fmt.Sprintf("srv-%02d", i),
			Disabled: true,
		})
		if err != nil {
			b.Fatal(err)
		}
	}

	lm := NewLinkManager(st, "local-srv", nil)
	lm.Sync()
	b.Cleanup(lm.Close)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h, ok := lm.Resolve("srv-15")
		if !ok || h.ID != "host-15" {
			b.Fatalf("unexpected resolve result: %+v %v", h, ok)
		}
	}
}

func BenchmarkLinkManagerDispatchEvent(b *testing.B) {
	lm := NewLinkManager(nil, "local-srv", nil)
	var count int
	lm.SetEventHandler(func(string, protocol.SessionMessage) { count++ })
	sm := protocol.SessionMessage{Type: protocol.MsgSessionStreamEvent}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		lm.dispatchEvent("host-01", sm)
	}
	if count != b.N {
		b.Fatalf("count=%d want %d", count, b.N)
	}
}
