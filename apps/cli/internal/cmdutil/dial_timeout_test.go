//go:build !js

package cmdutil

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
)

func dialHost(t *testing.T, addr string) error {
	t.Helper()
	host, changed := FlagHost, RootFlagChanged
	t.Cleanup(func() { FlagHost, RootFlagChanged = host, changed })
	FlagHost = addr
	RootFlagChanged = func(name string) bool { return name == "host" }
	done := make(chan error, 1)
	go func() {
		// Commands that follow events pass a context without a deadline.
		cl, err := DialClient(context.Background(), client.EventHandlers{})
		if err == nil {
			_ = cl.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("still connecting")
		return nil
	}
}

func TestADaemonThatDoesNotAnswerIsGivenUp(t *testing.T) {
	old := connectTimeout
	t.Cleanup(func() { connectTimeout = old })
	connectTimeout = 300 * time.Millisecond
	// The system accepts the connection, but nobody ever answers it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	err = dialHost(t, ln.Addr().String())
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "did not answer within") || strings.Contains(err.Error(), "deadline") {
		t.Fatalf("err = %v", err)
	}
}
