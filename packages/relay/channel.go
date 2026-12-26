package relay

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SecurityMode identifies whether a secure channel uses Noise NK or legacy NaCl box.
type SecurityMode string

const (
	SecurityModeNoiseNK SecurityMode = "noise_nk"
	SecurityModeLegacy  SecurityMode = "legacy_box"
)

// FrameKind preserves whether the application payload was text (JSON) or binary (terminal/file).
type FrameKind uint8

const (
	FrameText   FrameKind = 0x01
	FrameBinary FrameKind = 0x02
)

// SecureChannel encrypts and decrypts frames over an untrusted relay transport.
type SecureChannel struct {
	Mode       SecurityMode
	sendCipher *CipherState
	recvCipher *CipherState
	boxKey     [KeyLength]byte
}

// NewNoiseSecureChannel wraps split Noise NK transport ciphers.
func NewNoiseSecureChannel(send, recv *CipherState) *SecureChannel {
	return &SecureChannel{
		Mode:       SecurityModeNoiseNK,
		sendCipher: send,
		recvCipher: recv,
	}
}

// NewLegacyBoxChannel wraps a precomputed NaCl box shared key.
func NewLegacyBoxChannel(sharedKey [KeyLength]byte) *SecureChannel {
	return &SecureChannel{
		Mode:   SecurityModeLegacy,
		boxKey: sharedKey,
	}
}

var sealScratchPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 4096)
		return &b
	},
}

// Seal encrypts an application frame while preserving its FrameKind.
// Noise NK prefixes a 1-byte kind tag inside the AEAD plaintext and encrypts in-place.
func (sc *SecureChannel) Seal(kind FrameKind, plaintext []byte) ([]byte, error) {
	need := 1 + len(plaintext)
	if sc.Mode == SecurityModeNoiseNK {
		out := make([]byte, need, need+NoiseTagBytes)
		out[0] = byte(kind)
		copy(out[1:], plaintext)
		return sc.sendCipher.encryptTo(out[:0], nil, out)
	}
	bp := sealScratchPool.Get().(*[]byte)
	tagged := *bp
	if cap(tagged) < need {
		tagged = make([]byte, need)
	} else {
		tagged = tagged[:need]
	}
	tagged[0] = byte(kind)
	copy(tagged[1:], plaintext)
	out, err := EncryptBox(sc.boxKey, tagged)
	if cap(tagged) <= MaxRecordChunkSize+64 {
		*bp = tagged
		sealScratchPool.Put(bp)
	}
	return out, err
}

// sealRecordInPlace builds [kind(1)][flags(1)][total(4)][chunk] in buf and encrypts in-place for Noise NK.
// Caller must serialize writes to sc (e.g. SecureTransport.writeMu).
func (sc *SecureChannel) sealRecordInPlace(buf []byte, kind FrameKind, flags byte, total uint32, chunk []byte) (sealed, nextBuf []byte, err error) {
	plainLen := 6 + len(chunk)
	needCap := plainLen + NoiseTagBytes
	if cap(buf) < needCap {
		buf = make([]byte, plainLen, needCap)
	} else {
		buf = buf[:plainLen]
	}
	buf[0] = byte(kind)
	buf[1] = flags
	binary.BigEndian.PutUint32(buf[2:6], total)
	copy(buf[6:], chunk)

	if sc.Mode == SecurityModeNoiseNK {
		sealed, err = sc.sendCipher.encryptToUnlocked(buf[:0], nil, buf)
		return sealed, sealed, err
	}
	sealed, err = EncryptBox(sc.boxKey, buf)
	return sealed, buf, err
}

// Open authenticates and decrypts a sealed frame, returning its original FrameKind and payload.
func (sc *SecureChannel) Open(sealed []byte) (FrameKind, []byte, error) {
	kind, payload, _, err := sc.openTo(nil, sealed)
	return kind, payload, err
}

func (sc *SecureChannel) openTo(dst, sealed []byte) (FrameKind, []byte, []byte, error) {
	var tagged []byte
	var err error
	if sc.Mode == SecurityModeNoiseNK {
		tagged, err = sc.recvCipher.decryptTo(dst[:0], nil, sealed)
	} else {
		tagged, err = DecryptBox(sc.boxKey, sealed)
	}
	if err != nil {
		return 0, nil, tagged, err
	}
	if len(tagged) < 1 {
		return 0, nil, tagged, errors.New("empty decrypted relay record")
	}
	kind := FrameKind(tagged[0])
	if kind != FrameText && kind != FrameBinary {
		return 0, nil, tagged, fmt.Errorf("unknown frame kind 0x%02x", tagged[0])
	}
	return kind, tagged[1:], tagged, nil
}

