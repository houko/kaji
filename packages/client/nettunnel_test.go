//go:build !js

package client_test

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
)

// startForward forwards a loopback listener to what dial opens and returns the listener's address.
func startForward(t *testing.T, ctx context.Context, dial func(context.Context) (net.Conn, error), failed func(error)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() { _ = client.Forward(ctx, ln, dial, failed) }()
	return ln.Addr().String()
}

// dialForward connects to a forward; nothing on the connection waits longer than ten seconds.
func dialForward(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	return conn
}

func TestForwardPassesTheEndOfEachSideOn(t *testing.T) {
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		for {
			conn, err := server.Accept()
			if err != nil {
				return
			}
			// The end of the answer is the end of the connection, as in HTTP/1.0.
			_, _ = conn.Write([]byte("answer"))
			_ = conn.Close()
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := startForward(t, ctx, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", server.Addr().String())
	}, func(err error) { t.Error(err) })
	got, err := io.ReadAll(dialForward(t, addr))
	if err != nil || string(got) != "answer" {
		t.Fatalf("read %q, %v", got, err)
	}
}

func TestForwardEndsWithItsContext(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := startForward(t, ctx, func(context.Context) (net.Conn, error) { return near, nil }, func(err error) { t.Error(err) })
	conn := dialForward(t, addr)
	if _, err := conn.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(far, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	cancel()
	var timeout net.Error
	if _, err := conn.Read(make([]byte, 1)); err == nil || errors.As(err, &timeout) && timeout.Timeout() {
		t.Fatalf("the connection outlived its forward: %v", err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			break
		}
		_ = c.Close()
		if time.Now().After(deadline) {
			t.Fatal("the forward still listens")
		}
	}
}

func TestForwardReportsAStreamThatDoesNotOpen(t *testing.T) {
	refused := errors.New("refused")
	failed := make(chan error, 1)
	addr := startForward(t, context.Background(), func(context.Context) (net.Conn, error) { return nil, refused }, func(err error) { failed <- err })
	if _, err := io.ReadAll(dialForward(t, addr)); err != nil {
		t.Logf("read: %v", err)
	}
	select {
	case err := <-failed:
		if !errors.Is(err, refused) {
			t.Fatalf("reported %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the failure was not reported")
	}
}
