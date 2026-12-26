//go:build !js

package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// restart replaces the closed daemon of h with a new one on the same home and address, as a rollout does.
func (h *placedHost) restart(t *testing.T) {
	t.Helper()
	d, err := Start(Options{HomeDir: h.cfgMgr.HomeDir(), ListenAddr: h.Addr(), MachineLoad: h.load})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	h.Daemon = d
}

// placementLog collects what a client is told while its work is placed.
type placementLog struct {
	mu   sync.Mutex
	said []string
}

func (l *placementLog) handlers() client.EventHandlers {
	return client.EventHandlers{OnPlacementUpdate: func(up protocol.PlacementUpdate) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.said = append(l.said, up.Message)
	}}
}

func (l *placementLog) has(part string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Contains(strings.Join(l.said, "\n"), part)
}

// Work that waits for a host when the daemon is replaced says why it waits, and the request sent again starts it once.
func TestQueuedWorkSurvivesADaemonRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 8)
	here.cpu.Store(95)
	there.cpu.Store(95)
	here.conn.placer.Refresh(ctx)
	var log placementLog
	req := here.request("Hello")
	req.IdempotencyKey, req.Subscribe = "run-1", true
	dial := func() *client.Client {
		return dialTestClient(t, ctx, client.Options{URL: here.WSURL(), ClientType: protocol.ClientCLI}, log.handlers())
	}
	cl, failed := dial(), make(chan error, 1)
	go func() {
		_, err := cl.CreateWorkspace(ctx, req)
		failed <- err
	}()
	waitFor(t, 20*time.Second, "the reason for the wait", func() bool {
		return log.has("Queued") && log.has("Build Server: CPU is ") && log.has("80%")
	})
	here.Close()
	if err := <-failed; !errors.Is(err, client.ErrConnectionLost) {
		t.Fatalf("error = %v, want the lost connection that makes the client send the request again", err)
	}

	here.cpu.Store(5)
	here.restart(t)
	resp, err := dial().CreateWorkspace(ctx, req)
	if err != nil || resp.Session == nil {
		t.Fatalf("the request sent again: %+v, %v", resp, err)
	}
	if !log.has("Starting on ") {
		t.Errorf("said %q", log.said)
	}
	a, _ := here.store.ListWorkspaces(true)
	b, _ := there.store.ListWorkspaces(true)
	if len(a)+len(b) != 1 {
		t.Errorf("%d workspaces here and %d there, want one", len(a), len(b))
	}
	if records, err := here.store.OwnTaskRecords(here.ServerID()); err != nil || len(records) != 1 || records[0].Status == protocol.TaskFailed {
		t.Errorf("task records %+v, %v, want one that did not fail", records, err)
	}
}

// The daemon of the chosen host is replaced while it makes the worktree. The work goes on there, without the client having to do anything.
func TestPlacedWorkSurvivesARestartOfItsHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	here, there, link := newPlacedHosts(t, ctx, 8)
	here.cpu.Store(70)
	there.cpu.Store(5)
	here.conn.placer.Refresh(ctx)
	hooks := t.TempDir()
	started, hook := filepath.Join(hooks, "started"), filepath.Join(hooks, "post-checkout")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch '"+started+"'\nsleep 50\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, there.repo, "config", "core.hooksPath", hooks)
	type result struct {
		resp protocol.CreateWorkspaceResponse
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := here.cl.CreateWorkspace(ctx, here.request("Hello"))
		done <- result{resp, err}
	}()
	waitFor(t, 20*time.Second, "the worktree to be made", func() bool { _, err := os.Stat(started); return err == nil })
	there.Close()
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	there.restart(t)
	r := <-done
	if r.err != nil || r.resp.Host == nil || r.resp.Host.ID != link || r.resp.Session == nil {
		t.Fatalf("placed on %+v, %v", r.resp.Host, r.err)
	}
	if list, _ := there.store.ListWorkspaces(true); len(list) != 1 {
		t.Errorf("the host has %d workspaces, want one", len(list))
	}
}

// A connection that drops ends its request, but not the same request sent over the next connection.
func TestPlacementGoesOnOverTheNextConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 8)
	here.cpu.Store(95)
	there.cpu.Store(95)
	here.conn.placer.Refresh(ctx)
	req := here.request("Hello")
	req.IdempotencyKey = "run-1"
	first, drop := context.WithCancel(ctx)
	go func() { _, _ = here.placeWorkspace(first, nil, req) }()
	time.Sleep(200 * time.Millisecond)
	done := make(chan error, 1)
	go func() {
		_, err := here.placeWorkspace(ctx, nil, req)
		done <- err
	}()
	time.Sleep(200 * time.Millisecond)
	drop()
	time.Sleep(200 * time.Millisecond)
	here.cpu.Store(1)
	if err := <-done; err != nil {
		t.Errorf("the request sent again ended with the first one: %v", err)
	}
}

// The clone itself can make its host too busy for the work. The work waits for that host instead of being cloned to the next one.
func TestPlacementClonesOnceForOneTask(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	here, there, link := newPlacedHosts(t, ctx, 8)
	third := &placedHost{}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: third.load})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	third.Daemon = d
	other, err := here.cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Spare", URL: d.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "host link online", func() bool {
		_, _, err := here.conn.links.Client(other.ID)
		return err == nil
	})
	there.forgetProject(t, ctx)
	here.cpu.Store(95)
	there.cpu.Store(5)
	third.cpu.Store(40)
	here.conn.placer.Refresh(ctx)
	var log placementLog
	cl := dialTestClient(t, ctx, client.Options{URL: here.WSURL(), ClientType: protocol.ClientCLI}, log.handlers())
	req := here.request("Hello")
	req.Subscribe = true
	go func() {
		// The clone keeps the host busy for a while.
		for !log.has("Build Server is cloning the project") && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}
		there.cpu.Store(95)
		time.Sleep(6 * time.Second)
		there.cpu.Store(5)
	}()
	resp, err := cl.CreateWorkspace(ctx, req)
	if err != nil || resp.Host == nil || resp.Host.ID != link {
		t.Errorf("placed on %+v, %v; want the host with the clone", resp.Host, err)
	}
	if list, _ := third.store.ListProjects(); len(list) != 0 {
		t.Errorf("the project was cloned to a second host too: %+v", list)
	}
}
