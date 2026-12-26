//go:build !js

package relay

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkNoiseNKHandshake(b *testing.B) {
	kp, err := GenerateKeyPair()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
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
		if _, _, err := init.Split(); err != nil {
			b.Fatal(err)
		}
		if _, _, err := resp.Split(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPairingURL_RoundTrip(b *testing.B) {
	kp, err := GenerateKeyPair()
	if err != nil {
		b.Fatal(err)
	}
	offer := protocol.PairingOffer{
		Version:          1,
		ServerID:         "kaji-12345678",
		Hostname:         "studio.local",
		DirectURL:        "ws://192.168.1.10:6767/ws",
		DaemonPublicKey:  EncodeKeyBase64(kp.PublicKey),
		RequireProtected: true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		u, err := EncodePairingURL(offer)
		if err != nil {
			b.Fatal(err)
		}
		got, err := DecodePairingURL(u)
		if err != nil || got.ServerID != offer.ServerID {
			b.Fatalf("decode failed: %+v %v", got, err)
		}
	}
}

func TestPairingURLPass6EdgeCases(t *testing.T) {
	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	offer := protocol.PairingOffer{
		Version:          1,
		ServerID:         "kaji-abcdef12",
		Hostname:         "studio.local",
		DirectURL:        "ws://127.0.0.1:6767/ws",
		DaemonPublicKey:  EncodeKeyBase64(kp.PublicKey),
		RequireProtected: true,
	}
	u, err := EncodePairingURL(offer)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodePairingURL(u)
	if err != nil || got != offer {
		t.Fatalf("roundtrip = %+v %v, want %+v", got, err, offer)
	}
	// Fragment fallback and extra query params still work via url.Parse fallback.
	if _, err := DecodePairingURL("https://kaji.test/pair#offer=" + u[len("kaji://pair?offer="):]); err != nil {
		t.Fatalf("fragment fallback failed: %v", err)
	}
	if _, err := DecodePairingURL(u + "&source=qr"); err != nil {
		t.Fatalf("multi-param fallback failed: %v", err)
	}
	if _, err := DecodePairingURL("ftp://pair?offer=abc"); err == nil {
		t.Fatal("unsupported scheme must fail")
	}
}
