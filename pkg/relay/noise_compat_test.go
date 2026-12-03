package relay

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// The vectors below were recorded from the original hand-written Noise NK implementation (Kaji's first relay release) with fixed static and ephemeral keys. Deployed daemons and apps speak exactly these bytes, so any implementation of the relay handshake must reproduce them and accept them in both roles.
var recordedNoiseNKVectors = []struct {
	name         string
	prologue     []byte
	msg1Payload  []byte
	msg2Payload  []byte
	msg1, msg2   string
	handshakeSum string
}{
	{
		name:         "prologue and payloads",
		prologue:     []byte("kaji-relay-v1"),
		msg1Payload:  []byte("client-hello"),
		msg2Payload:  []byte("daemon-ready"),
		msg1:         "64b101b1d0be5a8704bd078f9895001fc03e8e9f9522f188dd128d9846d484668d8c32e04d9bbed492c39930227f10901bf1851391fd3fed149a11bc",
		msg2:         "883186b800b41d5cf0429695da9b3cc4f328ebcd184a6e482fa578c103f06c778a90d0ff00f1e00a4d47a37fa7216dfaabe8b009e1dd0dc60600b4bc",
		handshakeSum: "e6572856a965945e4719f01aeecdb780a6871d09a2338069b04ae5b56855ce41",
	},
	{
		// HandshakeClient and HandshakeServer use no prologue and empty payloads.
		name:         "transport handshake",
		msg1:         "64b101b1d0be5a8704bd078f9895001fc03e8e9f9522f188dd128d9846d48466bc8063687247c5b6c1d72850911ece9a",
		msg2:         "883186b800b41d5cf0429695da9b3cc4f328ebcd184a6e482fa578c103f06c779216f15e3817d490d8c68d4b5955eb8b",
		handshakeSum: "b15cc68e08acb6331acc2d73865a1784b229d046b1161e6a8a2354001defb95b",
	},
}

// recordedChannelRecords are SecureChannel records (1-byte frame kind inside the AEAD plaintext) in send order after the recorded handshakes; transport keys do not depend on the prologue or payloads, so both vectors share them.
var recordedChannelRecords = []struct {
	fromClient bool
	kind       FrameKind
	payload    string
	sealed     string
}{
	{true, FrameText, `{"type":"ping"}`, "8dc4b1a02842a585dd8c57551d218e088571e3482da09607a3edecfa8f36a4ad"},
	{true, FrameBinary, "\x00\x01terminal", "a1d234ff5695d16aa3b672a064e41117cac92a2fee9e2a9a5b563f"},
	{false, FrameText, `{"type":"pong"}`, "3d6ba06e32a31eb8cada2d2d0834d90646c079b5287b715d8fc432e0814569f2"},
	{false, FrameBinary, "", "3221ea2f1323d15031aff0e0dbd57b519c"},
}

