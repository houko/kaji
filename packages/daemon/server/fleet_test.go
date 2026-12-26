//go:build !js

package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFleetPageShowsEveryHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, link := newPlacedHosts(t, ctx, 4)
	here.cpu.Store(90)
	there.cpu.Store(5)
	here.conn.placer.Refresh(ctx)
	base := "http://" + here.listenAddr

	resp, err := http.Get(base + protocol.FleetPath)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), "status.json") || resp.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("page %d %v", resp.StatusCode, resp.Header)
	}

	read := func() protocol.FleetStatus {
		t.Helper()
		here.fleet.mu.Lock()
		here.fleet.last = protocol.FleetStatus{}
		here.fleet.mu.Unlock()
		resp, err := http.Get(base + protocol.FleetDataPath)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var st protocol.FleetStatus
		if err := json.NewDecoder(resp.Body).Decode(&st); err != nil || resp.StatusCode != http.StatusOK || len(st.Nodes) != 2 {
			t.Fatalf("status %d, %+v, %v", resp.StatusCode, st, err)
		}
		return st
	}
	st := read()
	own, other := st.Nodes[0], st.Nodes[1]
	if own.ID != "" || own.State != protocol.FleetActive || own.Status == nil || own.Status.ServerID != here.cfgMgr.ServerID() || own.Version != Version || own.Reason != protocol.PlacementCPU || own.Next {
		t.Errorf("own node %+v", own)
	}
	if other.ID != link || other.Name != "Build Server" || other.State != protocol.FleetActive || other.Status == nil || other.Status.StartedAt.IsZero() || other.Load == nil || other.Load.Caps.MaxSessions != 4 || !other.Next {
		t.Errorf("connected node %+v", other)
	}

	there.Close()
	waitFor(t, 20*time.Second, "the closed host to show as offline", func() bool {
		n := read().Nodes[1]
		return n.State == protocol.FleetOffline && n.Status == nil && n.Load == nil && n.Version == Version
	})
}

func TestFleetDataNeedsTheSameCredentialAsAClient(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	get := func(remote, token string) int {
		r := httptest.NewRequest(http.MethodGet, protocol.FleetDataPath, nil)
		r.RemoteAddr, r.Host = remote, "127.0.0.1:6767"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		d.httpServer.Handler.ServeHTTP(w, r)
		return w.Code
	}
	const local, tailnet = "127.0.0.1:5000", "100.100.1.2:5000"
	expect := func(what string, got, want int) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %d, want %d", what, got, want)
		}
	}
	expect("without a password", get(local, ""), http.StatusOK)
	expect("from the tailnet", get(tailnet, ""), http.StatusUnauthorized)
	expect("with an invitation", get(local, invitationTokenPrefix+"x"), http.StatusUnauthorized)
	expect("with a revoked device", get(tailnet, deviceTokenPrefix+"x"), http.StatusUnauthorized)

	t.Setenv("KAJI_PASSWORD", "hunter2")
	expect("without the password", get(local, ""), http.StatusUnauthorized)
	expect("with a wrong password", get(local, "hunter3"), http.StatusUnauthorized)
	expect("with the password", get(local, "hunter2"), http.StatusOK)
	expect("with the password from the tailnet", get(tailnet, "hunter2"), http.StatusUnauthorized)
}
