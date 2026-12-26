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

func TestSendPushTemplateParityAndDeviceCache(t *testing.T) {
	msgs := []pushMessage{
		{title: "Alert <1>", body: "Body \"quoted\"", data: map[string]any{"k": "v"}, categoryID: "cat-1"},
		{data: map[string]any{"type": "dismiss", "notificationId": "n1"}, dismiss: true},
	}
	tokens := []string{
		"ExponentPushToken[abc-123]",
		"webhook-tok-plain",
		`tok-with-"quotes"-and-<html&>-日本`,
	}
	for mi, msg := range msgs {
		for _, isExpo := range []bool{true, false} {
			pref, suff, ok := buildPushBodyTemplate(isExpo, msg)
			if !ok {
				t.Fatalf("msg %d isExpo=%v: template build failed", mi, isExpo)
			}
			for _, tok := range tokens {
				got := append([]byte(nil), pref...)
				var err error
				got, err = marshalPushToken(got, tok)
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, suff...)
				var payload any
				if isExpo {
					payload = expoWirePayload(tok, msg)
				} else {
					payload = webhookWirePayload(tok, msg)
				}
				want, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("msg %d isExpo=%v tok=%q mismatch:\n got: %s\nwant: %s", mi, isExpo, tok, got, want)
				}
			}
		}
	}

	// Verify push device cache invalidation and returned slice isolation.
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := NewManager(st)
	if _, err := m.RegisterPushDevice(protocol.PushDevice{Token: "t1", EndpointURL: "http://127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	devs, err := m.ListPushDevices()
	if err != nil || len(devs) != 1 {
		t.Fatalf("expected 1 device, got %+v %v", devs, err)
	}
	devs[0].Token = "mutated"
	devs2, _ := m.ListPushDevices()
	if devs2[0].Token != "t1" {
		t.Fatalf("push device cache mutated: %+v", devs2)
	}
	if err := m.UnregisterPushDevice("t1"); err != nil {
		t.Fatal(err)
	}
	devs3, err := m.ListPushDevices()
	if err != nil || len(devs3) != 0 {
		t.Fatalf("expected 0 devices after unregister, got %+v %v", devs3, err)
	}
}

func TestPlanSyncDepthBitmaskCollisions(t *testing.T) {
	// Source has both a file "a" and "a/b" (parent is owner) + a file colliding with a target folder.
	from := protocol.DirSyncManifestResponse{
		Found:     true,
		FoldsCase: true,
		Files: []protocol.DirSyncFileMeta{
			{RelPath: "a", Size: 10, SHA256: "h1"},
			{RelPath: "a/b", Size: 10, SHA256: "h2"},
			{RelPath: "dir", Size: 10, SHA256: "h3"},
		},
	}
	to := protocol.DirSyncManifestResponse{
		Found:     true,
		FoldsCase: true,
		Files: []protocol.DirSyncFileMeta{
			{RelPath: "dir/child.txt", Size: 5, SHA256: "h4"},
		},
	}
	var res protocol.DirectorySyncResult
	if _, _, err := planSync(from, to, false, &res); err == nil {
		t.Fatal("expected error when source file 'dir' collides with target folder without deleteExtra")
	}
	res = protocol.DirectorySyncResult{}
	toCopy, toDel, err := planSync(from, to, true, &res)
	if err != nil {
		t.Fatalf("deleteExtra=true unexpected err: %v", err)
	}
	if len(res.LeftOut) != 1 || res.LeftOut[0] != "a/b" {
		t.Fatalf("expected a/b left out due to parent-is-owner, got %+v", res.LeftOut)
	}
	if len(toCopy) != 2 || len(toDel) != 1 || toDel[0] != "dir/child.txt" {
		t.Fatalf("unexpected plan: copy=%+v del=%+v", toCopy, toDel)
	}
}

func TestLinkManagerResolvePrecedence(t *testing.T) {
	hosts := []protocol.ConnectedHost{
		{ID: "alpha", ServerID: "srv-a", Name: "Beta"},
		{ID: "beta", ServerID: "alpha", Name: "Alpha"},
		{ID: "gamma", ServerID: "srv-c", Name: "beta"},
	}
	idx := buildHostIndex(hosts)
	lm := &LinkManager{}
	lm.index.Store(idx)

	// ID "alpha" beats ServerID "alpha" and Name "Alpha".
	if h, ok := lm.Resolve("alpha"); !ok || h.ID != "alpha" {
		t.Fatalf("Resolve(alpha) = (%+v, %v), want alpha", h, ok)
	}
	// ID "beta" beats Name "Beta".
	if h, ok := lm.Resolve("beta"); !ok || h.ID != "beta" {
		t.Fatalf("Resolve(beta) = (%+v, %v), want beta", h, ok)
	}
	// Exact Name "Beta" beats later Name "beta" and matches host "alpha".
	if h, ok := lm.Resolve("Beta"); !ok || h.ID != "alpha" {
		t.Fatalf("Resolve(Beta) = (%+v, %v), want alpha", h, ok)
	}
	// Case-insensitive Name "BETA" falls back to first host with lowercased name "beta" ("alpha").
	if h, ok := lm.Resolve("BETA"); !ok || h.ID != "alpha" {
		t.Fatalf("Resolve(BETA) = (%+v, %v), want alpha", h, ok)
	}
	// ServerID "srv-c" matches "gamma".
	if h, ok := lm.Resolve("srv-c"); !ok || h.ID != "gamma" {
		t.Fatalf("Resolve(srv-c) = (%+v, %v), want gamma", h, ok)
	}
}
