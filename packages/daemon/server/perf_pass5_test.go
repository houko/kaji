//go:build !js

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass5FastSessionEncodersWireParity(t *testing.T) {
	if !timelineItemFastEncode || !timelineRowFastEncode || !streamEventFastEncode || !fetchTimelineFastEncode || !sessionSnapshotFastEncode || !connectedClientFastEncode {
		t.Fatalf("fast encoder guard tripped: item=%v row=%v stream=%v fetch=%v snap=%v client=%v",
			timelineItemFastEncode, timelineRowFastEncode, streamEventFastEncode,
			fetchTimelineFastEncode, sessionSnapshotFastEncode, connectedClientFastEncode)
	}
	now := time.Date(2026, 12, 25, 15, 30, 45, 123456000, time.UTC)
	exit0 := 0

	t.Run("SessionStreamEvent", func(t *testing.T) {
		events := []protocol.SessionStreamEvent{
			{
				Type:      protocol.StreamTimeline,
				SessionID: "se-1",
				TurnID:    "turn-1",
				Delta:     "Hello \"world\" <tag> & café\nline2\u2028\u2029",
				Timestamp: now,
			},
			{
				Type:      protocol.StreamTimeline,
				SessionID: "se-2",
				TurnID:    "turn-2",
				Timestamp: now,
				Row: &protocol.TimelineRow{
					SessionID: "se-2",
					Epoch:     2,
					Sequence:  7,
					Retired:   true,
					Timestamp: now,
					Item: protocol.TimelineItem{
						Type:       protocol.TimelineToolCall,
						ID:         "tc-1",
						TurnID:     "turn-2",
						CallID:     "call-1",
						ToolName:   "Bash",
						ToolStatus: protocol.ToolCallCompleted,
						Detail: &protocol.ToolCallDetail{
							Type:     protocol.ToolDetailShell,
							Command:  "go test ./...",
							ExitCode: &exit0,
							Output:   "PASS\nok\tpkg\n",
						},
					},
				},
			},
			{
				Type:      protocol.StreamTurnCompleted,
				SessionID: "se-3",
				Timestamp: now,
				Usage:     &protocol.SessionUsage{InputTokens: 10, OutputTokens: 20},
			},
		}
		for i, ev := range events {
			got, err := marshalStreamEventBytes(&ev)
			if err != nil {
				t.Fatalf("case %d: %v", i, err)
			}
			raw, _ := protocol.MarshalSessionPayload(ev)
			smBytes, _ := json.Marshal(protocol.SessionMessage{Type: protocol.MsgSessionStreamEvent, Data: raw})
			want, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
			if string(got) != string(want) {
				t.Fatalf("case %d mismatch:\n got: %s\nwant: %s", i, got, want)
			}
		}
	})

	t.Run("SessionSnapshot", func(t *testing.T) {
		snaps := []protocol.SessionSnapshot{
			{
				ID:          "se-1",
				WorkspaceID: "ws-1",
				Title:       `Fix "bug" <fast> & clean`,
				Provider:    "claude",
				Model:       "claude-opus-4-6",
				Status:      protocol.SessionStatusRunning,
				Labels:      map[string]string{"b": "2", "a": "1"},
				Epoch:       1,
				LastSequence: 12,
				CreatedAt:   now,
				UpdatedAt:   now,
				Muted:       true,
				MutedUntil:  &now,
			},
			{
				ID:          "se-fb",
				WorkspaceID: "ws-1",
				Title:       "Fallback with usage",
				Provider:    "codex",
				Status:      protocol.SessionStatusIdle,
				Usage:       &protocol.SessionUsage{InputTokens: 50},
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		}
		for i, snap := range snaps {
			got, err := marshalSessionUpdateBytes(&snap)
			if err != nil {
				t.Fatalf("case %d: %v", i, err)
			}
			raw, _ := protocol.MarshalSessionPayload(snap)
			smBytes, _ := json.Marshal(protocol.SessionMessage{Type: protocol.MsgSessionUpdateEvent, Data: raw})
			want, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
			if string(got) != string(want) {
				t.Fatalf("case %d mismatch:\n got: %s\nwant: %s", i, got, want)
			}
		}
	})

	t.Run("FetchTimelineResponse", func(t *testing.T) {
		resp := protocol.FetchTimelineResponse{
			SessionID:    "se-1",
			Epoch:        1,
			HasMore:      true,
			LastSequence: 10,
			Direction:    protocol.TimelineDirectionBefore,
			Reset:        true,
			StaleCursor:  true,
			StartCursor:  &protocol.TimelineCursor{Epoch: 1, Seq: 1},
			EndCursor:    &protocol.TimelineCursor{Epoch: 1, Seq: 2},
			HasOlder:     true,
			HasNewer:     true,
			Rows: []protocol.TimelineRow{
				{
					SessionID: "se-1",
					Epoch:     1,
					Sequence:  1,
					Timestamp: now,
					Item: protocol.TimelineItem{
						Type:   protocol.TimelineAssistantMessage,
						ID:     "m-1",
						TurnID: "t-1",
						Text:   "Hello <world> & \"friends\"\nnext line",
					},
				},
				{
					SessionID: "se-1",
					Epoch:     1,
					Sequence:  2,
					Timestamp: now,
					Item: protocol.TimelineItem{
						Type:       protocol.TimelineToolCall,
						ID:         "tc-2",
						TurnID:     "t-1",
						CallID:     "c-2",
						ToolName:   "Edit",
						ToolStatus: protocol.ToolCallCompleted,
						Detail: &protocol.ToolCallDetail{
							Type:     protocol.ToolDetailEdit,
							FilePath: "/repo/a.go",
							ExitCode: &exit0,
						},
					},
				},
			},
		}
		got, err := marshalSessionReply(protocol.MsgFetchTimelineResp, "req-42", "", "", true, resp)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := protocol.MarshalSessionPayload(resp)
		smBytes, _ := json.Marshal(protocol.SessionMessage{Type: protocol.MsgFetchTimelineResp, RequestID: "req-42", Data: raw})
		want, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
		if string(got) != string(want) {
			t.Fatalf("FetchTimelineResponse mismatch:\n got: %s\nwant: %s", got, want)
		}
	})

	t.Run("ConnectedClientSplit", func(t *testing.T) {
		cases := []protocol.ConnectedClient{
			{
				SessionID:     "sock-1",
				ClientID:      "cli-1",
				Name:          `Evan's "Mac" <pro>`,
				Platform:      "darwin",
				ClientType:    protocol.ClientDesktop,
				AppVersion:    "1.2.3",
				PrincipalID:   "owner",
				PrincipalName: "Owner",
				Transport:     protocol.SessionTransportLocal,
				RemoteAddr:    "127.0.0.1:12345",
				Permissions:   []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceWrite},
				ConnectedAt:   now,
				ViaHostLink:   true,
			},
			{
				SessionID:   "sock-2",
				PrincipalID: "owner",
				Transport:   protocol.SessionTransportDirect,
				Permissions: nil,
				ConnectedAt: now,
			},
		}
		for i, cc := range cases {
			buf, bOff, ok := appendConnectedClientSplitJSON(nil, &cc)
			if !ok {
				t.Fatalf("case %d: fast path returned false", i)
			}
			wantNormal, _ := json.Marshal(cc)
			if string(buf) != string(wantNormal) {
				t.Fatalf("case %d normal mismatch:\n got: %s\nwant: %s", i, buf, wantNormal)
			}
			ccCur := cc
			ccCur.IsCurrentSession = true
			wantCur, _ := json.Marshal(ccCur)
			gotCur := append(append(append([]byte(nil), buf[:bOff]...), "true"...), buf[bOff+len("false"):]...)
			if string(gotCur) != string(wantCur) {
				t.Fatalf("case %d current mismatch:\n got: %s\nwant: %s", i, gotCur, wantCur)
			}
		}
	})
}

