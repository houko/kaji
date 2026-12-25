//go:build unix && !ios && !android

package agentworker_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agentworker"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/daemon/workerlink"
)

// A daemon that loses the balancer leaves its workers to the next one: the turn did not fail.
func TestTurnOutlivesTheWayToItsWorker(t *testing.T) {
	var down atomic.Bool
	var way net.Conn
	started := make(chan struct{})
	host := fakeWorkerVia(t, func(socket string) (net.Conn, error) {
		if down.Load() {
			return nil, workerlink.ErrDown
		}
		c, err := net.Dial("unix", socket)
		if err == nil {
			way = c
		}
		return c, err
	}, func(_ *stdiorpc.Conn, r *stdiorpc.Request) {
		switch r.Method {
		case "attach":
			_ = r.Reply(obj{"wire": 1, "build": "old", "background": []obj{{"ID": "shell-1"}}}, nil)
		case "turn.start":
			_ = r.Reply(obj{}, nil)
			close(started)
		default:
			_ = r.Reply(obj{}, nil)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	go func() {
		<-started
		down.Store(true)
		_ = way.Close()
	}()
	claude := &inDaemon{}
	_, err := host.Wrap(claude, providers.Adapter{Kind: "claude"}).RunTurn(ctx, providers.TurnRequest{SessionID: "a", TurnID: "turn-1", Detachable: true}, nil)
	if !errors.Is(err, providers.ErrTurnDetached) {
		t.Fatalf("the turn ended with %v", err)
	}
}

func TestRestoreWithoutAWayLeavesTheWorkersAlone(t *testing.T) {
	_, meta, ended := silentWorker(t, true)
	host, err := agentworker.NewHost(agentworker.HostOptions{Command: []string{"/usr/bin/false"}, Dir: filepath.Dir(meta), Link: func(string) (net.Conn, error) { return nil, workerlink.ErrDown }})
	if err != nil {
		t.Fatal(err)
	}
	host.Restore()
	select {
	case <-ended:
		t.Fatal("the worker was ended")
	default:
	}
	if _, err := os.Stat(meta); err != nil {
		t.Fatalf("the next daemon cannot find the worker: %v", err)
	}
}
