package relay

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"

	"golang.org/x/crypto/nacl/box"
)

const (
	KeyLength   = 32
	NonceLength = 24
)

// KeyPair is a 32-byte X25519 key pair used for both Noise NK and legacy NaCl box.
type KeyPair struct {
	PublicKey [KeyLength]byte
	SecretKey [KeyLength]byte
}

// GenerateKeyPair creates a fresh random X25519 key pair.
func GenerateKeyPair() (KeyPair, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return KeyPair{}, fmt.Errorf("generate x25519 keypair: %w", err)
	}
	var kp KeyPair
	copy(kp.SecretKey[:], priv.Bytes())
	copy(kp.PublicKey[:], priv.PublicKey().Bytes())
	return kp, nil
}

// KeyPairFromSecret derives the X25519 public key from a 32-byte secret key.
func KeyPairFromSecret(secret []byte) (KeyPair, error) {
	if len(secret) != KeyLength {
		return KeyPair{}, errors.New("secret key must be 32 bytes")
	}
	priv, err := ecdh.X25519().NewPrivateKey(secret)
	if err != nil {
		return KeyPair{}, err
	}
	var kp KeyPair
	copy(kp.SecretKey[:], priv.Bytes())
	copy(kp.PublicKey[:], priv.PublicKey().Bytes())
	return kp, nil
}

// EncodeKeyBase64 encodes a 32-byte key as standard base64.
func EncodeKeyBase64(key [KeyLength]byte) string {
	return base64.StdEncoding.EncodeToString(key[:])
}

// DecodeKeyBase64 decodes a base64-encoded 32-byte X25519 key.
func DecodeKeyBase64(encoded string) ([KeyLength]byte, error) {
	var out [KeyLength]byte
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return out, fmt.Errorf("invalid base64 key: %w", err)
	}
	if len(raw) != KeyLength {
		return out, fmt.Errorf("invalid key length %d: want %d", len(raw), KeyLength)
	}
	copy(out[:], raw)
	return out, nil
}

// X25519DH computes the raw Curve25519 shared secret and rejects all-zero outputs.
func X25519DH(secret, remotePublic [KeyLength]byte) ([KeyLength]byte, error) {
	var out [KeyLength]byte
	priv, err := ecdh.X25519().NewPrivateKey(secret[:])
	if err != nil {
		return out, err
	}
	pub, err := ecdh.X25519().NewPublicKey(remotePublic[:])
	if err != nil {
		return out, err
	}
	shared, err := priv.ECDH(pub)
	if err != nil {
		return out, err
	}
	var zero [KeyLength]byte
	if subtle.ConstantTimeCompare(shared, zero[:]) == 1 {
		return out, errors.New("x25519 produced all-zero shared secret")
	}
	copy(out[:], shared)
	return out, nil
}

// PrecomputeBoxKey computes a NaCl box shared key (Curve25519 + HSalsa20).
func PrecomputeBoxKey(peerPublic, localSecret [KeyLength]byte) ([KeyLength]byte, error) {
	// Reject low-order public keys first.
	if _, err := X25519DH(localSecret, peerPublic); err != nil {
		return [KeyLength]byte{}, err
	}
	var shared [KeyLength]byte
	box.Precompute(&shared, &peerPublic, &localSecret)
	return shared, nil
}

// EncryptBox encrypts plaintext into [nonce(24)][ciphertext] using NaCl box.
func EncryptBox(sharedKey [KeyLength]byte, plaintext []byte) ([]byte, error) {
	var nonce [NonceLength]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	out := make([]byte, NonceLength, NonceLength+len(plaintext)+box.Overhead)
	copy(out, nonce[:])
	out = box.SealAfterPrecomputation(out, plaintext, &nonce, &sharedKey)
	return out, nil
}

// DecryptBox decrypts a [nonce(24)][ciphertext] bundle using NaCl box.
func DecryptBox(sharedKey [KeyLength]byte, bundle []byte) ([]byte, error) {
	if len(bundle) < NonceLength+box.Overhead {
		return nil, errors.New("nacl box bundle too short")
	}
	var nonce [NonceLength]byte
	copy(nonce[:], bundle[:NonceLength])
	plain, ok := box.OpenAfterPrecomputation(nil, bundle[NonceLength:], &nonce, &sharedKey)
	if !ok {
		return nil, errors.New("nacl box authentication failed")
	}
	return plain, nil
}
