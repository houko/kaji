//go:build !js

package nettunnel

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type memMsg struct {
	typ  websocket.MessageType
	data []byte
}

type memTransport struct {
	rx     chan memMsg
	tx     chan memMsg
	closed chan struct{}
	once   sync.Once
}

func newMemTransportPair() (*memTransport, *memTransport) {
	a2b := make(chan memMsg, 512)
	b2a := make(chan memMsg, 512)
	a := &memTransport{rx: b2a, tx: a2b, closed: make(chan struct{})}
	b := &memTransport{rx: a2b, tx: b2a, closed: make(chan struct{})}
	return a, b
}

func (t *memTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case m := <-t.rx:
		return m.typ, m.data, nil
	case <-t.closed:
		return 0, nil, io.EOF
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (t *memTransport) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case t.tx <- memMsg{typ: typ, data: cp}:
		return nil
	case <-t.closed:
		return io.EOF
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *memTransport) Close(websocket.StatusCode, string) error {
	t.once.Do(func() { close(t.closed) })
	return nil
}

func startEchoServer(b *testing.B) (int, func()) {
	b.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() { _ = ln.Close() }
}

func runTunnelTransfer(b *testing.B, totalBytes, chunkSize int) {
	port, stopEcho := startEchoServer(b)
	defer stopEcho()

	svc := NewService(Options{})
	defer svc.Close()

	payload := bytes.Repeat([]byte("0123456789abcdef"), chunkSize/16)
	b.SetBytes(int64(totalBytes * 2)) // round-trip bytes
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		clientT, serverT := newMemTransportPair()
		ctx, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc.Serve(ctx, serverT, "bench")
		}()

		sendFrame := func(f protocol.NetTunnelFrame) {
			raw, err := protocol.EncodeNetTunnelFrame(f)
			if err != nil {
				b.Fatal(err)
			}
			if err := clientT.Write(ctx, websocket.MessageBinary, raw); err != nil {
				b.Fatal(err)
			}
		}

		// Open stream 1.
		sendFrame(protocol.NetTunnelFrame{Type: protocol.NetTunnelOpen, StreamID: 1, Host: "127.0.0.1", Port: uint16(port)})

		// Wait for Opened.
		_, raw, err := clientT.Read(ctx)
		if err != nil {
			b.Fatal(err)
		}
		opened, err := protocol.DecodeNetTunnelFrame(raw)
		if err != nil || opened.Type != protocol.NetTunnelOpened {
			b.Fatalf("expected Opened, got %+v %v", opened, err)
		}

		var (
			winMu      sync.Mutex
			winCond    = sync.NewCond(&winMu)
			streamCred = int64(opened.Window)
			connCred   = int64(protocol.NetTunnelInitialConnWindow)
			recvBytes  int
			readDone   = make(chan struct{})
		)

		// Reader goroutine: drains echoed Data frames + handles daemon WindowUpdates.
		go func() {
			defer close(readDone)
			var pendingStream, pendingConn uint32
			for recvBytes < totalBytes {
				_, raw, err := clientT.Read(ctx)
				if err != nil {
					return
				}
				f, err := protocol.DecodeNetTunnelFrame(raw)
				if err != nil {
					return
				}
				switch f.Type {
				case protocol.NetTunnelData:
					n := uint32(len(f.Data))
					recvBytes += int(n)
					pendingStream += n
					pendingConn += n
					if pendingStream >= 128*1024 {
						sendFrame(protocol.NetTunnelFrame{Type: protocol.NetTunnelWindowUpdate, StreamID: 1, Window: pendingStream})
						pendingStream = 0
					}
					if pendingConn >= 512*1024 {
						sendFrame(protocol.NetTunnelFrame{Type: protocol.NetTunnelWindowUpdate, StreamID: 0, Window: pendingConn})
						pendingConn = 0
					}
				case protocol.NetTunnelWindowUpdate:
					winMu.Lock()
					if f.StreamID == 0 {
						connCred += int64(f.Window)
					} else {
						streamCred += int64(f.Window)
					}
					winCond.Broadcast()
					winMu.Unlock()
				}
			}
		}()

		// Writer loop: send totalBytes in chunkSize frames obeying flow control.
		sent := 0
		for sent < totalBytes {
			n := min(chunkSize, totalBytes-sent)
			winMu.Lock()
			for streamCred < int64(n) || connCred < int64(n) {
				winCond.Wait()
			}
			streamCred -= int64(n)
			connCred -= int64(n)
			winMu.Unlock()
			sendFrame(protocol.NetTunnelFrame{Type: protocol.NetTunnelData, StreamID: 1, Data: payload[:n]})
			sent += n
		}
		<-readDone
		if recvBytes != totalBytes {
			b.Fatalf("received %d, want %d", recvBytes, totalBytes)
		}
		cancel()
		_ = clientT.Close(websocket.StatusNormalClosure, "")
		_ = serverT.Close(websocket.StatusNormalClosure, "")
		wg.Wait()
	}
}

func BenchmarkTunnelThroughput4MB(b *testing.B) {
	runTunnelTransfer(b, 4*1024*1024, 32*1024)
}

func BenchmarkTunnelSmallFrames1KB(b *testing.B) {
	runTunnelTransfer(b, 1024*1024, 1024)
}

func BenchmarkResolveDestinationIP(b *testing.B) {
	ctx := context.Background()
	fake := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := resolveDestination(ctx, fake, "10.0.0.5"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestIsBlockedIPBoundaries(t *testing.T) {
	cases := []struct {
		ip      string
		blocked bool
	}{
		{"169.254.0.0", true},
		{"169.254.169.254", true},
		{"169.254.255.255", true},
		{"169.253.255.255", false},
		{"169.255.0.0", false},
		{"100.100.100.200", true},
		{"100.100.100.201", false},
		{"::ffff:169.254.169.254", true},
		{"::ffff:10.0.0.1", false},
		{"fe7f::1", false},
		{"fe80::1", true},
		{"febf::ffff", true},
		{"fec0::1", false},
		{"fd00:ec2::254", true},
		{"fd00:ec2::253", false},
		{"127.0.0.1", false},
		{"::1", false},
	}
	for _, tc := range cases {
		a := netip.MustParseAddr(tc.ip)
		if got := IsBlockedIP(a); got != tc.blocked {
			t.Errorf("IsBlockedIP(%s) = %v, want %v", tc.ip, got, tc.blocked)
		}
	}
}
