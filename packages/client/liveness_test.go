//go:build !js

package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// slowConn reads as a link that brings about 200 KB a second.
type slowConn struct{ net.Conn }

func (s slowConn) Read(p []byte) (int, error) {
	time.Sleep(10 * time.Millisecond)
	return s.Conn.Read(p[:min(len(p), 2048)])
}

// connectShort connects to a daemon that says hello and then answers frames with reply, over a client that gives up after a second. The channel gets the error of the disconnect.
func connectShort(t *testing.T, handlers EventHandlers, wrap func(net.Conn) net.Conn, reply func(ctx context.Context, conn *websocket.Conn, env protocol.Envelope), tune ...func(*Client)) (*Client, <-chan error) {
	t.Helper()
	send := func(ctx context.Context, conn *websocket.Conn, env protocol.Envelope) {
		b, _ := json.Marshal(env)
		_ = conn.Write(ctx, websocket.MessageText, b)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			_ = json.Unmarshal(data, &env)
			if env.Type == protocol.EnvelopeHello {
				info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ServerID: "srv", ProtocolVersion: protocol.ProtocolVersion})
				send(r.Context(), conn, protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
			}
			reply(r.Context(), conn, env)
		}
	}))
	t.Cleanup(srv.Close)
	lost := make(chan error, 1)
	handlers.OnDisconnect = func(err error) { lost <- err }
	cl := New(Options{Dialer: func(ctx context.Context) (relay.Transport, error) {
		dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			relay.KeepReadBuffer(conn)
			return wrap(conn), nil
		}
		return dialWebSocket(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), "", &websocket.DialOptions{HTTPClient: &http.Client{Transport: &http.Transport{DialContext: dial}}})
	}}, handlers)
	cl.pingInterval, cl.silenceLimit = 100*time.Millisecond, time.Second
	for _, fn := range tune {
		fn(cl)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl, lost
}

func plain(conn net.Conn) net.Conn { return conn }

func pong(ctx context.Context, conn *websocket.Conn, env protocol.Envelope) {
	if env.Type != protocol.EnvelopePing {
		return
	}
	b, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopePong, Timestamp: env.Timestamp})
	_ = conn.Write(ctx, websocket.MessageText, b)
}

// A computer that went to sleep keeps its socket open and takes what is written to it.
func TestSilentDaemonDisconnects(t *testing.T) {
	_, lost := connectShort(t, EventHandlers{}, plain, func(context.Context, *websocket.Conn, protocol.Envelope) {})
	select {
	case err := <-lost:
		if !errors.Is(err, errSilent) {
			t.Fatalf("disconnected with %v, want %v", err, errSilent)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("a daemon that answers nothing still counts as connected")
	}
}

// patient leaves it to Probe to find out whether the daemon is there.
func patient(cl *Client) { cl.pingInterval, cl.silenceLimit = time.Hour, time.Hour }

// watched returns the liveness of the connection once something watches it, which is what Probe needs. That begins a moment after Connect.
func watched(t *testing.T, cl *Client) *liveness {
	t.Helper()
	live := cl.activeTransport.Load().live
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		live.mu.Lock()
		ok := live.drop != nil
		live.mu.Unlock()
		if ok {
			return live
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing watches the connection")
		}
	}
}

