package relay

import (
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"sync"

	"github.com/flynn/noise"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	NoiseNKProtocolName = "Noise_NK_25519_ChaChaPoly_SHA256"
	NoiseMaxMessage     = noise.MaxMsgLen
	NoiseTagBytes       = chacha20poly1305.Overhead
)

// fastChaChaPolyFunc matches flynn/noise's CipherChaChaPoly wire behavior while keeping the 12-byte
// AEAD nonce on the stack instead of heap-allocating it via a closure on every Encrypt/Decrypt call.
type fastChaChaPolyFunc struct{}

func (fastChaChaPolyFunc) CipherName() string { return "ChaChaPoly" }

func (fastChaChaPolyFunc) Cipher(k [32]byte) noise.Cipher {
	aead, err := chacha20poly1305.New(k[:])
	if err != nil {
		panic(err)
	}
	return &fastChaChaPolyCipher{aead: aead}
}

type fastChaChaPolyCipher struct {
	aead  cipher.AEAD
	nonce [chacha20poly1305.NonceSize]byte
}

func (c *fastChaChaPolyCipher) Encrypt(out []byte, n uint64, ad, plaintext []byte) []byte {
	c.nonce[0], c.nonce[1], c.nonce[2], c.nonce[3] = 0, 0, 0, 0
	binary.LittleEndian.PutUint64(c.nonce[4:], n)
	return c.aead.Seal(out, c.nonce[:], plaintext, ad)
}

func (c *fastChaChaPolyCipher) Decrypt(out []byte, n uint64, ad, ciphertext []byte) ([]byte, error) {
	c.nonce[0], c.nonce[1], c.nonce[2], c.nonce[3] = 0, 0, 0, 0
	binary.LittleEndian.PutUint64(c.nonce[4:], n)
	return c.aead.Open(out, c.nonce[:], ciphertext, ad)
}

// noiseNKSuite is the cipher suite named by NoiseNKProtocolName.
var noiseNKSuite = noise.NewCipherSuite(noise.DH25519, fastChaChaPolyFunc{}, noise.HashSHA256)

// CipherState is one direction of a Noise transport: a ChaCha20-Poly1305 key with a monotonic 64-bit nonce counter (flynn/noise), safe for concurrent use. The zero value has no key and passes data through unchanged, as the Noise spec defines for an empty cipher state.
type CipherState struct {
	mu sync.Mutex
	cs *noise.CipherState
}

func (c *CipherState) HasKey() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cs != nil
}

// EncryptWithAd encrypts plaintext with associated data and increments the nonce.
func (c *CipherState) EncryptWithAd(ad, plaintext []byte) ([]byte, error) {
	return c.encryptTo(nil, ad, plaintext)
}

func (c *CipherState) encryptTo(dst, ad, plaintext []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.encryptToUnlocked(dst, ad, plaintext)
}

func (c *CipherState) encryptToUnlocked(dst, ad, plaintext []byte) ([]byte, error) {
	if c.cs == nil {
		return append(dst, plaintext...), nil
	}
	out, err := c.cs.Encrypt(dst, ad, plaintext)
	if errors.Is(err, noise.ErrMaxNonce) {
		return nil, errors.New("noise cipher nonce exhausted")
	}
	return out, err
}

// DecryptWithAd authenticates and decrypts ciphertext with associated data. The nonce only advances when the record authenticates.
func (c *CipherState) DecryptWithAd(ad, ciphertext []byte) ([]byte, error) {
	return c.decryptTo(nil, ad, ciphertext)
}

func (c *CipherState) decryptTo(dst, ad, ciphertext []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.decryptToUnlocked(dst, ad, ciphertext)
}

func (c *CipherState) decryptToUnlocked(dst, ad, ciphertext []byte) ([]byte, error) {
	if c.cs == nil {
		return append(dst, ciphertext...), nil
	}
	plain, err := c.cs.Decrypt(dst, ad, ciphertext)
	if errors.Is(err, noise.ErrMaxNonce) {
		return nil, errors.New("noise cipher nonce exhausted")
	}
	if err != nil {
		return nil, errors.New("noise authentication failed")
	}
	return plain, nil
}

// NoiseNKHandshake runs Noise_NK_25519_ChaChaPoly_SHA256 on top of flynn/noise:
//
//	<- s
//	...
//	-> e, es
//	<- e, ee
type NoiseNKHandshake struct {
	hs        *noise.HandshakeState
	initErr   error
	initiator bool
	step      int
	finished  bool
	// Transport ciphers as flynn/noise returns them when the last message is processed: c1 encrypts initiator to responder, c2 the other way.
	c1, c2 *noise.CipherState
}

