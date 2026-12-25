//go:build !js

package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func setupBenchNoisePair(b *testing.B) (*SecureChannel, *SecureChannel) {
	b.Helper()
	kp, err := GenerateKeyPair()
	if err != nil {
		b.Fatal(err)
	}
	init := NewNoiseNKInitiator(kp.PublicKey, nil)
	resp := NewNoiseNKResponder(kp, nil)
	m1, err := init.WriteMessage(nil)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := resp.ReadMessage(m1); err != nil {
		b.Fatal(err)
	}
	m2, err := resp.WriteMessage(nil)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := init.ReadMessage(m2); err != nil {
		b.Fatal(err)
	}
	cSend, cRecv, err := init.Split()
	if err != nil {
		b.Fatal(err)
	}
	dSend, dRecv, err := resp.Split()
	if err != nil {
		b.Fatal(err)
	}
	return NewNoiseSecureChannel(cSend, cRecv), NewNoiseSecureChannel(dSend, dRecv)
}

func BenchmarkSecureChannel_SealOpen_1KB(b *testing.B) {
	cCh, dCh := setupBenchNoisePair(b)
	payload := make([]byte, 1024)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sealed, err := cCh.Seal(FrameBinary, payload)
		if err != nil {
			b.Fatal(err)
		}
		if _, _, err := dCh.Open(sealed); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSecureChannel_SealOpen_32KB(b *testing.B) {
	cCh, dCh := setupBenchNoisePair(b)
	payload := make([]byte, 32*1024)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sealed, err := cCh.Seal(FrameBinary, payload)
		if err != nil {
			b.Fatal(err)
		}
		if _, _, err := dCh.Open(sealed); err != nil {
			b.Fatal(err)
		}
	}
}

func benchSecureTransportThroughput(b *testing.B, msgSize int) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	kp, err := GenerateKeyPair()
	if err != nil {
		b.Fatal(err)
	}
	daemonReady := make(chan *SecureTransport, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn.SetReadLimit(1 << 20)
		st, err := HandshakeServer(ctx, conn, kp)
		if err != nil {
			return
		}
		daemonReady <- st
		<-ctx.Done()
	}))
	defer srv.Close()

	cConn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		b.Fatal(err)
	}
	cConn.SetReadLimit(1 << 20)
	defer cConn.CloseNow()

	cTransport, err := HandshakeClient(ctx, cConn, kp.PublicKey)
	if err != nil {
		b.Fatal(err)
	}
	dTransport := <-daemonReady

	payload := make([]byte, msgSize)
	for i := range payload {
		payload[i] = byte(i)
	}

	readErr := make(chan error, 1)
	go func() {
		for {
			_, _, err := dTransport.Read(ctx)
			if err != nil {
				readErr <- err
				return
			}
		}
	}()

	b.SetBytes(int64(msgSize))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := cTransport.Write(ctx, websocket.MessageBinary, payload); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	cancel()
}

func BenchmarkSecureTransport_Throughput_4KB(b *testing.B) {
	benchSecureTransportThroughput(b, 4*1024)
}

func BenchmarkSecureTransport_Throughput_128KB(b *testing.B) {
	benchSecureTransportThroughput(b, 128*1024)
}

func TestSecureChannelInPlaceDoesNotMutateInput(t *testing.T) {
	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	init := NewNoiseNKInitiator(kp.PublicKey, nil)
	resp := NewNoiseNKResponder(kp, nil)
	m1, err := init.WriteMessage(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resp.ReadMessage(m1); err != nil {
		t.Fatal(err)
	}
	m2, err := resp.WriteMessage(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := init.ReadMessage(m2); err != nil {
		t.Fatal(err)
	}
	cSend, cRecv, err := init.Split()
	if err != nil {
		t.Fatal(err)
	}
	dSend, dRecv, err := resp.Split()
	if err != nil {
		t.Fatal(err)
	}
	cCh := NewNoiseSecureChannel(cSend, cRecv)
	dCh := NewNoiseSecureChannel(dSend, dRecv)

	for _, sz := range []int{0, 1, 63, 4096, 32768} {
		orig := make([]byte, sz)
		for i := range orig {
			orig[i] = byte(i*31 + 7)
		}
		snap := append([]byte(nil), orig...)
		sealed, err := cCh.Seal(FrameBinary, orig)
		if err != nil {
			t.Fatalf("size %d seal: %v", sz, err)
		}
		for i := range orig {
			if orig[i] != snap[i] {
				t.Fatalf("size %d: Seal mutated caller input at %d", sz, i)
			}
		}
		kind, opened, err := dCh.Open(sealed)
		if err != nil || kind != FrameBinary || len(opened) != len(snap) {
			t.Fatalf("size %d open: kind=%v len=%d err=%v", sz, kind, len(opened), err)
		}
		for i := range opened {
			if opened[i] != snap[i] {
				t.Fatalf("size %d: mismatch at %d", sz, i)
			}
		}
	}
}