func sequentialKey(start byte) []byte {
	key := make([]byte, KeyLength)
	for i := range key {
		key[i] = start + byte(i)
	}
	return key
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestNoiseNKMatchesRecordedWireFormat(t *testing.T) {
	daemonStatic, err := KeyPairFromSecret(sequentialKey(0x01))
	if err != nil {
		t.Fatal(err)
	}
	for _, vec := range recordedNoiseNKVectors {
		t.Run(vec.name, func(t *testing.T) {
			initiator := fixedEphemeralNKInitiator(t, daemonStatic.PublicKey, vec.prologue, sequentialKey(0x41))
			responder := fixedEphemeralNKResponder(t, daemonStatic, vec.prologue, sequentialKey(0x81))
			wantMsg1, wantMsg2 := mustHex(t, vec.msg1), mustHex(t, vec.msg2)

			msg1, err := initiator.WriteMessage(vec.msg1Payload)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(msg1, wantMsg1) {
				t.Fatalf("initiator msg1 = %x, recorded %x", msg1, wantMsg1)
			}
			// The responder consumes the recorded initiator bytes, not its new peer's output.
			payload, err := responder.ReadMessage(wantMsg1)
			if err != nil {
				t.Fatalf("responder rejects recorded msg1: %v", err)
			}
			if !bytes.Equal(payload, vec.msg1Payload) {
				t.Fatalf("responder msg1 payload = %q, want %q", payload, vec.msg1Payload)
			}
			msg2, err := responder.WriteMessage(vec.msg2Payload)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(msg2, wantMsg2) {
				t.Fatalf("responder msg2 = %x, recorded %x", msg2, wantMsg2)
			}
			payload, err = initiator.ReadMessage(wantMsg2)
			if err != nil {
				t.Fatalf("initiator rejects recorded msg2: %v", err)
			}
			if !bytes.Equal(payload, vec.msg2Payload) {
				t.Fatalf("initiator msg2 payload = %q, want %q", payload, vec.msg2Payload)
			}
			for _, hs := range []*NoiseNKHandshake{initiator, responder} {
				if sum := hs.HandshakeHash(); hex.EncodeToString(sum[:]) != vec.handshakeSum {
					t.Fatalf("handshake hash = %x, recorded %s", sum, vec.handshakeSum)
				}
			}

			cSend, cRecv, err := initiator.Split()
			if err != nil {
				t.Fatal(err)
			}
			dSend, dRecv, err := responder.Split()
			if err != nil {
				t.Fatal(err)
			}
			client, daemon := NewNoiseSecureChannel(cSend, cRecv), NewNoiseSecureChannel(dSend, dRecv)
			for i, rec := range recordedChannelRecords {
				sender, receiver := daemon, client
				if rec.fromClient {
					sender, receiver = client, daemon
				}
				want := mustHex(t, rec.sealed)
				sealed, err := sender.Seal(rec.kind, []byte(rec.payload))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(sealed, want) {
					t.Fatalf("record %d sealed = %x, recorded %x", i, sealed, want)
				}
				kind, plain, err := receiver.Open(want)
				if err != nil {
					t.Fatalf("record %d: recorded record rejected: %v", i, err)
				}
				if kind != rec.kind || string(plain) != rec.payload {
					t.Fatalf("record %d opened as kind=%v payload=%q", i, kind, plain)
				}
			}
		})
	}
}

// TestNoiseNKOfficialVector checks the Noise_NK_25519_ChaChaPoly_SHA256 vector from the Cacophony suite (as shipped in flynn/noise vectors.txt): two handshake messages with empty payloads, then one transport message each way.
func TestNoiseNKOfficialVector(t *testing.T) {
	respStatic, err := KeyPairFromSecret(sequentialKey(0x01))
	if err != nil {
		t.Fatal(err)
	}
	initiator := fixedEphemeralNKInitiator(t, respStatic.PublicKey, nil, sequentialKey(0x20))
	responder := fixedEphemeralNKResponder(t, respStatic, nil, sequentialKey(0x41))

	msg0, err := initiator.WriteMessage(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(msg0); got != "358072d6365880d1aeea329adf9121383851ed21a28e3b75e965d0d2cd166254bb9e8fd1c92e99737291c111956e17ab" {
		t.Fatalf("msg_0 = %s", got)
	}
	if _, err := responder.ReadMessage(msg0); err != nil {
		t.Fatal(err)
	}
	msg1, err := responder.WriteMessage(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(msg1); got != "64b101b1d0be5a8704bd078f9895001fc03e8e9f9522f188dd128d9846d48466d97cd906e611b305ce4c22ffd315b750" {
		t.Fatalf("msg_1 = %s", got)
	}
	if _, err := initiator.ReadMessage(msg1); err != nil {
		t.Fatal(err)
	}
	cSend, cRecv, err := initiator.Split()
	if err != nil {
		t.Fatal(err)
	}
	dSend, dRecv, err := responder.Split()
	if err != nil {
		t.Fatal(err)
	}

	msg2, err := cSend.EncryptWithAd(nil, []byte("yellowsubmarine"))
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(msg2); got != "9cfd3ddea89d9f445475098f834e572ec4a8c5e9be740dd92831ef6cf6fd9e" {
		t.Fatalf("msg_2 = %s", got)
	}
	if plain, err := dRecv.DecryptWithAd(nil, msg2); err != nil || string(plain) != "yellowsubmarine" {
		t.Fatalf("responder msg_2 = %q, %v", plain, err)
	}
	msg3, err := dSend.EncryptWithAd(nil, []byte("submarineyellow"))
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(msg3); got != "5db2eb7c7b37b33cd42fd321e05d9048c9be3efa0ae3a8c76724307e7562ff" {
		t.Fatalf("msg_3 = %s", got)
	}
	if plain, err := cRecv.DecryptWithAd(nil, msg3); err != nil || string(plain) != "submarineyellow" {
		t.Fatalf("initiator msg_3 = %q, %v", plain, err)
	}
}

// TestNoiseNKRejectedRecordKeepsNonce pins the nonce rule peers rely on: a record that fails authentication is dropped without advancing the receive nonce, so the next genuine record still opens.
func TestNoiseNKRejectedRecordKeepsNonce(t *testing.T) {
	daemonStatic, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	initiator := NewNoiseNKInitiator(daemonStatic.PublicKey, nil)
	responder := NewNoiseNKResponder(daemonStatic, nil)
	msg1, err := initiator.WriteMessage(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := responder.ReadMessage(msg1); err != nil {
		t.Fatal(err)
	}
	msg2, err := responder.WriteMessage(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := initiator.ReadMessage(msg2); err != nil {
		t.Fatal(err)
	}
	cSend, cRecv, err := initiator.Split()
	if err != nil {
		t.Fatal(err)
	}
	dSend, dRecv, err := responder.Split()
	if err != nil {
		t.Fatal(err)
	}
	if !cSend.HasKey() || !cRecv.HasKey() || !dSend.HasKey() || !dRecv.HasKey() {
		t.Fatal("split cipher states must be keyed")
	}
	client, daemon := NewNoiseSecureChannel(cSend, cRecv), NewNoiseSecureChannel(dSend, dRecv)

	sealed, err := client.Seal(FrameText, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 0x01
	if _, _, err := daemon.Open(tampered); err == nil {
		t.Fatal("tampered record must not authenticate")
	}
	kind, plain, err := daemon.Open(sealed)
	if err != nil {
		t.Fatalf("genuine record after a rejected one: %v", err)
	}
	if kind != FrameText || string(plain) != "hello" {
		t.Fatalf("opened kind=%v payload=%q", kind, plain)
	}
	if _, err := initiator.WriteMessage(nil); err == nil {
		t.Fatal("a split handshake must refuse further messages")
	}
}
