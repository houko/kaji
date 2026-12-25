//go:build unix && !ios && !android

package cluster

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/workerlink"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A worker only ever has the daemon the balancer sends work to, also when a daemon would not let go of it.
func TestBalancerDecidesWhoGetsTheWorkers(t *testing.T) {
	f := startBalancer(t)
	ln, err := net.Listen("unix", filepath.Join(f.home, "worker"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	next := func(version string) (net.Conn, *bufio.Reader) {
		t.Helper()
		_ = ln.(*net.UnixListener).SetDeadline(time.Now().Add(10 * time.Second))
		c, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		r := bufio.NewReader(c)
		if line, err := r.ReadString('\n'); err != nil || line != version+"\n" {
			t.Fatalf("the worker was called by %q (%v), want %s", line, err, version)
		}
		return c, r
	}
	workers := func() (n []int) {
		for _, m := range f.Status().Members {
			n = append(n, m.Workers)
		}
		return n
	}
	// The first daemon started before there was a worker, and drains with a script.
	if err := os.WriteFile(filepath.Join(f.home, "script-2"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.replace("2"); err != nil {
		t.Fatal(err)
	}
	c, r := next("2")
	defer c.Close()
	fmt.Fprintln(c, "hello")
	if got, err := f.get("/worker"); err != nil || !strings.HasPrefix(got, "hello\n") {
		t.Fatalf("the daemon heard %q from its worker, %v", got, err)
	}
	f.eventually("only the second daemon is left", func() bool { return len(f.Status().Members) == 1 })
	if n := workers(); n[0] != 1 {
		t.Fatalf("workers %v", n)
	}
	f.mu.Lock()
	old := f.active.base
	f.mu.Unlock()

	if err := f.replace("3"); err != nil {
		t.Fatal(err)
	}
	c3, _ := next("3")
	defer c3.Close()
	if _, err := r.ReadByte(); err == nil {
		t.Fatal("the worker still hears the old daemon")
	}
	if n := workers(); len(n) != 2 || n[0] != 0 || n[1] != 1 {
		t.Fatalf("workers %v", n)
	}
	if _, err := WorkerLink(old).Dial(filepath.Join(f.home, "worker")); !errors.Is(err, workerlink.ErrDown) {
		t.Fatalf("a draining daemon reaches a worker: %v", err)
	}
}

func TestWorkerLinkTellsTheWorkerFromTheWay(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "kaji-cluster-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	base := filepath.Join(dir, "m")
	routes, err := newWorkerRoutes(base)
	if err != nil {
		t.Fatal(err)
	}
	link := WorkerLink(base)
	if _, err := link.Dial(filepath.Join(dir, "none")); !errors.Is(err, workerlink.ErrDown) || !link.Down() {
		t.Fatalf("a daemon on standby: %v", err)
	}
	routes.allow(true)
	if _, err := link.Dial(filepath.Join(dir, "none")); err == nil || errors.Is(err, workerlink.ErrDown) || link.Down() {
		t.Fatalf("a worker that is gone: %v", err)
	}
	routes.close()
	if _, err := link.Dial(filepath.Join(dir, "none")); !errors.Is(err, workerlink.ErrDown) || !link.Down() {
		t.Fatalf("without a balancer: %v", err)
	}
}

func TestWorkerLinkPreservesImmediateWorkerGreeting(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "kaji-cluster-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	workerSock := filepath.Join(dir, "w.sock")
	wln, err := net.Listen("unix", workerSock)
	if err != nil {
		t.Fatal(err)
	}
	defer wln.Close()

	const greeting = "immediate-greeting-from-worker\n"
	go func() {
		for {
			c, err := wln.Accept()
			if err != nil {
				return
			}
			_, _ = fmt.Fprint(c, greeting)
			_ = c.Close()
		}
	}()

	base := filepath.Join(dir, "m")
	routes, err := newWorkerRoutes(base)
	if err != nil {
		t.Fatal(err)
	}
	defer routes.close()
	routes.allow(true)

	link := WorkerLink(base)
	for range 20 {
		c, err := link.Dial(workerSock)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, err := bufio.NewReader(c).ReadString('\n')
		_ = c.Close()
		if err != nil || line != greeting {
			t.Fatalf("got %q (%v), want %q", line, err, greeting)
		}
	}
}

func TestBalancerPicksVersions(t *testing.T) {
	f := startBalancer(t)
	if err := f.Act(protocol.ClusterActionRequest{Action: protocol.ClusterRollBack}); err == nil {
		t.Fatal("rolled back without a previous version")
	}
	if err := f.replace("2"); err != nil {
		t.Fatal(err)
	}
	if err := f.replace("1"); err == nil || !strings.Contains(err.Error(), "not newer") {
		t.Fatalf("update to an older version: %v", err)
	}
	f.expect("2")
	if prev := f.Status().Previous; prev != "1" {
		t.Fatalf("previous version %q", prev)
	}
	if err := f.Act(protocol.ClusterActionRequest{Action: protocol.ClusterRollBack}); err != nil {
		t.Fatal(err)
	}
	f.eventually("the rollback is done", func() bool {
		r := f.Status().Rollout
		return r.Action == protocol.ClusterRollBack && r.State == protocol.RolloutDone
	})
	f.expect("1")
}
