//go:build !js

package server

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func populateReflectValueServer(v reflect.Value, seed int) {
	if !v.CanSet() {
		return
	}
	if v.Type() == reflect.TypeOf(time.Time{}) {
		v.Set(reflect.ValueOf(time.Date(2026, 12, 26, 10, seed%60, (seed*7)%60, (seed%999)*1000000, time.UTC)))
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(seed + 1))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(seed + 1))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(seed+1) * 0.125)
	case reflect.String:
		v.SetString("val<\"&\n>_" + string(rune('a'+(seed%26))))
	case reflect.Pointer:
		elem := reflect.New(v.Type().Elem())
		populateReflectValueServer(elem.Elem(), seed+1)
		v.Set(elem)
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			v.SetBytes([]byte("raw"))
			return
		}
		sl := reflect.MakeSlice(v.Type(), 1, 1)
		populateReflectValueServer(sl.Index(0), seed+1)
		v.Set(sl)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k := reflect.New(v.Type().Key()).Elem()
		populateReflectValueServer(k, seed+1)
		val := reflect.New(v.Type().Elem()).Elem()
		if val.Kind() == reflect.Interface {
			val.Set(reflect.ValueOf("anyval"))
		} else {
			populateReflectValueServer(val, seed+2)
		}
		m.SetMapIndex(k, val)
		v.Set(m)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				populateReflectValueServer(v.Field(i), seed+i+1)
			}
		}
	}
}