func TestProbeDropsAConnectionThatIsGone(t *testing.T) {
	cl, lost := connectShort(t, EventHandlers{}, plain, func(context.Context, *websocket.Conn, protocol.Envelope) {}, patient)
	watched(t, cl)
	cl.Probe(300 * time.Millisecond)
	select {
	case err := <-lost:
		if !errors.Is(err, errSilent) {
			t.Fatalf("disconnected with %v, want %v", err, errSilent)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("a daemon that does not answer the check still counts as connected")
	}
	cl.Probe(300 * time.Millisecond)
}

func TestProbeLeavesALivingConnectionAlone(t *testing.T) {
	var pings atomic.Int32
	cl, lost := connectShort(t, EventHandlers{}, plain, func(ctx context.Context, conn *websocket.Conn, env protocol.Envelope) {
		if env.Type == protocol.EnvelopePing {
			pings.Add(1)
			time.Sleep(200 * time.Millisecond)
		}
		pong(ctx, conn, env)
	}, patient)
	live := watched(t, cl)
	for range 3 {
		cl.Probe(2 * time.Second)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		live.mu.Lock()
		over := live.probe == 0
		live.mu.Unlock()
		if over {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the check goes on after the answer")
		}
	}
	if n := pings.Load(); n != 1 {
		t.Fatalf("three checks at once sent %d pings, want 1", n)
	}
	select {
	case err := <-lost:
		t.Fatalf("a daemon that answers was dropped: %v", err)
	case <-time.After(3 * time.Second):
	}
}

func TestProbeWaitsForASlowLink(t *testing.T) {
	const limit = 5 * time.Second
	l := &liveness{drop: func(error) {}}
	l.setReading(true)
	if !l.startProbe(7) || l.startProbe(8) {
		t.Fatal("two checks at once")
	}
	// The rest of an upload that runs goes out ahead of the ping, which waits for its turn.
	l.wrote(1 << 20)
	failed := func(ago time.Duration) bool {
		l.since, l.probeSince = time.Now().Add(-ago), time.Now().Add(-ago)
		_, failed := l.probed(7, limit)
		return failed
	}
	if failed(time.Minute) {
		t.Error("a ping that waits behind an upload was given no time to get out")
	}
	l.probeSent(7)
	l.wrote(1 << 30)
	if failed(time.Minute) {
		t.Error("a ping behind an upload was given no time to get through")
	}
	if !failed(time.Hour) {
		t.Error("an upload keeps a dead connection")
	}
	l.heard()
	if _, failed := l.probed(7, limit); failed {
		t.Error("failed while something arrives")
	}
	l.setReading(false)
	if failed(time.Hour) {
		t.Error("the time spent on a frame counts as silence")
	}
	l.answered(6)
	if over, _ := l.probed(7, limit); over {
		t.Error("the answer to an earlier ping ended the check")
	}
	l.answered(9)
	if over, failed := l.probed(7, limit); !over || failed {
		t.Errorf("after the answer: over %v, failed %v", over, failed)
	}
}

func TestIdleDaemonStaysConnected(t *testing.T) {
	_, lost := connectShort(t, EventHandlers{}, plain, pong)
	select {
	case err := <-lost:
		t.Fatalf("an idle daemon that answers pings was dropped: %v", err)
	case <-time.After(3 * time.Second):
	}
}

// The daemon answers after its hello, where the read loop looks for the answers to requests only.
func TestAPongAnswersThePingBeforeIt(t *testing.T) {
	for name, answer := range map[string]string{"as the daemon writes it": `{"type":"pong","timestamp":%d}`, "written another way": `{"type":"p\u006fng","timestamp":%d}`} {
		t.Run(name, func(t *testing.T) {
			cl, lost := connectShort(t, EventHandlers{}, plain, func(ctx context.Context, conn *websocket.Conn, env protocol.Envelope) {
				if env.Type == protocol.EnvelopePing {
					_ = conn.Write(ctx, websocket.MessageText, fmt.Appendf(nil, answer, env.Timestamp))
				}
			})
			live := cl.activeTransport.Load().live
			deadline := time.Now().Add(10 * time.Second)
			for {
				live.mu.Lock()
				ping, acked := live.ping, live.acked
				live.mu.Unlock()
				if ping == 0 && acked > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the ping sent at %d is still unanswered, %d bytes are known to have arrived", ping, acked)
				}
				time.Sleep(5 * time.Millisecond)
			}
			select {
			case err := <-lost:
				t.Fatalf("disconnected: %v", err)
			default:
			}
		})
	}
}

// The answers to the pings wait behind a frame that takes longer than the limit to arrive.
func TestLargeFrameOnSlowLinkStaysConnected(t *testing.T) {
	arrived := make(chan struct{})
	handlers := EventHandlers{OnEvent: func(protocol.SessionMessage) { close(arrived) }}
	_, lost := connectShort(t, handlers, func(conn net.Conn) net.Conn { return slowConn{conn} }, func(ctx context.Context, conn *websocket.Conn, env protocol.Envelope) {
		if env.Type != protocol.EnvelopeHello {
			pong(ctx, conn, env)
			return
		}
		data, _ := json.Marshal(strings.Repeat("x", 512*1024))
		msg, _ := json.Marshal(protocol.SessionMessage{Type: "test.large", Data: data})
		b, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: msg})
		_ = conn.Write(ctx, websocket.MessageText, b)
	})
	select {
	case <-arrived:
	case err := <-lost:
		t.Fatalf("dropped while a frame was arriving: %v", err)
	case <-time.After(60 * time.Second):
		t.Fatal("the frame did not arrive")
	}
}

func TestSilenceAllowsForWhatIsSentAhead(t *testing.T) {
	ago := func(l *liveness, d time.Duration) { l.since = time.Now().Add(-d) }
	l := &liveness{}
	l.setReading(true)
	ago(l, time.Hour)
	if l.silent(silenceLimit) {
		t.Error("silent without an unanswered ping")
	}
	l.wrote(5 << 20)
	l.pinged(1)
	ago(l, 5*time.Minute)
	if l.silent(silenceLimit) {
		t.Error("a ping behind a 5 MB upload was given no time to get through")
	}
	ago(l, time.Hour)
	if !l.silent(silenceLimit) {
		t.Error("an upload keeps a dead connection forever")
	}
	l.answered(1)
	l.pinged(2)
	ago(l, silenceLimit+time.Second)
	if !l.silent(silenceLimit) {
		t.Error("an upload that arrived still delays the check")
	}
	l.setReading(false)
	ago(l, time.Hour)
	if l.silent(silenceLimit) {
		t.Error("the time spent on a frame counts as silence")
	}
}
