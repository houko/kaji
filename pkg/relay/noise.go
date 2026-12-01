package relay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"sync"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	NoiseNKProtocolName = "Noise_NK_25519_ChaChaPoly_SHA256"
	NoiseMaxMessage     = 65535
	NoiseTagBytes       = chacha20poly1305.Overhead
)

// CipherState implements a Noise rev 34 ChaCha20-Poly1305 cipher state with
// monotonic 64-bit nonce counters.
type CipherState struct {
	mu     sync.Mutex
	hasKey bool
	key    [32]byte
	nonce  uint64
}

func (c *CipherState) initializeKey(key []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(key) == 0 {
		c.hasKey = false
		c.key = [32]byte{}
		c.nonce = 0
		return
	}
	copy(c.key[:], key)
	c.hasKey = true
	c.nonce = 0
}

func (c *CipherState) HasKey() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hasKey
}

func (c *CipherState) makeNonce(n uint64) [12]byte {
	var nonce [12]byte
	binary.LittleEndian.PutUint64(nonce[4:], n)
	return nonce
}

// EncryptWithAd encrypts plaintext with associated data and increments the nonce.
func (c *CipherState) EncryptWithAd(ad, plaintext []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasKey {
		out := make([]byte, len(plaintext))
		copy(out, plaintext)
		return out, nil
	}
	if c.nonce == math.MaxUint64 {
		return nil, errors.New("noise cipher nonce exhausted")
	}
	aead, err := chacha20poly1305.New(c.key[:])
	if err != nil {
		return nil, err
	}
	nonce := c.makeNonce(c.nonce)
	out := aead.Seal(nil, nonce[:], plaintext, ad)
	c.nonce++
	return out, nil
}

// DecryptWithAd authenticates and decrypts ciphertext with associated data.
func (c *CipherState) DecryptWithAd(ad, ciphertext []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasKey {
		out := make([]byte, len(ciphertext))
		copy(out, ciphertext)
		return out, nil
	}
	if c.nonce == math.MaxUint64 {
		return nil, errors.New("noise cipher nonce exhausted")
	}
	aead, err := chacha20poly1305.New(c.key[:])
	if err != nil {
		return nil, err
	}
	nonce := c.makeNonce(c.nonce)
	plain, err := aead.Open(nil, nonce[:], ciphertext, ad)
	if err != nil {
		return nil, errors.New("noise authentication failed")
	}
	c.nonce++
	return plain, nil
}

type symmetricState struct {
	cipher CipherState
	ck     [32]byte
	h      [32]byte
}

func newSymmetricState(protocolName string) *symmetricState {
	s := &symmetricState{}
	nameBytes := []byte(protocolName)
	if len(nameBytes) <= 32 {
		copy(s.h[:], nameBytes)
	} else {
		s.h = sha256.Sum256(nameBytes)
	}
	s.ck = s.h
	return s
}

func (s *symmetricState) mixHash(data []byte) {
	h := sha256.New()
	h.Write(s.h[:])
	h.Write(data)
	copy(s.h[:], h.Sum(nil))
}

func hmacSHA256(key, data []byte) [32]byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	var out [32]byte
	copy(out[:], mac.Sum(nil))
	return out
}

func hkdf2(chainingKey, ikm []byte) ([32]byte, [32]byte) {
	tempKey := hmacSHA256(chainingKey, ikm)
	out1 := hmacSHA256(tempKey[:], []byte{0x01})
	buf := make([]byte, 33)
	copy(buf, out1[:])
	buf[32] = 0x02
	out2 := hmacSHA256(tempKey[:], buf)
	return out1, out2
}

func (s *symmetricState) mixKey(ikm []byte) {
	ck, tempK := hkdf2(s.ck[:], ikm)
	s.ck = ck
	s.cipher.initializeKey(tempK[:])
}

func (s *symmetricState) encryptAndHash(plaintext []byte) ([]byte, error) {
	ct, err := s.cipher.EncryptWithAd(s.h[:], plaintext)
	if err != nil {
		return nil, err
	}
	s.mixHash(ct)
	return ct, nil
}

func (s *symmetricState) decryptAndHash(ciphertext []byte) ([]byte, error) {
	pt, err := s.cipher.DecryptWithAd(s.h[:], ciphertext)
	if err != nil {
		return nil, err
	}
	s.mixHash(ciphertext)
	return pt, nil
}

func (s *symmetricState) split() (*CipherState, *CipherState) {
	k1, k2 := hkdf2(s.ck[:], nil)
	c1, c2 := &CipherState{}, &CipherState{}
	c1.initializeKey(k1[:])
	c2.initializeKey(k2[:])
	return c1, c2
}