func TestPass6ServerFastCodecsFieldByFieldParity(t *testing.T) {
	if !timelineItemFastEncode || !timelineRowFastEncode || !streamEventFastEncode || !fetchTimelineFastEncode || !sessionSnapshotFastEncode || !connectedClientFastEncode || !usageHistoryFastEncode || !remoteDesktopInputFastDecode {
		t.Fatalf("fast codec guard tripped")
	}

	t.Run("SessionSnapshot_All57Fields", func(t *testing.T) {
		st := reflect.TypeFor[protocol.SessionSnapshot]()
		if st.NumField() != 57 {
			t.Fatalf("expected 57 fields, got %d", st.NumField())
		}
		for i := 0; i < st.NumField(); i++ {
			f := st.Field(i)
			t.Run(f.Name, func(t *testing.T) {
				var snap protocol.SessionSnapshot
				populateReflectValueServer(reflect.ValueOf(&snap).Elem().Field(i), i+1)
				got, err := marshalSessionUpdateBytes(&snap)
				if err != nil {
					t.Fatalf("marshalSessionUpdateBytes: %v", err)
				}
				raw, _ := protocol.MarshalSessionPayload(snap)
				smBytes, _ := json.Marshal(protocol.SessionMessage{Type: protocol.MsgSessionUpdateEvent, Data: raw})
				want, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
				if !bytes.Equal(got, want) {
					t.Fatalf("wire mismatch:\n got: %s\nwant: %s", got, want)
				}
			})
		}

		// Verify combined new fields take fast path and match stdlib byte-for-byte.
		snap := sampleRichSessionSnapshot(time.Date(2026, 12, 26, 10, 30, 0, 123456000, time.UTC))
		fastOut, usedFast := appendSessionSnapshotJSONFast(nil, &snap)
		if !usedFast {
			t.Fatal("expected appendSessionSnapshotJSONFast fast path for rich session")
		}
		wantOut, _ := json.Marshal(&snap)
		if !bytes.Equal(fastOut, wantOut) {
			t.Fatalf("rich session mismatch:\n got: %s\nwant: %s", fastOut, wantOut)
		}
	})

	t.Run("TimelineItem_All38Fields", func(t *testing.T) {
		tt := reflect.TypeFor[protocol.TimelineItem]()
		if tt.NumField() != 38 {
			t.Fatalf("expected 38 fields, got %d", tt.NumField())
		}
		now := time.Date(2026, 12, 26, 10, 30, 0, 0, time.UTC)
		for i := 0; i < tt.NumField(); i++ {
			f := tt.Field(i)
			t.Run(f.Name, func(t *testing.T) {
				var it protocol.TimelineItem
				it.Type = protocol.TimelineAssistantMessage
				populateReflectValueServer(reflect.ValueOf(&it).Elem().Field(i), i+1)
				ev := protocol.SessionStreamEvent{
					Type:      protocol.StreamTimeline,
					SessionID: "se-1",
					Timestamp: now,
					Row: &protocol.TimelineRow{
						SessionID: "se-1",
						Epoch:     1,
						Sequence:  1,
						Timestamp: now,
						Item:      it,
					},
				}
				got, err := marshalStreamEventBytes(&ev)
				if err != nil {
					t.Fatalf("marshalStreamEventBytes: %v", err)
				}
				raw, _ := protocol.MarshalSessionPayload(ev)
				smBytes, _ := json.Marshal(protocol.SessionMessage{Type: protocol.MsgSessionStreamEvent, Data: raw})
				want, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
				if !bytes.Equal(got, want) {
					t.Fatalf("wire mismatch:\n got: %s\nwant: %s", got, want)
				}
			})
		}

		// Verify new timeline fields hit fast path.
		it := protocol.TimelineItem{
			Type:        protocol.TimelineAssistantMessage,
			Repeat:      &protocol.TurnRepeat{Tool: "Bash", Calls: 5},
			Retry:       &protocol.TurnRetry{Attempt: 2, Max: 5, WaitSeconds: 30, Error: "529"},
			Handover:    &protocol.ModelHandover{FromModel: "m1", ToModel: "m2", Error: "quota"},
			TurnDiff:    &protocol.TurnDiffStat{Additions: 10, Deletions: 2, Files: 1, SharedWorktree: true},
			TurnUsage:   &protocol.SessionUsage{InputTokens: 100, CachedInputTokens: 50, OutputTokens: 25, TotalCostUSD: 0.015},
			Interrupted: protocol.TurnInterruptedStopped,
		}
		fastOut, usedFast := appendTimelineItemJSONFast(nil, &it)
		if !usedFast {
			t.Fatal("expected appendTimelineItemJSONFast fast path for new fields")
		}
		wantOut, _ := json.Marshal(&it)
		if !bytes.Equal(fastOut, wantOut) {
			t.Fatalf("fast timeline mismatch:\n got: %s\nwant: %s", fastOut, wantOut)
		}
	})

	t.Run("FetchTimelineResponse_All13Fields", func(t *testing.T) {
		ft := reflect.TypeFor[protocol.FetchTimelineResponse]()
		if ft.NumField() != 13 {
			t.Fatalf("expected 13 fields, got %d", ft.NumField())
		}
		for i := 0; i < ft.NumField(); i++ {
			f := ft.Field(i)
			t.Run(f.Name, func(t *testing.T) {
				var resp protocol.FetchTimelineResponse
				populateReflectValueServer(reflect.ValueOf(&resp).Elem().Field(i), i+1)
				got, err := marshalSessionReply(protocol.MsgFetchTimelineResp, "req-1", "", "", true, resp)
				if err != nil {
					t.Fatalf("marshalSessionReply: %v", err)
				}
				raw, _ := protocol.MarshalSessionPayload(resp)
				smBytes, _ := json.Marshal(protocol.SessionMessage{Type: protocol.MsgFetchTimelineResp, RequestID: "req-1", Data: raw})
				want, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
				if !bytes.Equal(got, want) {
					t.Fatalf("wire mismatch:\n got: %s\nwant: %s", got, want)
				}
			})
		}

		// Verify RetiredSequences now hits fast path!
		resp := protocol.FetchTimelineResponse{
			SessionID:        "se-1",
			Epoch:            2,
			Rows:             []protocol.TimelineRow{},
			HasMore:          false,
			LastSequence:     10,
			Direction:        protocol.TimelineDirectionAfter,
			RetiredSequences: []int64{2, 5, 9},
		}
		fastOut, usedFast := appendFetchTimelineResponseJSONFast(nil, &resp)
		if !usedFast {
			t.Fatal("expected appendFetchTimelineResponseJSONFast fast path with RetiredSequences")
		}
		wantOut, _ := json.Marshal(&resp)
		if !bytes.Equal(fastOut, wantOut) {
			t.Fatalf("FetchTimelineResponse RetiredSequences mismatch:\n got: %s\nwant: %s", fastOut, wantOut)
		}
	})

	t.Run("UsageHistory", func(t *testing.T) {
		now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
		since := now.AddDate(0, 0, -7)
		cases := []protocol.UsageHistory{
			{},
			{Rows: []protocol.UsageHistoryRow{}},
			{
				Since: &since,
				Rows: []protocol.UsageHistoryRow{
					{
						Start:             now,
						Provider:          "claude",
						Model:             "claude-opus-4-6",
						ProjectID:         "p-1",
						Project:           `Proj "A" <1> & 2`,
						Turns:             5,
						InputTokens:       1234,
						CachedInputTokens: 5678,
						OutputTokens:      910,
						CostUSD:           0.123456,
					},
				},
			},
		}
		for i, h := range cases {
			fastOut, usedFast := appendUsageHistoryJSONFast(nil, &h)
			if !usedFast {
				t.Fatalf("case %d: expected fast path", i)
			}
			wantOut, _ := json.Marshal(&h)
			if !bytes.Equal(fastOut, wantOut) {
				t.Fatalf("case %d mismatch:\n got: %s\nwant: %s", i, fastOut, wantOut)
			}
		}
	})

	t.Run("RemoteDesktopInput", func(t *testing.T) {
		cases := []struct {
			raw        string
			expectFast bool
		}{
			{`{"streamId":7,"kind":"move","x":0.4512,"y":0.7834}`, true},
			{`{"streamId":1,"kind":"click","x":0.5,"y":0.5,"button":"left","clicks":2}`, true},
			{`{"streamId":2,"kind":"scroll","x":0.1,"y":0.2,"dx":-3,"dy":5}`, true},
			{`{"streamId":3,"kind":"key","key":"enter","down":true,"up":false,"modifiers":null}`, true},
			{`{"streamId":4,"kind":"text","text":"hello world"}`, true},
			{`{"streamId":5,"kind":"key","key":"c","modifiers":["cmd"]}`, false},
			{`{"streamId":6,"kind":"text","text":"line1\nline2"}`, false},
		}
		for i, tc := range cases {
			var want protocol.RemoteDesktopInput
			if err := json.Unmarshal([]byte(tc.raw), &want); err != nil {
				t.Fatalf("case %d stdlib err: %v", i, err)
			}
			var got protocol.RemoteDesktopInput
			usedFast := decodeRemoteDesktopInputFast([]byte(tc.raw), &got)
			if usedFast != tc.expectFast {
				t.Fatalf("case %d: usedFast=%v want %v", i, usedFast, tc.expectFast)
			}
			if !usedFast {
				if err := json.Unmarshal([]byte(tc.raw), &got); err != nil {
					t.Fatalf("case %d fallback err: %v", i, err)
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("case %d mismatch:\n got: %#v\nwant: %#v", i, got, want)
			}
		}
	})
}

func TestPass6DirectoryHasherDetectsEverySessionFieldMutation(t *testing.T) {
	if !projectTypedFast || !workspaceTypedFast || !sessionTypedFast {
		t.Fatalf("directory typed fast guard tripped: proj=%v ws=%v sess=%v", projectTypedFast, workspaceTypedFast, sessionTypedFast)
	}
	sh := newStructHasher()
	st := reflect.TypeFor[protocol.SessionSnapshot]()
	var empty protocol.SessionSnapshot
	baseFP := sh.hashSessionSnapshot(&empty)
	for i := 0; i < st.NumField(); i++ {
		f := st.Field(i)
		if !f.IsExported() || f.Tag.Get("json") == "-" {
			continue
		}
		var mutated protocol.SessionSnapshot
		populateReflectValueServer(reflect.ValueOf(&mutated).Elem().Field(i), i+1)
		if fp := sh.hashSessionSnapshot(&mutated); fp == baseFP {
			t.Errorf("hashSessionSnapshot did not detect mutation of field %s", f.Name)
		}
	}
}

func TestPass6EventHooksRingBufferWrapAround(t *testing.T) {
	d := &Daemon{}
	d.control = &controlCenter{
		local:          &controlHost{serverID: "srv-1", name: "local", online: true, sessions: map[string]protocol.ControlSession{}},
		hosts:          map[string]*controlHost{},
		hostByServerID: map[string]*controlHost{},
		tasks:          map[string]store.ControlTask{},
		taskBySession:  map[[2]string]string{},
		sender:         eventhooks.New("srv-1", "", func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{} }, nil),
	}
	h := &eventHooks{
		d:        d,
		sender:   eventhooks.New("srv-1", "", func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{} }, nil),
		sessions: map[string]protocol.ControlSession{},
		idle:     map[string]*time.Timer{},
		epoch:    "ep-wrap",
		watchers: map[*wsClient]struct{}{},
	}
	total := eventLogSize + 37
	for i := 0; i < total; i++ {
		h.record(protocol.HookEvent{Type: protocol.HookSessionIdle}, false)
	}

	// Request missed events across wrap boundary.
	client := &wsClient{id: "w1"}
	res := h.watch(client, protocol.ControlWatchRequest{Epoch: "ep-wrap", After: int64(total - 10)})
	if !res.Resumed || len(res.Missed) != 10 {
		t.Fatalf("resumed=%v len=%d", res.Resumed, len(res.Missed))
	}
	for i, ce := range res.Missed {
		wantSeq := int64(total - 10 + 1 + i)
		if ce.Sequence != wantSeq {
			t.Fatalf("missed[%d].Sequence=%d, want %d", i, ce.Sequence, wantSeq)
		}
	}

	// Request full ring buffer.
	resFull := h.watch(client, protocol.ControlWatchRequest{Epoch: "ep-wrap", After: int64(total - eventLogSize)})
	if !resFull.Resumed || len(resFull.Missed) != eventLogSize {
		t.Fatalf("full: resumed=%v len=%d", resFull.Resumed, len(resFull.Missed))
	}
	if resFull.Missed[0].Sequence != int64(total-eventLogSize+1) || resFull.Missed[eventLogSize-1].Sequence != int64(total) {
		t.Fatalf("full bounds: first=%d last=%d", resFull.Missed[0].Sequence, resFull.Missed[eventLogSize-1].Sequence)
	}

	// Request older than ring buffer -> not resumed.
	resOld := h.watch(client, protocol.ControlWatchRequest{Epoch: "ep-wrap", After: int64(total - eventLogSize - 1)})
	if resOld.Resumed || len(resOld.Missed) != 0 {
		t.Fatalf("old: resumed=%v len=%d", resOld.Resumed, len(resOld.Missed))
	}
}
