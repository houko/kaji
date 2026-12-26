package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

type benchFrame struct {
	typ  websocket.MessageType
	data []byte
}

type benchMemTransport struct {
	readCh  chan benchFrame
	writeCh chan benchFrame
	closed  chan struct{}
	once    sync.Once
}

func newBenchMemTransport(buf int) *benchMemTransport {
	return &benchMemTransport{
		readCh:  make(chan benchFrame, buf),
		writeCh: make(chan benchFrame, buf),
		closed:  make(chan struct{}),
	}
}

func (t *benchMemTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case f := <-t.readCh:
		return f.typ, f.data, nil
	case <-t.closed:
		return 0, nil, io.EOF
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (t *benchMemTransport) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	select {
	case t.writeCh <- benchFrame{typ: typ, data: data}:
		return nil
	case <-t.closed:
		return io.ErrClosedPipe
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *benchMemTransport) Close(code websocket.StatusCode, reason string) error {
	t.once.Do(func() { close(t.closed) })
	return nil
}

func connectBenchClient(b *testing.B, handlers EventHandlers) (*Client, *benchMemTransport) {
	b.Helper()
	tr := newBenchMemTransport(256)
	cl := New(Options{
		ClientID: "bench-client",
		Dialer: func(ctx context.Context) (relay.Transport, error) {
			return tr, nil
		},
	}, handlers)

	infoPayload, _ := json.Marshal(protocol.ServerInfoPayload{
		Status:             "server_info",
		ServerID:           "srv-bench",
		Hostname:           "bench",
		Version:            "1.0.0",
		ProtocolVersion:    protocol.ProtocolVersion,
		MinProtocolVersion: protocol.MinProtocolVersion,
	})
	infoEnv, _ := json.Marshal(protocol.Envelope{
		Type:    protocol.EnvelopeStatus,
		Payload: infoPayload,
	})

	go func() {
		<-tr.writeCh // consume hello
		tr.readCh <- benchFrame{typ: websocket.MessageText, data: infoEnv}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		b.Fatal(err)
	}
	return cl, tr
}

func BenchmarkClientEventDispatch_StreamEvents(b *testing.B) {
	ev := protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: "se-1",
		TurnID:    "turn-1",
		Delta:     "streaming token delta chunk ",
		Timestamp: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC),
		Row: &protocol.TimelineRow{
			SessionID: "se-1",
			Epoch:     1,
			Sequence:  100,
			Item: protocol.TimelineItem{
				Type: protocol.TimelineAssistantMessage,
				ID:   "msg-100",
				Text: "streaming token delta chunk for timeline event dispatch benchmark",
			},
		},
	}
	evData, _ := json.Marshal(ev)
	smBytes, _ := json.Marshal(protocol.SessionMessage{Type: protocol.MsgSessionStreamEvent, Data: evData})
	wire, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})

	done := make(chan struct{}, 1)
	var count int
	target := 0
	cl, tr := connectBenchClient(b, EventHandlers{
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			count++
			if count == target {
				done <- struct{}{}
			}
		},
	})
	defer cl.Close()

	b.ReportAllocs()
	b.ResetTimer()
	target = b.N
	count = 0
	if b.N > 0 {
		go func() {
			for i := 0; i < b.N; i++ {
				tr.readCh <- benchFrame{typ: websocket.MessageText, data: wire}
			}
		}()
		<-done
	}
	b.StopTimer()
}

