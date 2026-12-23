//go:build !js

package client_test

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/relay"
)

// droppedTransport reads end of file once drop closes, while writes still succeed, as they do for a moment after the other side crashed.
type droppedTransport struct {
	relay.Transport
	drop chan struct{}
}

func (d droppedTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	type frame struct {
		typ  websocket.MessageType
		data []byte
		err  error
	}
	got := make(chan frame, 1)
	go func() {
		typ, data, err := d.Transport.Read(ctx)
		got <- frame{typ, data, err}
	}()
	select {
	case f := <-got:
		return f.typ, f.data, f.err
	case <-d.drop:
		return 0, nil, io.EOF
	}
}

func (d droppedTransport) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	select {
	case <-d.drop:
		return nil
	default:
		return d.Transport.Write(ctx, typ, data)
	}
}

// A command that polls a daemon which died must fail at once, not wait for an answer until its own deadline.
func TestCallAfterConnectionLostFails(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	drop, lost := make(chan struct{}), make(chan struct{})
	cl := client.New(client.Options{Dialer: func(ctx context.Context) (relay.Transport, error) {
		transport, err := client.DialTransport(ctx, d.WSURL())
		return droppedTransport{transport, drop}, err
	}}, client.EventHandlers{OnDisconnect: func(error) { close(lost) }})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	close(drop)
	<-lost
	callCtx, cancelCall := context.WithTimeout(ctx, 5*time.Second)
	defer cancelCall()
	if _, err := cl.ListProjects(callCtx); !errors.Is(err, client.ErrConnectionLost) {
		t.Fatalf("call on a lost connection = %v, want ErrConnectionLost", err)
	}
}