// NoiseNKHandshake implements Noise_NK_25519_ChaChaPoly_SHA256:
//
//	<- s
//	...
//	-> e, es
//	<- e, ee
type NoiseNKHandshake struct {
	symmetric    *symmetricState
	initiator    bool
	localStatic  *KeyPair
	remoteStatic *[KeyLength]byte
	ephemeral    *KeyPair
	remoteEph    *[KeyLength]byte
	step         int
	finished     bool
}

// NewNoiseNKInitiator starts a client-side Noise NK handshake against a daemon's static public key.
func NewNoiseNKInitiator(remoteStatic [KeyLength]byte, prologue []byte) *NoiseNKHandshake {
	sym := newSymmetricState(NoiseNKProtocolName)
	sym.mixHash(prologue)
	sym.mixHash(remoteStatic[:])
	rs := remoteStatic
	return &NoiseNKHandshake{
		symmetric:    sym,
		initiator:    true,
		remoteStatic: &rs,
	}
}

// NewNoiseNKResponder starts a daemon-side Noise NK handshake using the daemon's static key pair.
func NewNoiseNKResponder(localStatic KeyPair, prologue []byte) *NoiseNKHandshake {
	sym := newSymmetricState(NoiseNKProtocolName)
	sym.mixHash(prologue)
	sym.mixHash(localStatic.PublicKey[:])
	ls := localStatic
	return &NoiseNKHandshake{
		symmetric:   sym,
		initiator:   false,
		localStatic: &ls,
	}
}

// WriteMessage writes the next Noise NK handshake message.
func (h *NoiseNKHandshake) WriteMessage(payload []byte) ([]byte, error) {
	if h.finished {
		return nil, errors.New("handshake already complete")
	}
	if h.initiator && h.step != 0 {
		return nil, errors.New("initiator cannot write at this handshake step")
	}
	if !h.initiator && h.step != 1 {
		return nil, errors.New("responder cannot write at this handshake step")
	}
	if h.ephemeral == nil {
		kp, err := GenerateKeyPair()
		if err != nil {
			return nil, err
		}
		h.ephemeral = &kp
	}

	var out []byte
	// Token: e
	out = append(out, h.ephemeral.PublicKey[:]...)
	h.symmetric.mixHash(h.ephemeral.PublicKey[:])

	if h.initiator {
		// Token: es = DH(e, rs)
		dh, err := X25519DH(h.ephemeral.SecretKey, *h.remoteStatic)
		if err != nil {
			return nil, err
		}
		h.symmetric.mixKey(dh[:])
	} else {
		// Token: ee = DH(e, re)
		dh, err := X25519DH(h.ephemeral.SecretKey, *h.remoteEph)
		if err != nil {
			return nil, err
		}
		h.symmetric.mixKey(dh[:])
	}

	ct, err := h.symmetric.encryptAndHash(payload)
	if err != nil {
		return nil, err
	}
	out = append(out, ct...)
	if len(out) > NoiseMaxMessage {
		return nil, errors.New("noise handshake message exceeds maximum size")
	}
	h.step++
	return out, nil
}

// ReadMessage consumes the next Noise NK handshake message and returns its decrypted payload.
func (h *NoiseNKHandshake) ReadMessage(msg []byte) ([]byte, error) {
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

	// Token: e
	var re [KeyLength]byte
	copy(re[:], msg[:KeyLength])
	h.remoteEph = &re
	h.symmetric.mixHash(re[:])

	if !h.initiator {
		// Token: es = DH(s, re)
		dh, err := X25519DH(h.localStatic.SecretKey, re)
		if err != nil {
			return nil, err
		}
		h.symmetric.mixKey(dh[:])
	} else {
		// Token: ee = DH(e, re)
		dh, err := X25519DH(h.ephemeral.SecretKey, re)
		if err != nil {
			return nil, err
		}
		h.symmetric.mixKey(dh[:])
	}

	pt, err := h.symmetric.decryptAndHash(msg[KeyLength:])
	if err != nil {
		return nil, err
	}
	h.step++
	return pt, nil
}

// IsComplete reports whether both Noise NK messages have been exchanged.
func (h *NoiseNKHandshake) IsComplete() bool {
	return h.step >= 2
}

// HandshakeHash returns the final 32-byte Noise handshake hash (channel binding).
func (h *NoiseNKHandshake) HandshakeHash() [32]byte {
	return h.symmetric.h
}

// Split derives directional transport cipher states (send, receive) for this peer.
func (h *NoiseNKHandshake) Split() (send, receive *CipherState, err error) {
	if !h.IsComplete() {
		return nil, nil, errors.New("handshake not complete")
	}
	if h.finished {
		return nil, nil, errors.New("handshake already split")
	}
	h.finished = true
	c1, c2 := h.symmetric.split()
	if h.initiator {
		return c1, c2, nil
	}
	return c2, c1, nil
}