func BenchmarkClientRPCRoundTrip(b *testing.B) {
	cl, tr := connectBenchClient(b, EventHandlers{})
	defer cl.Close()

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		respData := json.RawMessage(`{"sessionId":"se-1","epoch":1,"rows":[],"hasMore":false,"lastSequence":100}`)
		for {
			select {
			case <-stop:
				return
			case f := <-tr.writeCh:
				var env protocol.Envelope
				if json.Unmarshal(f.data, &env) != nil || env.Type != protocol.EnvelopeSession {
					continue
				}
				var req protocol.SessionMessage
				if json.Unmarshal(env.Payload, &req) != nil {
					continue
				}
				smBytes, _ := json.Marshal(protocol.SessionMessage{
					Type:      protocol.MsgFetchTimelineResp,
					RequestID: req.RequestID,
					Data:      respData,
				})
				wire, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
				tr.readCh <- benchFrame{typ: websocket.MessageText, data: wire}
			}
		}
	}()

	ctx := context.Background()
	req := protocol.FetchTimelineRequest{SessionID: "se-1", AfterSequence: 50, Limit: 40}
	var out protocol.FetchTimelineResponse
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := cl.Call(ctx, protocol.MsgFetchTimelineReq, req, &out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkClientNotify(b *testing.B) {
	cl, tr := connectBenchClient(b, EventHandlers{})
	defer cl.Close()

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-tr.writeCh:
			}
		}
	}()

	ctx := context.Background()
	payload := protocol.RemoteDesktopInput{
		StreamID: 1,
		Kind:     protocol.RemoteInputMove,
		X:        0.5,
		Y:        0.25,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := cl.Notify(ctx, protocol.MsgRemoteDesktopInput, payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDirectoryMirror_5000Items(b *testing.B) {
	sessions := make([]protocol.SessionSnapshot, 5000)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%05d", i),
			WorkspaceID: fmt.Sprintf("ws-%03d", i%100),
			Title:       "Session",
		}
	}
	resp := protocol.DirectoryChangesResponse{
		Mode:     protocol.DirectoryModeSnapshot,
		Sessions: sessions,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m := NewDirectoryMirror()
		m.Apply(resp)
		_ = m.Sessions()
	}
}

