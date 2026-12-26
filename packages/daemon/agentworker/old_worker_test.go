//go:build unix && !ios && !android

package agentworker_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agentworker"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/daemon/workerlink"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// inDaemon is a provider that notes the turns the daemon runs itself.
type inDaemon struct {
	providers.Provider
	turns int
}

func (p *inDaemon) RunTurn(context.Context, providers.TurnRequest, providers.EventSink) (providers.TurnResult, error) {
	p.turns++
	return providers.TurnResult{LastText: "in the daemon"}, nil
}

// fakeWorker returns a host that took up session "a" from a worker whose requests handle answers.
func fakeWorker(t *testing.T, handle func(conn *stdiorpc.Conn, r *stdiorpc.Request)) *agentworker.Host {
	t.Helper()
	return fakeWorkerVia(t, nil, handle)
}

func fakeWorkerVia(t *testing.T, link workerlink.Dialer, handle func(conn *stdiorpc.Conn, r *stdiorpc.Request)) *agentworker.Host {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "kaji-old-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		ready := make(chan struct{})
		var conn *stdiorpc.Conn
		conn = stdiorpc.New(c, c, stdiorpc.Options{Name: "fake worker", Handle: func(r *stdiorpc.Request) {
			<-ready
			handle(conn, r)
		}})
		close(ready)
	}()
	meta, _ := json.Marshal(obj{"sessionId": "a", "socketPath": socket, "build": "old", "pid": 1})
	if err := os.WriteFile(filepath.Join(dir, "a.json"), meta, 0o600); err != nil {
		t.Fatal(err)
	}
	host, err := agentworker.NewHost(agentworker.HostOptions{Command: []string{"/usr/bin/false"}, Dir: dir, Link: link})
	if err != nil {
		t.Fatal(err)
	}
	host.Restore()
	t.Cleanup(host.Detach)
	return host
}

// askingWorker stands in for a busy worker. Its turns ask a question whatever the request says, and end with the answer.
func askingWorker(t *testing.T) *agentworker.Host {
	t.Helper()
	return fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
		switch r.Method {
		case "attach":
			_ = r.Reply(obj{"wire": 3, "build": "old", "background": []obj{{"ID": "shell-1"}}}, nil)
		case "turn.start":
			_ = r.Reply(obj{}, nil)
			_ = conn.Notify("events", []obj{{"seq": 1, "kind": "question", "turnId": "turn-1", "askId": "ask-1", "question": obj{"id": "q-1"}}})
		case "answer":
			var p struct{ Err *struct{ Message string } }
			_ = json.Unmarshal(r.Params, &p)
			_ = r.Reply(obj{}, nil)
			text := "answered"
			if p.Err != nil {
				text = p.Err.Message
			}
			_ = conn.Notify("events", []obj{{"seq": 2, "kind": "done", "turnId": "turn-1", "result": obj{"LastText": text}}})
		default:
			_ = r.Reply(obj{}, nil)
		}
	})
}

func TestWorkerLearnsThatNobodyAnswersItsQuestions(t *testing.T) {
	host := askingWorker(t)
	if _, ok := host.LiveTurns("a"); !ok {
		t.Fatal("the worker must be taken up")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req := providers.TurnRequest{SessionID: "a", TurnID: "turn-1", Detachable: true}
	claude := &inDaemon{}
	res, err := host.Wrap(claude, providers.Adapter{Kind: "claude", Conf: protocol.ProviderUserConf{}}).RunTurn(ctx, req, nil)
	if err != nil || res.LastText != "nobody can answer questions of this agent" || claude.turns != 0 {
		t.Fatalf("the worker must run a Claude turn and learn that nobody answers: %+v %v", res, err)
	}
}

func TestWorkerOfAnotherWireVersionIsToldToExit(t *testing.T) {
	exited := make(chan struct{}, 1)
	host := fakeWorker(t, func(_ *stdiorpc.Conn, r *stdiorpc.Request) {
		if r.Method == "exit" {
			exited <- struct{}{}
		}
		_ = r.Reply(obj{"wire": 2, "build": "old"}, nil)
	})
	if _, ok := host.LiveTurns("a"); ok {
		t.Fatal("a worker of another version must not be taken up")
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker was not told to exit")
	}
}

// A turn stopped while its worker takes it runs there until the worker hears of the stop. Left running, its output would hold up everything the worker says about later turns.
func TestTurnStoppedWhileItStartsIsStoppedInTheWorker(t *testing.T) {
	host := fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
		var p struct {
			TurnID  string
			Request struct{ TurnID string }
		}
		_ = json.Unmarshal(r.Params, &p)
		switch r.Method {
		case "attach":
			_ = r.Reply(obj{"wire": 3, "build": "old", "background": []obj{{"ID": "shell-1"}}}, nil)
			return
		case "turn.start":
			_ = conn.Notify("events", []obj{{"seq": 1, "kind": "assistant", "turnId": p.Request.TurnID, "text": "working"}})
			if p.Request.TurnID == "turn-2" {
				_ = conn.Notify("events", []obj{{"seq": 2, "kind": "done", "turnId": "turn-2", "result": obj{"LastText": "second"}}})
			}
		case "turn.cancel":
			_ = conn.Notify("events", []obj{{"seq": 2, "kind": "done", "turnId": p.TurnID, "result": obj{}, "err": obj{"kind": "canceled"}}})
		}
		_ = r.Reply(obj{}, nil)
	})
	claude := host.Wrap(&inDaemon{}, providers.Adapter{Kind: "claude"})
	sink := textSink{text: make(chan string, 2)}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := claude.RunTurn(stopped, providers.TurnRequest{SessionID: "a", TurnID: "turn-1", Detachable: true}, sink); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped turn: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := claude.RunTurn(ctx, providers.TurnRequest{SessionID: "a", TurnID: "turn-2", Detachable: true}, sink)
	if err != nil || res.LastText != "second" {
		t.Fatalf("next turn: %+v, %v", res, err)
	}
}
