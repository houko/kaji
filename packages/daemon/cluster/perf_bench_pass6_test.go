//go:build unix && !ios && !android

package cluster

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func BenchmarkClusterFind(b *testing.B) {
	home, err := os.MkdirTemp("/tmp", "kc-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = os.RemoveAll(home) })
	dir := filepath.Join(home, "cluster")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.Fatal(err)
	}
	bal := New(Options{Dir: dir, Log: slog.New(slog.DiscardHandler)})
	m := &member{
		proc:    stubProcess{pid: 12345},
		version: "0.2.0.170",
		state:   StateActive,
		started: time.Now().UTC(),
		workers: &workerRoutes{conns: make(map[net.Conn]net.Conn)},
		exited:  make(chan struct{}),
	}
	bal.members = []*member{m}
	bal.active = m
	sock := filepath.Join(dir, strconv.Itoa(bal.pid)+"-balancer.ctl")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		b.Fatal(err)
	}
	srv := &http.Server{Handler: bal.handler()}
	go func() { _ = srv.Serve(ln) }()
	b.Cleanup(func() { _ = srv.Close() })

	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		cl, err := Find(ctx, home, bal.pid)
		if err != nil || cl == nil {
			b.Fatalf("Find failed: cl=%v err=%v", cl, err)
		}
	}
}
