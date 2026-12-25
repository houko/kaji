//go:build unix && !ios && !android

package cluster

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type stubProcess struct{ pid int }

func (p stubProcess) PID() int  { return p.pid }
func (p stubProcess) Wait() int { return 0 }
func (p stubProcess) Stop()     {}
func (p stubProcess) Kill()     {}

func BenchmarkBalancerStatus(b *testing.B) {
	bal := New(Options{Log: slog.New(slog.DiscardHandler)})
	m := &member{
		proc:    stubProcess{pid: 12345},
		version: "0.1.0.9",
		state:   StateActive,
		started: time.Now().UTC(),
		workers: &workerRoutes{conns: make(map[net.Conn]net.Conn)},
		exited:  make(chan struct{}),
	}
	bal.members = []*member{m}
	bal.active = m
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		st := bal.Status()
		if len(st.Members) != 1 {
			b.Fatalf("len=%d", len(st.Members))
		}
	}
}

func BenchmarkBalancerStatusHTTP(b *testing.B) {
	bal := New(Options{Log: slog.New(slog.DiscardHandler)})
	m := &member{
		proc:    stubProcess{pid: 12345},
		version: "0.1.0.9",
		state:   StateActive,
		started: time.Now().UTC(),
		workers: &workerRoutes{conns: make(map[net.Conn]net.Conn)},
		exited:  make(chan struct{}),
	}
	bal.members = []*member{m}
	bal.active = m
	h := bal.handler()
	req := httptest.NewRequest(http.MethodGet, pathStatus, nil)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			b.Fatalf("status=%d", w.Code)
		}
	}
}

func BenchmarkBalancerDrainingScriptsNone(b *testing.B) {
	bal := New(Options{Log: slog.New(slog.DiscardHandler)})
	m := &member{
		proc:    stubProcess{pid: 12345},
		version: "0.1.0.9",
		state:   StateActive,
		started: time.Now().UTC(),
		workers: &workerRoutes{conns: make(map[net.Conn]net.Conn)},
		exited:  make(chan struct{}),
	}
	bal.members = []*member{m}
	bal.active = m
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		list, err := bal.drainingScripts(ctx)
		if err != nil || len(list) != 0 {
			b.Fatalf("list=%v err=%v", list, err)
		}
	}
}

func BenchmarkWorkerLinkDialAndEcho(b *testing.B) {
	dir, err := os.MkdirTemp("/tmp", "kaji-cluster-bench-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = os.RemoveAll(dir) })

	workerSock := filepath.Join(dir, "w.sock")
	wln, err := net.Listen("unix", workerSock)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = wln.Close() })
	go func() {
		for {
			c, err := wln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var buf [64]byte
				n, err := c.Read(buf[:])
				if err == nil {
					_, _ = c.Write(buf[:n])
				}
			}(c)
		}
	}()

	base := filepath.Join(dir, "m")
	routes, err := newWorkerRoutes(base)
	if err != nil {
		b.Fatal(err)
	}
	routes.allow(true)
	b.Cleanup(routes.close)

	link := WorkerLink(base)
	payload := []byte("ping-worker-payload\n")
	var replyBuf [64]byte
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c, err := link.Dial(workerSock)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := c.Write(payload); err != nil {
			c.Close()
			b.Fatal(err)
		}
		if _, err := io.ReadFull(c, replyBuf[:len(payload)]); err != nil {
			c.Close()
			b.Fatal(err)
		}
		_ = c.Close()
	}
}

func BenchmarkWorkerLinkDown(b *testing.B) {
	dir, err := os.MkdirTemp("/tmp", "kaji-cluster-bench-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = os.RemoveAll(dir) })

	base := filepath.Join(dir, "m")
	routes, err := newWorkerRoutes(base)
	if err != nil {
		b.Fatal(err)
	}
	routes.allow(true)
	b.Cleanup(routes.close)

	link := WorkerLink(base)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if link.Down() {
			b.Fatal("expected not down")
		}
	}
}

func BenchmarkClientStatus(b *testing.B) {
	dir, err := os.MkdirTemp("/tmp", "kaji-cluster-bench-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = os.RemoveAll(dir) })

	bal := New(Options{Dir: dir, Log: slog.New(slog.DiscardHandler)})
	m := &member{
		proc:    stubProcess{pid: 12345},
		version: "0.1.0.9",
		state:   StateActive,
		started: time.Now().UTC(),
		workers: &workerRoutes{conns: make(map[net.Conn]net.Conn)},
		exited:  make(chan struct{}),
	}
	bal.members = []*member{m}
	bal.active = m

	ctlSock := ControlSocket(filepath.Join(dir, "ctl"))
	ln, err := net.Listen("unix", ctlSock)
	if err != nil {
		b.Fatal(err)
	}
	srv := &http.Server{Handler: bal.handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	b.Cleanup(func() { _ = srv.Close() })

	client := NewClient(ctlSock)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		st, err := client.Status(ctx)
		if err != nil || len(st.Members) != 1 {
			b.Fatalf("st=%+v err=%v", st, err)
		}
	}
}
