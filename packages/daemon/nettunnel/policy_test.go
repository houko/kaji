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

func TestDestinationPolicy(t *testing.T) {
	blocked := []string{"169.254.169.254", "100.100.100.200", "fe80::1", "fd00:ec2::254", "::ffff:169.254.169.254"}
	for _, ip := range blocked {
		if !IsBlockedIP(netip.MustParseAddr(ip)) {
			t.Errorf("%s must be blocked", ip)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "::1", "100.64.1.2"} {
		if IsBlockedIP(netip.MustParseAddr(ip)) {
			t.Errorf("%s must be allowed", ip)
		}
	}
	fake := func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "rebind.example" {
			return []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("169.254.169.254")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("10.0.0.2")}, nil
	}
	ctx := context.Background()
	for _, h := range []string{"metadata.google.internal", "foo.metadata.goog", "rebind.example", "[fe80::1]"} {
		if _, err := resolveDestination(ctx, fake, h); err == nil {
			t.Errorf("%s must be denied", h)
		}
	}
	if addrs, err := resolveDestination(ctx, fake, "dev.example"); err != nil || len(addrs) != 1 {
		t.Fatalf("allowed host: %v %v", addrs, err)
	}
	if addrs, err := resolveDestination(ctx, fake, "localhost"); err != nil || !addrs[0].IsLoopback() {
		t.Fatalf("localhost: %v %v", addrs, err)
	}
}

func TestTicketsAreSingleUseAndRevocable(t *testing.T) {
	s := NewService(Options{})
	a := s.IssueTicket("owner-a")
	b := s.IssueTicket("owner-b")
	if owner, ok := s.RedeemTicket(a.Ticket); !ok || owner != "owner-a" {
		t.Fatal("ticket must redeem once")
	}
	if _, ok := s.RedeemTicket(a.Ticket); ok {
		t.Fatal("ticket must not redeem twice")
	}
	s.RevokeOwner("owner-b")
	if _, ok := s.RedeemTicket(b.Ticket); ok {
		t.Fatal("revoked ticket must not redeem")
	}
}

func TestSessionFlowControlAndEcho(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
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
	port := ln.Addr().(*net.TCPAddr).Port

	svc := NewService(Options{})
	defer svc.Close()

	clientT, serverT := newMemTransportPair()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		svc.Serve(ctx, serverT, "test")
	}()

	sendFrame := func(f protocol.NetTunnelFrame) {
		raw, err := protocol.EncodeNetTunnelFrame(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := clientT.Write(ctx, websocket.MessageBinary, raw); err != nil {
			t.Fatal(err)
		}
	}

	sendFrame(protocol.NetTunnelFrame{Type: protocol.NetTunnelOpen, StreamID: 1, Host: "127.0.0.1", Port: uint16(port)})
	_, raw, err := clientT.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := protocol.DecodeNetTunnelFrame(raw)
	if err != nil || opened.Type != protocol.NetTunnelOpened {
		t.Fatalf("expected Opened, got %+v %v", opened, err)
	}

	// Send 1.5 MiB (exceeds 512 KiB stream window) in mixed chunk sizes and verify exact byte-for-byte echo.
	want := bytes.Repeat([]byte("tunnel-flow-control-check-012345"), 48*1024)
	var (
		winMu      sync.Mutex
		winCond    = sync.NewCond(&winMu)
		streamCred = int64(opened.Window)
		connCred   = int64(protocol.NetTunnelInitialConnWindow)
		got        bytes.Buffer
		readDone   = make(chan struct{})
	)
	got.Grow(len(want))

	go func() {
		defer close(readDone)
		var pStream, pConn uint32
		for got.Len() < len(want) {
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
				got.Write(f.Data)
				n := uint32(len(f.Data))
				pStream += n
				pConn += n
				if pStream >= 64*1024 {
					sendFrame(protocol.NetTunnelFrame{Type: protocol.NetTunnelWindowUpdate, StreamID: 1, Window: pStream})
					pStream = 0
				}
				if pConn >= 256*1024 {
					sendFrame(protocol.NetTunnelFrame{Type: protocol.NetTunnelWindowUpdate, StreamID: 0, Window: pConn})
					pConn = 0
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

	chunkSizes := []int{777, 4096, 16384, 32768}
	sent := 0
	for i := 0; sent < len(want); i++ {
		n := min(chunkSizes[i%len(chunkSizes)], len(want)-sent)
		winMu.Lock()
		for streamCred < int64(n) || connCred < int64(n) {
			winCond.Wait()
		}
		streamCred -= int64(n)
		connCred -= int64(n)
		winMu.Unlock()
		sendFrame(protocol.NetTunnelFrame{Type: protocol.NetTunnelData, StreamID: 1, Data: want[sent : sent+n]})
		sent += n
	}
	<-readDone
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("echo mismatch: got %d bytes, want %d bytes", got.Len(), len(want))
	}
	cancel()
	_ = clientT.Close(websocket.StatusNormalClosure, "")
	_ = serverT.Close(websocket.StatusNormalClosure, "")
	wg.Wait()
}