func TestDecodeClientHeartbeatFastParity(t *testing.T) {
	cases := []string{
		`{"deviceType":"desktop","focusedSessionId":" se-1 ","splitSessionId":"se-2","focusedTerminalId":"term-1","lastActivityAt":"2026-12-25T15:30:45.123456Z","appVisible":true,"appVisibilityChangedAt":"2026-12-25T15:00:00Z"}`,
		`{"clientId":"cli-1","activeWorkspaceId":"ws-1","focused":true}`,
		`{"deviceType":"mobile","appVisible":false,"lastActivityAt":"2026-12-25T15:30:45+09:00"}`,
		`{"deviceType":"web","focusedSessionId":"se-\u0031"}`,
		`{}`,
	}
	for i, raw := range cases {
		var want protocol.ClientHeartbeat
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatalf("case %d stdlib err: %v", i, err)
		}
		var got protocol.ClientHeartbeat
		if !decodeClientHeartbeatFast([]byte(raw), &got) {
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatalf("case %d fallback err: %v", i, err)
			}
		} else {
			// Match handleAttentionSessionRPC trimming on want.
			want.FocusedSessionID = trimSpace(want.FocusedSessionID)
			want.SplitSessionID = trimSpace(want.SplitSessionID)
			want.FocusedTerminalID = trimSpace(want.FocusedTerminalID)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d mismatch:\n got: %+v\nwant: %+v", i, got, want)
		}
	}
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}

func TestWriteWatchdogLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := newWriteWatchdog(cancel)
	defer w.disarm()

	// Repeated arm/disarm cycles must never fire prematurely.
	for i := 0; i < 50; i++ {
		w.arm(200 * time.Millisecond)
		if err := ctx.Err(); err != nil {
			t.Fatalf("iter %d: unexpected err %v", i, err)
		}
		w.disarm()
	}

	// Timeout fires when armed and not disarmed.
	w.arm(15 * time.Millisecond)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("writeWatchdog did not cancel on timeout")
	}

	// Timer already fired before disarm resets timer cleanly on next arm.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	w2 := newWriteWatchdog(cancel2)
	defer w2.disarm()
	w2.arm(time.Nanosecond)
	select {
	case <-ctx2.Done():
	case <-time.After(time.Second):
		t.Fatal("w2 did not cancel on nanosecond timeout")
	}
	w2.disarm()

	// Disarm + re-arm cycle does not cancel prematurely.
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	w3 := newWriteWatchdog(cancel3)
	defer w3.disarm()
	w3.arm(time.Minute)
	w3.disarm()
	w3.arm(time.Minute)
	if ctx3.Err() != nil {
		t.Fatalf("unexpected cancel after re-arm: %v", ctx3.Err())
	}
}

func TestSubscriptionHubConcurrentRace(t *testing.T) {
	d := &Daemon{
		clients: make(map[string]*wsClient),
	}
	perms := newSessionPermissions(protocol.AllDaemonPermissions)
	clients := make([]*wsClient, 20)
	stops := make([]func(), 20)
	for i := range clients {
		c, stop := makeBenchClient(fmt.Sprintf("race-%d", i), perms, true)
		d.addClient(c)
		clients[i] = c
		stops[i] = func() {
			d.removeClient(c)
			stop()
		}
	}
	defer func() {
		for _, s := range stops {
			s()
		}
	}()

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			ev := protocol.SessionStreamEvent{
				Type:      protocol.StreamTimeline,
				SessionID: fmt.Sprintf("se-%d", id%3),
				Delta:     "chunk",
				Timestamp: time.Now().UTC(),
			}
			for i := 0; i < 200; i++ {
				d.broadcastStreamEvent(&ev)
			}
		}(g)
	}
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			c := clients[id]
			for i := 0; i < 100; i++ {
				subID := c.subs.addTimeline([]string{fmt.Sprintf("se-%d", i%3)})
				c.subs.release(subID)
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkBroadcastStreamEvent_Typed_ZeroSubscribers(b *testing.B) {
	d := newBenchDaemon(b)
	clients := registerBenchClients(b, d, 500, true)
	for i, c := range clients {
		c.subs.addTimeline([]string{fmt.Sprintf("se-other-%d", i)})
	}
	ev := protocol.SessionStreamEvent{
		SessionID: "se-unwatched",
		TurnID:    "turn-1",
		Type:      protocol.StreamTimeline,
		Delta:     "Streaming assistant output chunk nobody is currently watching.",
		Timestamp: time.Now().UTC(),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.broadcastStreamEvent(&ev)
	}
}

func BenchmarkBroadcastStreamEvent_Typed_Selective(b *testing.B) {
	d := newBenchDaemon(b)
	clients := registerBenchClients(b, d, 500, true)
	for i, c := range clients {
		if i < 2 {
			c.subs.addTimeline([]string{"se-hot"})
		} else {
			c.subs.addTimeline([]string{fmt.Sprintf("se-other-%d", i)})
		}
	}
	ev := protocol.SessionStreamEvent{
		SessionID: "se-hot",
		TurnID:    "turn-1",
		Type:      protocol.StreamTimeline,
		Delta:     "Streaming assistant output chunk with realistic markdown payload.",
		Timestamp: time.Now().UTC(),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.broadcastStreamEvent(&ev)
	}
}

func BenchmarkBroadcastSessionUpdate_Typed_AllClients(b *testing.B) {
	d := newBenchDaemon(b)
	registerBenchClients(b, d, 200, false)
	ev := protocol.SessionSnapshot{
		ID:          "se-bench-1",
		WorkspaceID: "ws-bench-1",
		Title:       "Refactor websocket hub fanout",
		Provider:    "claude",
		Model:       "claude-opus-4-6",
		Status:      protocol.SessionStatusRunning,
		UpdatedAt:   time.Now().UTC(),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.broadcastSessionUpdate(&ev)
	}
}

func BenchmarkWritePump_WriteWatchdog(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watchdog := newWriteWatchdog(cancel)
	defer watchdog.disarm()
	tr := benchNoopTransport{}
	payload := []byte(`{"type":"session","payload":{"type":"session_stream","data":{"type":"timeline","sessionId":"se-1","delta":"hello"}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		watchdog.arm(writeTimeout(len(payload)))
		if err := tr.Write(ctx, websocket.MessageText, payload); err != nil {
			b.Fatal(err)
		}
		watchdog.disarm()
	}
}

func BenchmarkWritePump_ContextWithTimeout(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := benchNoopTransport{}
	payload := []byte(`{"type":"session","payload":{"type":"session_stream","data":{"type":"timeline","sessionId":"se-1","delta":"hello"}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		wctx, wcancel := context.WithTimeout(ctx, writeTimeout(len(payload)))
		if err := tr.Write(wctx, websocket.MessageText, payload); err != nil {
			b.Fatal(err)
		}
		wcancel()
	}
}
