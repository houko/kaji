package relay

import "testing"

func fixedEphemeralNKInitiator(t *testing.T, remoteStatic [KeyLength]byte, prologue, ephemeralSecret []byte) *NoiseNKHandshake {
	t.Helper()
	kp, err := KeyPairFromSecret(ephemeralSecret)
	if err != nil {
		t.Fatal(err)
	}
	hs := NewNoiseNKInitiator(remoteStatic, prologue)
	hs.ephemeral = &kp
	return hs
}

func fixedEphemeralNKResponder(t *testing.T, localStatic KeyPair, prologue, ephemeralSecret []byte) *NoiseNKHandshake {
	t.Helper()
	kp, err := KeyPairFromSecret(ephemeralSecret)
	if err != nil {
		t.Fatal(err)
	}
	hs := NewNoiseNKResponder(localStatic, prologue)
	hs.ephemeral = &kp
	return hs
}
