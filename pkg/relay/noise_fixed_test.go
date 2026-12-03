package relay

import (
	"bytes"
	"testing"
)

// fixedEphemeralNKInitiator and fixedEphemeralNKResponder draw the ephemeral private key from fixed bytes so handshakes are reproducible.
func fixedEphemeralNKInitiator(t *testing.T, remoteStatic [KeyLength]byte, prologue, ephemeralSecret []byte) *NoiseNKHandshake {
	t.Helper()
	return newNoiseNKInitiator(remoteStatic, prologue, bytes.NewReader(ephemeralSecret))
}

func fixedEphemeralNKResponder(t *testing.T, localStatic KeyPair, prologue, ephemeralSecret []byte) *NoiseNKHandshake {
	t.Helper()
	return newNoiseNKResponder(localStatic, prologue, bytes.NewReader(ephemeralSecret))
}