func BenchmarkClientTerminalBinaryDispatch(b *testing.B) {
	cl := New(Options{ClientID: "bench-term"}, EventHandlers{})
	tc := &TerminalConn{
		client: cl,
		Info:   protocol.TerminalInfo{ID: "term-1", Slot: 1},
		outCh:  make(chan []byte, 4),
	}
	cl.termSlots[1] = tc

	chunk := make([]byte, 4096)
	frame := protocol.EncodeTerminalFrame(protocol.TerminalOpOutput, 1, chunk)

	b.SetBytes(int64(len(chunk)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cl.dispatchBinary(frame)
		<-tc.outCh
	}
}

func TestEncodeSessionFrameParity(t *testing.T) {
	cases := []struct {
		name    string
		msgType string
		reqID   string
		data    any
	}{
		{"nil data", protocol.MsgProjectListReq, "rpc-1", nil},
		{"struct data", protocol.MsgFetchTimelineReq, "rpc-2", protocol.FetchTimelineRequest{SessionID: "se-1", AfterSequence: 10, Limit: 40}},
		{"notify no reqID", protocol.MsgClientHeartbeat, "", protocol.ClientHeartbeat{DeviceType: "desktop", AppVisible: true}},
		{"special chars", `custom"type`, "rpc-3", map[string]string{"k": "a<b>&\"c\""}},
		{"raw json", protocol.MsgSessionStreamEvent, "", json.RawMessage(`{"x":1}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encodeSessionFrame(tc.msgType, tc.reqID, tc.data)
			if err != nil {
				t.Fatal(err)
			}
			var raw json.RawMessage
			if tc.data != nil {
				raw, err = protocol.MarshalSessionPayload(tc.data)
				if err != nil {
					t.Fatal(err)
				}
			}
			smBytes, err := json.Marshal(protocol.SessionMessage{Type: tc.msgType, RequestID: tc.reqID, Data: raw})
			if err != nil {
				t.Fatal(err)
			}
			want, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Fatalf("mismatch:\n got: %s\nwant: %s", got, want)
			}
		})
	}
}

type benchTunnelTransport struct {
	rx     chan benchFrame
	tx     chan benchFrame
	closed chan struct{}
	once   sync.Once
}

func newBenchTunnelTransportPair() (*benchTunnelTransport, *benchTunnelTransport) {
	a2b := make(chan benchFrame, 512)
	b2a := make(chan benchFrame, 512)
	a := &benchTunnelTransport{rx: b2a, tx: a2b, closed: make(chan struct{})}
	b := &benchTunnelTransport{rx: a2b, tx: b2a, closed: make(chan struct{})}
	return a, b
}

func (t *benchTunnelTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case f := <-t.rx:
		return f.typ, f.data, nil
	case <-t.closed:
		return 0, nil, io.EOF
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (t *benchTunnelTransport) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case t.tx <- benchFrame{typ: typ, data: cp}:
		return nil
	case <-t.closed:
		return io.ErrClosedPipe
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *benchTunnelTransport) Close(websocket.StatusCode, string) error {
	t.once.Do(func() { close(t.closed) })
	return nil
}

// runMockTunnelEchoPeer implements a minimal daemon-side echo server over serverT obeying NetTunnel flow control.
func runMockTunnelEchoPeer(ctx context.Context, serverT relay.Transport) {
	var (
		mu         sync.Mutex
		cond       = sync.NewCond(&mu)
		streamCred = int64(protocol.NetTunnelInitialStreamWindow)
		connCred   = int64(protocol.NetTunnelInitialConnWindow)
		closed     bool
		echoCh     = make(chan []byte, 512)
		streamID   uint32
		writeMu    sync.Mutex
	)
	send := func(f protocol.NetTunnelFrame) error {
		raw, err := protocol.EncodeNetTunnelFrame(f)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		return serverT.Write(ctx, websocket.MessageBinary, raw)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	defer func() {
		mu.Lock()
		closed = true
		cond.Broadcast()
		mu.Unlock()
		close(echoCh)
		wg.Wait()
	}()

	go func() {
		defer wg.Done()
		for data := range echoCh {
			sent := 0
			for sent < len(data) {
				mu.Lock()
				for !closed && (streamCred <= 0 || connCred <= 0) {
					cond.Wait()
				}
				if closed {
					mu.Unlock()
					return
				}
				chunk := int64(len(data) - sent)
				chunk = min(chunk, streamCred, connCred, protocol.NetTunnelMaxDataPayload)
				streamCred -= chunk
				connCred -= chunk
				sid := streamID
				mu.Unlock()
				if err := send(protocol.NetTunnelFrame{
					Type:     protocol.NetTunnelData,
					StreamID: sid,
					Data:     data[sent : sent+int(chunk)],
				}); err != nil {
					return
				}
				sent += int(chunk)
			}
		}
	}()

	var pendingStream, pendingConn uint32
	for {
		mt, raw, err := serverT.Read(ctx)
		if err != nil {
			break
		}
		if mt != websocket.MessageBinary {
			continue
		}
		f, err := protocol.DecodeNetTunnelFrame(raw)
		if err != nil {
			break
		}
		switch f.Type {
		case protocol.NetTunnelOpen:
			mu.Lock()
			streamID = f.StreamID
			mu.Unlock()
			_ = send(protocol.NetTunnelFrame{
				Type:     protocol.NetTunnelOpened,
				StreamID: f.StreamID,
				Window:   protocol.NetTunnelInitialStreamWindow,
			})
		case protocol.NetTunnelData:
			n := uint32(len(f.Data))
			pendingStream += n
			pendingConn += n
			if pendingStream >= protocol.NetTunnelInitialStreamWindow/4 {
				_ = send(protocol.NetTunnelFrame{Type: protocol.NetTunnelWindowUpdate, StreamID: f.StreamID, Window: pendingStream})
				pendingStream = 0
			}
			if pendingConn >= protocol.NetTunnelInitialConnWindow/8 {
				_ = send(protocol.NetTunnelFrame{Type: protocol.NetTunnelWindowUpdate, StreamID: 0, Window: pendingConn})
				pendingConn = 0
			}
			echoCh <- f.Data
		case protocol.NetTunnelWindowUpdate:
			mu.Lock()
			if f.StreamID == 0 {
				connCred += int64(f.Window)
			} else {
				streamCred += int64(f.Window)
			}
			cond.Broadcast()
			mu.Unlock()
		case protocol.NetTunnelClose:
			return
		}
	}
}

func runClientNetTunnelBench(b *testing.B, totalBytes, chunkSize int) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), chunkSize/16)
	readBuf := make([]byte, chunkSize)
	b.SetBytes(int64(totalBytes * 2))
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		clientT, serverT := newBenchTunnelTransportPair()
		ctx, cancel := context.WithCancel(context.Background())

		var peerWG sync.WaitGroup
		peerWG.Add(1)
		go func() {
			defer peerWG.Done()
			runMockTunnelEchoPeer(ctx, serverT)
		}()

		nt := newNetTunnel(clientT)
		conn, err := nt.Dial(ctx, "127.0.0.1", 8080)
		if err != nil {
			b.Fatal(err)
		}

		writeErr := make(chan error, 1)
		go func() {
			sent := 0
			for sent < totalBytes {
				n := min(chunkSize, totalBytes-sent)
				w, err := conn.Write(payload[:n])
				if err != nil {
					writeErr <- err
					return
				}
				sent += w
			}
			writeErr <- nil
		}()

		got := 0
		for got < totalBytes {
			n, err := conn.Read(readBuf)
			if err != nil {
				b.Fatal(err)
			}
			got += n
		}
		if err := <-writeErr; err != nil {
			b.Fatal(err)
		}
		_ = conn.Close()
		_ = nt.Close()
		cancel()
		_ = clientT.Close(websocket.StatusNormalClosure, "")
		_ = serverT.Close(websocket.StatusNormalClosure, "")
		peerWG.Wait()
	}
}

func BenchmarkClientNetTunnelThroughput(b *testing.B) {
	runClientNetTunnelBench(b, 4*1024*1024, 32*1024)
}

func BenchmarkClientNetTunnelSmallFrames(b *testing.B) {
	runClientNetTunnelBench(b, 1024*1024, 1024)
}

func TestParseIncomingSessionEnvelopeParity(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantOK    bool
		wantSess  bool
		wantRPCID uint64
		wantHasID bool
	}{
		{
			name:     "stream event",
			raw:      `{"type":"session","payload":{"type":"session_stream","data":{"sessionId":"se-1","delta":"hello \"world\" {}"}}}`,
			wantOK:   true,
			wantSess: true,
		},
		{
			name:      "rpc response",
			raw:       `{"type":"session","payload":{"type":"fetch_timeline_response","requestId":"rpc-1z","data":{"rows":[1,2,{"k":"v"}]}}}`,
			wantOK:    true,
			wantSess:  true,
			wantRPCID: 71,
			wantHasID: true,
		},
		{
			name:      "reordered with whitespace and extra fields",
			raw:       " { \"extra\" : [1, {\"a\":\"b\"}], \"payload\" : { \"subscribe\" : true , \"subscriptionId\" : \"sub-9\" , \"code\" : \"E_1\" , \"error\" : \"nope\" , \"data\" : null , \"requestId\" : \"rpc-a\" , \"type\" : \"rpc_error\" } , \"type\" : \"session\" } ",
			wantOK:    true,
			wantSess:  true,
			wantRPCID: 10,
			wantHasID: true,
		},
		{
			name:     "non-session pong",
			raw:      `{"type":"pong","timestamp":1735123456789}`,
			wantOK:   true,
			wantSess: false,
		},
		{
			name:   "escaped error falls back",
			raw:    `{"type":"session","payload":{"type":"rpc_error","error":"line1\nline2"}}`,
			wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sm, rpcID, hasRPCID, isSess, ok := parseIncomingSessionEnvelope([]byte(tc.raw))
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if isSess != tc.wantSess {
				t.Fatalf("isSess = %v, want %v", isSess, tc.wantSess)
			}
			if hasRPCID != tc.wantHasID || rpcID != tc.wantRPCID {
				t.Fatalf("rpcID = (%d, %v), want (%d, %v)", rpcID, hasRPCID, tc.wantRPCID, tc.wantHasID)
			}
			if !isSess {
				return
			}
			var ref incomingSessionEnvelope
			if err := json.Unmarshal([]byte(tc.raw), &ref); err != nil {
				t.Fatal(err)
			}
			if sm.Type != ref.Payload.Type || sm.SubscriptionID != ref.Payload.SubscriptionID ||
				sm.Subscribe != ref.Payload.Subscribe || sm.Error != ref.Payload.Error ||
				sm.Code != ref.Payload.Code || string(sm.Data) != string(ref.Payload.Data) {
				t.Fatalf("parity mismatch:\n got: %+v (data=%s)\nwant: %+v (data=%s)", sm, sm.Data, ref.Payload, ref.Payload.Data)
			}
		})
	}
}

func TestEncodeSessionFrameIDParity(t *testing.T) {
	for _, id := range []uint64{1, 35, 36, 123456789} {
		got, err := encodeSessionFrameID(protocol.MsgFetchTimelineReq, id, protocol.FetchTimelineRequest{SessionID: "se-1", Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		want, err := encodeSessionFrame(protocol.MsgFetchTimelineReq, fmt.Sprintf("rpc-%s", fmt.Sprint(id)), nil)
		_ = want
		ref, err := encodeSessionFrame(protocol.MsgFetchTimelineReq, "rpc-"+func(v uint64) string {
			const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
			var b [16]byte
			i := len(b)
			for v > 0 {
				i--
				b[i] = digits[v%36]
				v /= 36
			}
			return string(b[i:])
		}(id), protocol.FetchTimelineRequest{SessionID: "se-1", Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(ref) {
			t.Fatalf("id=%d mismatch:\n got: %s\nwant: %s", id, got, ref)
		}
	}
}

func TestNetTunnelChunkRingWrapAndPartialRead(t *testing.T) {
	clientT, serverT := newBenchTunnelTransportPair()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer clientT.Close(websocket.StatusNormalClosure, "")
	defer serverT.Close(websocket.StatusNormalClosure, "")

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		runMockTunnelEchoPeer(ctx, serverT)
	}()
	defer wg.Wait()

	nt := newNetTunnel(clientT)
	defer nt.Close()
	conn, err := nt.Dial(ctx, "127.0.0.1", 8080)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// Send 50 small chunks (> initial 32-slot ring) and read back with odd-sized buffer to exercise ring growth, wrap-around, and partial reads.
	const chunks = 50
	var want []byte
	for i := 0; i < chunks; i++ {
		msg := fmt.Sprintf("chunk-%03d-", i)
		want = append(want, msg...)
		if _, err := conn.Write([]byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	got := make([]byte, 0, len(want))
	buf := make([]byte, 7)
	for len(got) < len(want) {
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, buf[:n]...)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("mismatch: got %d bytes, want %d bytes", len(got), len(want))
	}
}

func TestParseFastStreamEventParity(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		expect bool
	}{
		{
			name:   "timeline delta with UTC fractional timestamp",
			raw:    `{"type":"timeline","sessionId":"se-1","turnId":"turn-9","delta":"hello world","timestamp":"2026-12-25T10:20:30.123456Z","row":{"sessionId":"se-1","epoch":2,"sequence":42,"retired":false,"timestamp":"2026-12-25T10:20:30Z","item":{"type":"assistant_message","id":"m-1","text":"hi there"}}}`,
			expect: true,
		},
		{
			name:   "turn completed no row",
			raw:    `{"type":"turn_completed","sessionId":"se-2","turnId":"t-2","reason":"done","timestamp":"2026-12-25T10:20:30Z"}`,
			expect: true,
		},
		{
			name:   "null row",
			raw:    `{"type":"turn_started","sessionId":"se-3","row":null}`,
			expect: true,
		},
		{
			name:   "escaped string fast path",
			raw:    `{"type":"timeline","sessionId":"se-1","delta":"line1\nline2"}`,
			expect: true,
		},
		{
			name:   "unicode escape falls back",
			raw:    `{"type":"timeline","sessionId":"se-1","delta":"line1\u003cline2"}`,
			expect: false,
		},
		{
			name:   "nested permission falls back",
			raw:    `{"type":"permission_request","sessionId":"se-1","permission":{"requestId":"p1"}}`,
			expect: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got protocol.SessionStreamEvent
			ok := parseFastStreamEvent([]byte(tc.raw), &got)
			if ok != tc.expect {
				t.Fatalf("parseFastStreamEvent ok=%v, want %v", ok, tc.expect)
			}
			if !ok {
				if got != (protocol.SessionStreamEvent{}) {
					t.Fatalf("failed parse left dirty event: %+v", got)
				}
				return
			}
			var want protocol.SessionStreamEvent
			if err := json.Unmarshal([]byte(tc.raw), &want); err != nil {
				t.Fatal(err)
			}
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(want)
			if string(gotJSON) != string(wantJSON) {
				t.Fatalf("mismatch:\n got: %s\nwant: %s", gotJSON, wantJSON)
			}
		})
	}
}

func TestDirectoryMirrorOrderAndMutations(t *testing.T) {
	m := NewDirectoryMirror()
	m.Apply(protocol.DirectoryChangesResponse{
		Mode: protocol.DirectoryModeSnapshot,
		Sessions: []protocol.SessionSnapshot{
			{ID: "s1", Title: "one"},
			{ID: "s2", Title: "two"},
			{ID: "s3", Title: "three"},
		},
	})
	// Update s2 in-place (order preserved), remove s1, add s4, then re-add s1 (goes to end).
	m.Apply(protocol.DirectoryChangesResponse{
		Mode: protocol.DirectoryModeChanges,
		Sessions: []protocol.SessionSnapshot{
			{ID: "s2", Title: "two-v2"},
			{ID: "s4", Title: "four"},
		},
		RemovedSessions: []string{"s1"},
	})
	m.Apply(protocol.DirectoryChangesResponse{
		Mode:     protocol.DirectoryModeChanges,
		Sessions: []protocol.SessionSnapshot{{ID: "s1", Title: "one-new"}},
	})
	got := m.Sessions()
	wantIDs := []string{"s2", "s3", "s4", "s1"}
	if len(got) != len(wantIDs) {
		t.Fatalf("len=%d, want %d", len(got), len(wantIDs))
	}
	for i, id := range wantIDs {
		if got[i].ID != id {
			t.Fatalf("idx %d: got %q, want %q", i, got[i].ID, id)
		}
	}
	if got[0].Title != "two-v2" || got[3].Title != "one-new" {
		t.Fatalf("unexpected titles: %+v", got)
	}
	// Mutating returned slice must not mutate mirror.
	got[0].Title = "mutated"
	if m.Sessions()[0].Title != "two-v2" {
		t.Fatal("returned slice aliased internal state")
	}
}

func TestEncodeRouteFrameAndCompactValueParity(t *testing.T) {
	for _, tc := range []struct {
		name string
		typ  websocket.MessageType
		data []byte
	}{
		{"text", websocket.MessageText, []byte(`{"type":"ping","timestamp":123}`)},
		{"binary", websocket.MessageBinary, []byte{0x01, 0x02, 0xff, 0x00, 0x7f}},
		{"empty text", websocket.MessageText, nil},
		{"empty binary", websocket.MessageBinary, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encodeRouteFrame("route-42", tc.typ, tc.data)
			if err != nil {
				t.Fatal(err)
			}
			f := protocol.HostRouteFrame{RouteID: "route-42"}
			if tc.typ == websocket.MessageBinary {
				f.IsBin = true
				f.Binary = tc.data
			} else {
				f.Text = string(tc.data)
			}
			want, err := encodeSessionFrame(protocol.MsgHubRouteFrame, "", f)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Fatalf("mismatch:\n got: %s\nwant: %s", got, want)
			}
		})
	}

	// Verify fast struct/map encoders match encoding/json byte-for-byte.
	values := []any{
		protocol.RemoteDesktopInput{StreamID: 7, Kind: protocol.RemoteInputMove, X: 0.5, Y: 0.25, Modifiers: []string{"shift", "cmd"}},
		protocol.FetchTimelineRequest{SessionID: "se-1", AfterSequence: 12, Limit: 50, WholeTurns: true},
		map[string]string{"b": "2", "a": "1"},
		map[string]bool{"includeArchived": true, "all": false},
		map[string]any{"z": 1, "a": "ok", "b": true, "n": nil},
	}
	for i, v := range values {
		got, err := encodeSessionFrame("test_msg", "rpc-1", v)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		raw, err := protocol.MarshalSessionPayload(v)
		if err != nil {
			t.Fatal(err)
		}
		smBytes, _ := json.Marshal(protocol.SessionMessage{Type: "test_msg", RequestID: "rpc-1", Data: raw})
		want, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
		if string(got) != string(want) {
			t.Fatalf("case %d mismatch:\n got: %s\nwant: %s", i, got, want)
		}
	}
}

func BenchmarkEncodeRouteFrame_Text(b *testing.B) {
	payload := []byte(`{"type":"session","payload":{"type":"session_stream","data":{"sessionId":"se-1","delta":"token"}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := encodeRouteFrame("route-1", websocket.MessageText, payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncodeRouteFrame_Binary4KB(b *testing.B) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 256)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := encodeRouteFrame("route-1", websocket.MessageBinary, payload); err != nil {
			b.Fatal(err)
		}
	}
}

func TestWriteJSONStringEscapingParity(t *testing.T) {
	var allASCII []byte
	for b := 0; b < 0x80; b++ {
		allASCII = append(allASCII, byte(b))
	}
	samples := []string{
		"",
		"plain-ascii-123",
		`{"type":"session","html":"<script>&</script>","quote":"a\"b\\c","nl":"x\ny\rz\tw"}`,
		string(allASCII),
		"prefix-" + string(allASCII) + "-suffix",
		"hello 世界 \u2028 line \u2029 para",
		"escaped-then-utf8 \"quote\" 日本語",
		string([]byte{0x61, 0xff, 0xfe, 0x62}),
	}
	pe := encodeBufPool.Get().(*pooledClientEncoder)
	defer encodeBufPool.Put(pe)
	for i, s := range samples {
		pe.buf.Reset()
		if err := pe.writeJSONString(s); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		want, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(pe.buf.Bytes(), want) {
			t.Fatalf("case %d mismatch:\n got: %s\nwant: %s", i, pe.buf.Bytes(), want)
		}
	}
}

func TestDirectoryMirrorRepeatedSnapshotAndLazyIndex(t *testing.T) {
	m := NewDirectoryMirror()
	// Snapshot 1: 4 sessions, then immediately read without any incremental changes (index stays nil).
	m.Apply(protocol.DirectoryChangesResponse{
		Mode: protocol.DirectoryModeSnapshot,
		Sessions: []protocol.SessionSnapshot{
			{ID: "s1", Title: "one"},
			{ID: "s2", Title: "two"},
			{ID: "s3", Title: "three"},
			{ID: "s4", Title: "four"},
		},
	})
	if got := m.Sessions(); len(got) != 4 || got[0].ID != "s1" || got[3].ID != "s4" {
		t.Fatalf("snap1: %+v", got)
	}
	// Snapshot 2: smaller snapshot reuses backing slice and clears tail.
	m.Apply(protocol.DirectoryChangesResponse{
		Mode: protocol.DirectoryModeSnapshot,
		Sessions: []protocol.SessionSnapshot{
			{ID: "s10", Title: "ten"},
			{ID: "s20", Title: "twenty"},
		},
	})
	// Incremental update triggers lazy index build from snapshot 2.
	m.Apply(protocol.DirectoryChangesResponse{
		Mode: protocol.DirectoryModeChanges,
		Sessions: []protocol.SessionSnapshot{
			{ID: "s20", Title: "twenty-v2"},
			{ID: "s30", Title: "thirty"},
		},
		RemovedSessions: []string{"s10"},
	})
	got := m.Sessions()
	if len(got) != 2 || got[0].ID != "s20" || got[0].Title != "twenty-v2" || got[1].ID != "s30" {
		t.Fatalf("after changes: %+v", got)
	}
}

func BenchmarkDirectoryMirror_5000Items_Resync(b *testing.B) {
	sessions := make([]protocol.SessionSnapshot, 5000)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%05d", i),
			WorkspaceID: fmt.Sprintf("ws-%03d", i%100),
			Title:       "Session",
		}
	}
	resp := protocol.DirectoryChangesResponse{
		Mode:     protocol.DirectoryModeSnapshot,
		Sessions: sessions,
	}
	m := NewDirectoryMirror()
	m.Apply(resp)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Apply(resp)
	}
}
