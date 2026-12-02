package protocol

import (
	"bytes"
	"testing"
)

func TestNetTunnelCodecRoundTrip(t *testing.T) {
	frames := []NetTunnelFrame{
		{Type: NetTunnelOpen, StreamID: 1, Host: "localhost", Port: 3000},
		{Type: NetTunnelOpened, StreamID: 1, Window: NetTunnelInitialStreamWindow},
		{Type: NetTunnelData, StreamID: 1, Data: []byte("payload")},
		{Type: NetTunnelWindowUpdate, StreamID: 0, Window: 42},
		{Type: NetTunnelHalfClose, StreamID: 1},
		{Type: NetTunnelClose, StreamID: 1, Reason: NetTunnelClosePolicyDenied, Message: "blocked"},
		{Type: NetTunnelPing, Data: []byte{1, 2}},
		{Type: NetTunnelPong},
	}
	for _, f := range frames {
		b, err := EncodeNetTunnelFrame(f)
		if err != nil {
			t.Fatalf("encode %v: %v", f.Type, err)
		}
		if b[0] != NetTunnelVersion || len(b) < NetTunnelHeaderBytes {
			t.Fatalf("bad header for %v", f.Type)
		}
		got, err := DecodeNetTunnelFrame(b)
		if err != nil {
			t.Fatalf("decode %v: %v", f.Type, err)
		}
		if got.Type != f.Type || got.StreamID != f.StreamID || got.Host != f.Host || got.Port != f.Port || got.Window != f.Window || got.Reason != f.Reason || got.Message != f.Message || !bytes.Equal(got.Data, f.Data) {
			t.Fatalf("round trip mismatch: %+v != %+v", got, f)
		}
	}
}

func TestNetTunnelCodecMatchesPaseoOpenLayout(t *testing.T) {
	b, err := EncodeNetTunnelFrame(NetTunnelFrame{Type: NetTunnelOpen, StreamID: 7, Host: "a", Port: 80})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{1, 1, 0, 0, 0, 0, 0, 7, 0, 0, 0, 5, 0, 0, 0, 0, 0, 80, 0, 1, 'a'}
	if !bytes.Equal(b, want) {
		t.Fatalf("open frame layout %v, want %v", b, want)
	}
}

func TestNetTunnelCodecRejectsInvalidFrames(t *testing.T) {
	if _, err := EncodeNetTunnelFrame(NetTunnelFrame{Type: NetTunnelData, StreamID: 0}); err == nil {
		t.Fatal("data on stream 0 must be rejected")
	}
	if _, err := EncodeNetTunnelFrame(NetTunnelFrame{Type: NetTunnelData, StreamID: 1, Data: make([]byte, NetTunnelMaxDataPayload+1)}); err == nil {
		t.Fatal("oversized data must be rejected")
	}
	good, _ := EncodeNetTunnelFrame(NetTunnelFrame{Type: NetTunnelHalfClose, StreamID: 3})
	bad := append([]byte(nil), good...)
	bad[0] = 2
	if _, err := DecodeNetTunnelFrame(bad); err == nil {
		t.Fatal("unsupported version must be rejected")
	}
	bad = append([]byte(nil), good...)
	bad[15] = 1
	if _, err := DecodeNetTunnelFrame(bad); err == nil {
		t.Fatal("reserved bits must be rejected")
	}
	if _, err := DecodeNetTunnelFrame(append(good, 0)); err == nil {
		t.Fatal("length mismatch must be rejected")
	}
	if _, err := DecodeNetTunnelFrame(good[:10]); err == nil {
		t.Fatal("truncated header must be rejected")
	}
}
