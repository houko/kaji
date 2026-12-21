package relay

import (
	"bytes"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNoiseNKHandshakeAndChannel(t *testing.T) {
	daemonStatic, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	prologue := []byte("kaji-relay-v1")

	initHS := NewNoiseNKInitiator(daemonStatic.PublicKey, prologue)
	respHS := NewNoiseNKResponder(daemonStatic, prologue)

	msg1, err := initHS.WriteMessage([]byte("client-hello"))
	if err != nil {
		t.Fatal(err)
	}
	p1, err := respHS.ReadMessage(msg1)
	if err != nil {
		t.Fatal(err)
	}
	if string(p1) != "client-hello" {
		t.Fatalf("unexpected msg1 payload: %q", string(p1))
	}

	msg2, err := respHS.WriteMessage([]byte("daemon-ready"))
	if err != nil {
		t.Fatal(err)
	}
	p2, err := initHS.ReadMessage(msg2)
	if err != nil {
		t.Fatal(err)
	}
	if string(p2) != "daemon-ready" {
		t.Fatalf("unexpected msg2 payload: %q", string(p2))
	}

	if initHS.HandshakeHash() != respHS.HandshakeHash() {
		t.Fatal("handshake hashes do not match")
	}

	cSend, cRecv, err := initHS.Split()
	if err != nil {
		t.Fatal(err)
	}
	dSend, dRecv, err := respHS.Split()
	if err != nil {
		t.Fatal(err)
	}

	clientChan := NewNoiseSecureChannel(cSend, cRecv)
	daemonChan := NewNoiseSecureChannel(dSend, dRecv)

	// Client -> Daemon (Text JSON frame)
	sealedText, err := clientChan.Seal(FrameText, []byte(`{"type":"ping"}`))
	if err != nil {
		t.Fatal(err)
	}
	kind, plain, err := daemonChan.Open(sealedText)
	if err != nil {
		t.Fatal(err)
	}
	if kind != FrameText || string(plain) != `{"type":"ping"}` {
		t.Fatalf("unexpected text frame: kind=%v plain=%q", kind, string(plain))
	}

	// Replay attempt must fail because nonce advanced.
	if _, _, err := daemonChan.Open(sealedText); err == nil {
		t.Fatal("expected replayed Noise record to fail")
	}

	// Daemon -> Client (Binary terminal frame)
	binPayload := protocol.EncodeTerminalFrame(protocol.TerminalOpOutput, 1, []byte("ls -la\r\n"))
	sealedBin, err := daemonChan.Seal(FrameBinary, binPayload)
	if err != nil {
		t.Fatal(err)
	}
	kind, plain, err = clientChan.Open(sealedBin)
	if err != nil {
		t.Fatal(err)
	}
	if kind != FrameBinary || !bytes.Equal(plain, binPayload) {
		t.Fatalf("unexpected binary frame: kind=%v", kind)
	}
}

func TestLegacyNaClBoxChannel(t *testing.T) {
	a, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	b, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	sharedA, err := PrecomputeBoxKey(b.PublicKey, a.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	sharedB, err := PrecomputeBoxKey(a.PublicKey, b.SecretKey)
	if err != nil {
		t.Fatal(err)
	}

	chA := NewLegacyBoxChannel(sharedA)
	chB := NewLegacyBoxChannel(sharedB)

	sealed, err := chA.Seal(FrameText, []byte("hello legacy"))
	if err != nil {
		t.Fatal(err)
	}
	kind, plain, err := chB.Open(sealed)
	if err != nil {
		t.Fatal(err)
	}
	if kind != FrameText || string(plain) != "hello legacy" {
		t.Fatalf("unexpected legacy decrypt: kind=%v plain=%q", kind, string(plain))
	}
}

func TestPairingURLRoundTrip(t *testing.T) {
	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	offer := protocol.PairingOffer{
		Version:          1,
		ServerID:         "srv-abc",
		Hostname:         "macbook-pro",
		DirectURL:        "ws://127.0.0.1:6767/ws",
		RelayURL:         "wss://relay.paseo.sh",
		DaemonPublicKey:  EncodeKeyBase64(kp.PublicKey),
		RequireProtected: true,
	}
	link, err := EncodePairingURL(offer)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodePairingURL(link)
	if err != nil {
		t.Fatal(err)
	}
	if got.ServerID != offer.ServerID || got.DaemonPublicKey != offer.DaemonPublicKey || !got.RequireProtected {
		t.Fatalf("pairing roundtrip mismatch: got %+v want %+v", got, offer)
	}
}