// NewNoiseNKInitiator starts a client-side Noise NK handshake against a daemon's static public key.
func NewNoiseNKInitiator(remoteStatic [KeyLength]byte, prologue []byte) *NoiseNKHandshake {
	return newNoiseNKInitiator(remoteStatic, prologue, rand.Reader)
}

// NewNoiseNKResponder starts a daemon-side Noise NK handshake using the daemon's static key pair.
func NewNoiseNKResponder(localStatic KeyPair, prologue []byte) *NoiseNKHandshake {
	return newNoiseNKResponder(localStatic, prologue, rand.Reader)
}

// newNoiseNKInitiator and newNoiseNKResponder read the ephemeral private key from random, which tests replace with fixed bytes to reproduce known vectors.
func newNoiseNKInitiator(remoteStatic [KeyLength]byte, prologue []byte, random io.Reader) *NoiseNKHandshake {
	return newNoiseNKHandshake(noise.Config{
		Initiator:  true,
		Prologue:   prologue,
		PeerStatic: append([]byte(nil), remoteStatic[:]...),
		Random:     random,
	})
}

func newNoiseNKResponder(localStatic KeyPair, prologue []byte, random io.Reader) *NoiseNKHandshake {
	return newNoiseNKHandshake(noise.Config{
		Prologue: prologue,
		StaticKeypair: noise.DHKey{
			Private: append([]byte(nil), localStatic.SecretKey[:]...),
			Public:  append([]byte(nil), localStatic.PublicKey[:]...),
		},
		Random: random,
	})
}

func newNoiseNKHandshake(cfg noise.Config) *NoiseNKHandshake {
	cfg.CipherSuite = noiseNKSuite
	cfg.Pattern = noise.HandshakeNK
	hs, err := noise.NewHandshakeState(cfg)
	return &NoiseNKHandshake{hs: hs, initErr: err, initiator: cfg.Initiator}
}

// WriteMessage writes the next Noise NK handshake message.
func (h *NoiseNKHandshake) WriteMessage(payload []byte) ([]byte, error) {
	if h.initErr != nil {
		return nil, h.initErr
	}
	if h.finished {
		return nil, errors.New("handshake already complete")
	}
	if h.initiator && h.step != 0 {
		return nil, errors.New("initiator cannot write at this handshake step")
	}
	if !h.initiator && h.step != 1 {
		return nil, errors.New("responder cannot write at this handshake step")
	}
	out, c1, c2, err := h.hs.WriteMessage(nil, payload)
	if err != nil {
		return nil, err
	}
	if len(out) > NoiseMaxMessage {
		return nil, errors.New("noise handshake message exceeds maximum size")
	}
	h.c1, h.c2 = c1, c2
	h.step++
	return out, nil
}

// ReadMessage consumes the next Noise NK handshake message and returns its decrypted payload.
func (h *NoiseNKHandshake) ReadMessage(msg []byte) ([]byte, error) {
	if h.initErr != nil {
		return nil, h.initErr
	}
	if h.finished {
		return nil, errors.New("handshake already complete")
	}
	if h.initiator && h.step != 1 {
		return nil, errors.New("initiator cannot read at this handshake step")
	}
	if !h.initiator && h.step != 0 {
		return nil, errors.New("responder cannot read at this handshake step")
	}
	if len(msg) < KeyLength || len(msg) > NoiseMaxMessage {
		return nil, errors.New("invalid noise handshake message length")
	}
	pt, c1, c2, err := h.hs.ReadMessage(nil, msg)
	if err != nil {
		return nil, err
	}
	h.c1, h.c2 = c1, c2
	h.step++
	return pt, nil
}

// IsComplete reports whether both Noise NK messages have been exchanged.
func (h *NoiseNKHandshake) IsComplete() bool {
	return h.step >= 2
}

// HandshakeHash returns the current 32-byte Noise handshake hash; once the handshake is complete it is the channel binding.
func (h *NoiseNKHandshake) HandshakeHash() [32]byte {
	var out [32]byte
	if h.hs != nil {
		copy(out[:], h.hs.ChannelBinding())
	}
	return out
}

// Split returns the directional transport cipher states (send, receive) for this peer.
func (h *NoiseNKHandshake) Split() (send, receive *CipherState, err error) {
	if !h.IsComplete() {
		return nil, nil, errors.New("handshake not complete")
	}
	if h.finished {
		return nil, nil, errors.New("handshake already split")
	}
	h.finished = true
	c1, c2 := &CipherState{cs: h.c1}, &CipherState{cs: h.c2}
	if h.initiator {
		return c1, c2, nil
	}
	return c2, c1, nil
}
