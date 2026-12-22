//go:build !js

package client_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/relay"
)

// hookConn runs onWrite once, while the bytes of a write are on their way to the network.
type hookConn struct {
	net.Conn
	onWrite atomic.Pointer[func()]
	writes  atomic.Int32
}

func (h *hookConn) Write(b []byte) (int, error) {
	h.writes.Add(1)
	if fn := h.onWrite.Swap(nil); fn != nil {
		(*fn)()
	}
	return h.Conn.Write(b)
}

// Every request shares one socket, and the WebSocket library closes the socket when the context of a running write ends. A cancelled request, such as a search replaced by the next keystroke, must not disconnect the client.
func TestCancelledCallKeepsConnection(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var hook *hookConn
	httpClient := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		hook = &hookConn{Conn: conn}
		return hook, nil
	}}}
	cl := client.New(client.Options{Dialer: func(ctx context.Context) (relay.Transport, error) {
		conn, _, err := websocket.Dial(ctx, d.WSURL(), &websocket.DialOptions{HTTPClient: httpClient})
		if err != nil {
			return nil, err
		}
		conn.SetReadLimit(-1)
		return relay.RawTransport{Conn: conn}, nil
	}}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	callCtx, cancelCall := context.WithCancel(ctx)
	defer cancelCall()
	onWrite := func() {
		cancelCall()
		// Leaves the library time to react to the cancelled context before the bytes go out.
		time.Sleep(100 * time.Millisecond)
	}
	hook.onWrite.Store(&onWrite)
	// The request went out, so on a slow machine its answer can arrive before the call notices the cancellation. Both ends are fine.
	if _, err := cl.ListProjects(callCtx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled call = %v, want context.Canceled or an answer", err)
	}
	if _, err := cl.ListProjects(ctx); err != nil {
		t.Fatalf("call after a cancelled one: %v", err)
	}

	// A request cancelled before its turn is not sent at all.
	sent := hook.writes.Load()
	if _, err := cl.ListProjects(callCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("call with a cancelled context = %v, want context.Canceled", err)
	}
	if n := hook.writes.Load(); n != sent {
		t.Fatalf("a cancelled call was sent: %d writes, want %d", n, sent)
	}
}
