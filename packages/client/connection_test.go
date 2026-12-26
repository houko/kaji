//go:build !js

package client

import (
	"bytes"
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// tunnelPeer is the daemon's end of a net tunnel whose client end a test reads and writes.
type tunnelPeer struct {
	t   *testing.T
	ctx context.Context
	tr  *benchTunnelTransport
}

func newTunnelPeer(t *testing.T) (*NetTunnel, *tunnelPeer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	near, far := newBenchTunnelTransportPair()
	nt := newNetTunnel(near)
	t.Cleanup(func() { _ = nt.Close() })
	return nt, &tunnelPeer{t: t, ctx: ctx, tr: far}
}

func (p *tunnelPeer) send(f protocol.NetTunnelFrame) {
	p.t.Helper()
	raw, err := protocol.EncodeNetTunnelFrame(f)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := p.tr.Write(p.ctx, websocket.MessageBinary, raw); err != nil {
		p.t.Fatal(err)
	}
}

// next returns the client's next frame that match accepts.
func (p *tunnelPeer) next(what string, match func(protocol.NetTunnelFrame) bool) protocol.NetTunnelFrame {
	p.t.Helper()
	for {
		_, raw, err := p.tr.Read(p.ctx)
		if err != nil {
			p.t.Fatalf("the client sent no %s: %v", what, err)
		}
		f, err := protocol.DecodeNetTunnelFrame(raw)
		if err != nil {
			p.t.Fatal(err)
		}
		if match(f) {
			return f
		}
	}
}

func (p *tunnelPeer) sendData(id uint32, bytesTotal int) {
	p.t.Helper()
	chunk := make([]byte, protocol.NetTunnelMaxDataPayload)
	for sent := 0; sent < bytesTotal; sent += len(chunk) {
		p.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelData, StreamID: id, Data: chunk})
	}
}

// synced returns once the client has handled every frame sent so far.
func (p *tunnelPeer) synced() {
	p.t.Helper()
	p.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelPing, Data: []byte("sync")})
	p.next("pong", func(f protocol.NetTunnelFrame) bool { return f.Type == protocol.NetTunnelPong })
}

func (p *tunnelPeer) dial(nt *NetTunnel) *TunnelConn {
	p.t.Helper()
	type dialed struct {
		conn io.Closer
		err  error
	}
	done := make(chan dialed, 1)
	go func() {
		conn, err := nt.Dial(p.ctx, "localhost", 80)
		done <- dialed{conn, err}
	}()
	open := p.next("open", func(f protocol.NetTunnelFrame) bool { return f.Type == protocol.NetTunnelOpen })
	p.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelOpened, StreamID: open.StreamID, Window: protocol.NetTunnelInitialStreamWindow})
	d := <-done
	if d.err != nil {
		p.t.Fatal(d.err)
	}
	return d.conn.(*TunnelConn)
}

// wantConnCredit waits until the client gave n bytes back to the window that all streams share.
func (p *tunnelPeer) wantConnCredit(n int) {
	p.t.Helper()
	for got := 0; got < n; {
		f := p.next("credit for the connection", func(f protocol.NetTunnelFrame) bool {
			return f.Type == protocol.NetTunnelWindowUpdate && f.StreamID == 0
		})
		got += int(f.Window)
	}
}

// All streams of a tunnel share one window, so bytes that nobody reads any more must be given back to it, or the tunnel stops after enough cancelled downloads.
func TestNetTunnelCreditsDataOfAClosedStream(t *testing.T) {
	nt, daemon := newTunnelPeer(t)
	s := daemon.dial(nt)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// What was on its way when the client closed the stream.
	daemon.sendData(s.id, clientConnWindowUpdateThreshold)
	daemon.wantConnCredit(clientConnWindowUpdateThreshold)
}

func TestNetTunnelCreditsDataReadAfterTheDaemonClosed(t *testing.T) {
	nt, daemon := newTunnelPeer(t)
	s := daemon.dial(nt)
	daemon.sendData(s.id, clientConnWindowUpdateThreshold)
	daemon.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelClose, StreamID: s.id, Reason: protocol.NetTunnelCloseNormal})
	daemon.synced()
	got, err := io.Copy(io.Discard, s)
	if err != nil || got != clientConnWindowUpdateThreshold {
		t.Fatalf("read %d bytes, %v", got, err)
	}
	daemon.wantConnCredit(clientConnWindowUpdateThreshold)
}

// A host is closed while a file still arrives from it: frames keep coming until Close has returned, so that some of them meet it. Under -race this also fails without a panic.
func TestCloseWhileAFileArrives(t *testing.T) {
	frame := protocol.EncodeFileTransferFrame(protocol.FileOpChunk, 1, []byte("part"))
	for range 5000 {
		c := New(Options{}, EventHandlers{})
		c.fileStreams[1] = &pendingFileStream{ch: make(chan protocol.FileTransferFrame, 64)}
		arriving, closed := make(chan struct{}), make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			c.dispatchBinary(bytes.Clone(frame))
			close(arriving)
			for {
				select {
				case <-closed:
					return
				default:
					c.dispatchBinary(bytes.Clone(frame))
				}
			}
		})
		<-arriving
		_ = c.Close()
		close(closed)
		wg.Wait()
	}
}