// openInPlace decrypts sealed in-place (for Noise NK) without taking recvCipher.mu.
// Caller must serialize reads on sc (e.g. SecureTransport.readMu).
func (sc *SecureChannel) openInPlace(sealed []byte) (FrameKind, []byte, error) {
	var tagged []byte
	var err error
	if sc.Mode == SecurityModeNoiseNK {
		tagged, err = sc.recvCipher.decryptToUnlocked(sealed[:0], nil, sealed)
	} else {
		tagged, err = DecryptBox(sc.boxKey, sealed)
	}
	if err != nil {
		return 0, nil, err
	}
	if len(tagged) < 1 {
		return 0, nil, errors.New("empty decrypted relay record")
	}
	kind := FrameKind(tagged[0])
	if kind != FrameText && kind != FrameBinary {
		return 0, nil, fmt.Errorf("unknown frame kind 0x%02x", tagged[0])
	}
	return kind, tagged[1:], nil
}

// EncodePairingURL encodes a PairingOffer into a kaji://pair?... link suitable for QR codes.
func EncodePairingURL(offer protocol.PairingOffer) (string, error) {
	if offer.Version == 0 {
		offer.Version = 1
	}
	raw, err := json.Marshal(offer)
	if err != nil {
		return "", err
	}
	const prefix = "kaji://pair?offer="
	// RawURLEncoding only emits [A-Za-z0-9_-], which never requires URL query escaping.
	encLen := base64.RawURLEncoding.EncodedLen(len(raw))
	buf := make([]byte, len(prefix)+encLen)
	copy(buf, prefix)
	base64.RawURLEncoding.Encode(buf[len(prefix):], raw)
	return unsafe.String(unsafe.SliceData(buf), len(buf)), nil
}

func extractSimplePairingOffer(input string) (string, bool) {
	var rest string
	if strings.HasPrefix(input, "kaji://") {
		rest = input[len("kaji://"):]
	} else if strings.HasPrefix(input, "paseo://") {
		rest = input[len("paseo://"):]
	} else {
		return "", false
	}
	q := strings.IndexByte(rest, '?')
	if q < 0 {
		return "", false
	}
	for i := 0; i < q; i++ {
		c := rest[i]
		if c <= 0x20 || c >= 0x7f || c == '#' {
			return "", false
		}
	}
	query := rest[q+1:]
	if !strings.HasPrefix(query, "offer=") {
		return "", false
	}
	val := query[len("offer="):]
	if val == "" {
		return "", false
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		if c <= 0x20 || c >= 0x7f || c == '&' || c == '#' || c == '%' || c == '+' {
			return "", false
		}
	}
	return val, true
}

// DecodePairingURL parses a kaji://pair?... or paseo://pair?... pairing link or raw JSON offer.
func DecodePairingURL(input string) (protocol.PairingOffer, error) {
	input = strings.TrimSpace(input)
	if strings.HasPrefix(input, "{") {
		var offer protocol.PairingOffer
		if err := json.Unmarshal([]byte(input), &offer); err != nil {
			return protocol.PairingOffer{}, err
		}
		if offer.DaemonPublicKey == "" && offer.DirectURL == "" {
			return protocol.PairingOffer{}, errors.New("pairing offer missing endpoint and public key")
		}
		return offer, nil
	}
	encoded, fast := extractSimplePairingOffer(input)
	if !fast {
		u, err := url.Parse(input)
		if err != nil {
			return protocol.PairingOffer{}, fmt.Errorf("parse pairing URL: %w", err)
		}
		if u.Scheme != "kaji" && u.Scheme != "paseo" && u.Scheme != "https" {
			return protocol.PairingOffer{}, fmt.Errorf("unsupported pairing scheme %q", u.Scheme)
		}
		encoded = u.Query().Get("offer")
		if encoded == "" && strings.HasPrefix(u.Fragment, "offer=") {
			encoded = strings.TrimPrefix(u.Fragment, "offer=")
		}
		if encoded == "" {
			return protocol.PairingOffer{}, errors.New("missing offer query parameter")
		}
	}
	var stackRaw [512]byte
	var raw []byte
	maxLen := base64.RawURLEncoding.DecodedLen(len(encoded))
	if maxLen <= len(stackRaw) {
		n, err := base64.RawURLEncoding.Decode(stackRaw[:], unsafe.Slice(unsafe.StringData(encoded), len(encoded)))
		if err == nil {
			raw = stackRaw[:n]
		}
	}
	if raw == nil {
		var err error
		raw, err = base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			raw, err = base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return protocol.PairingOffer{}, fmt.Errorf("decode pairing offer: %w", err)
			}
		}
	}
	var offer protocol.PairingOffer
	if err := json.Unmarshal(raw, &offer); err != nil {
		return protocol.PairingOffer{}, fmt.Errorf("unmarshal pairing offer: %w", err)
	}
	// Also tolerate the Paseo v2 offer field name.
	if offer.DaemonPublicKey == "" {
		var v2 struct {
			DaemonPublicKeyB64 string `json:"daemonPublicKeyB64"`
		}
		if json.Unmarshal(raw, &v2) == nil {
			offer.DaemonPublicKey = v2.DaemonPublicKeyB64
		}
	}
	return offer, nil
}
