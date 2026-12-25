package workerlink

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDialerNilAndCustom(t *testing.T) {
	var nilDialer Dialer
	if nilDialer.Down() {
		t.Fatal("nil dialer must not report down")
	}

	called := ""
	c1, c2 := net.Pipe()
	defer c2.Close()
	custom := Dialer(func(socket string) (net.Conn, error) {
		called = socket
		return c1, nil
	})
	conn, err := custom.Dial("/tmp/w.sock")
	if err != nil || conn != c1 || called != "/tmp/w.sock" {
		t.Fatalf("custom dial = (%v, %v), called=%q", conn, err, called)
	}
	_ = conn.Close()
}

func TestDialerDownDetection(t *testing.T) {
	downDialer := Dialer(func(string) (net.Conn, error) {
		return nil, fmt.Errorf("%w: balancer closed", ErrDown)
	})
	if !downDialer.Down() {
		t.Fatal("wrapped ErrDown must report down")
	}

	otherErrDialer := Dialer(func(string) (net.Conn, error) {
		return nil, errors.New("worker socket missing")
	})
	if otherErrDialer.Down() {
		t.Fatal("non-ErrDown error must not report down")
	}

	peerClosed := make(chan struct{})
	okDialer := Dialer(func(string) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			var buf [1]byte
			_, _ = b.Read(buf[:])
			_ = b.Close()
			close(peerClosed)
		}()
		return a, nil
	})
	if okDialer.Down() {
		t.Fatal("successful dial must not report down")
	}
	<-peerClosed
}

func TestDialerNilDirectUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test")
	}
	dir, err := os.MkdirTemp("/tmp", "kaji-workerlink-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "w.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			_ = c.Close()
		}
	}()
	var d Dialer
	c, err := d.Dial(sock)
	if err != nil {
		t.Fatalf("direct unix dial failed: %v", err)
	}
	_ = c.Close()
}

func BenchmarkDialerDown(b *testing.B) {
	d := Dialer(func(string) (net.Conn, error) {
		return nil, ErrDown
	})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !d.Down() {
			b.Fatal("expected down")
		}
	}
}

func BenchmarkDialerDialCustom(b *testing.B) {
	errNotFound := errors.New("worker socket missing")
	d := Dialer(func(string) (net.Conn, error) {
		return nil, errNotFound
	})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := d.Dial("/tmp/w.sock"); err != errNotFound {
			b.Fatalf("unexpected err: %v", err)
		}
	}
}
