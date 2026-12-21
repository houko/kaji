package relay

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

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

// Seal encrypts an application frame while preserving its FrameKind.
// Noise NK prefixes a 1-byte kind tag inside the AEAD plaintext and chunks frames if needed.
func (sc *SecureChannel) Seal(kind FrameKind, plaintext []byte) ([]byte, error) {
	tagged := make([]byte, 1+len(plaintext))
	tagged[0] = byte(kind)
	copy(tagged[1:], plaintext)
	if sc.Mode == SecurityModeNoiseNK {
		return sc.sendCipher.EncryptWithAd(nil, tagged)
	}
	return EncryptBox(sc.boxKey, tagged)
}

// Open authenticates and decrypts a sealed frame, returning its original FrameKind and payload.
func (sc *SecureChannel) Open(sealed []byte) (FrameKind, []byte, error) {
	var tagged []byte
	var err error
	if sc.Mode == SecurityModeNoiseNK {
		tagged, err = sc.recvCipher.DecryptWithAd(nil, sealed)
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
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	return "kaji://pair?offer=" + url.QueryEscape(encoded), nil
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
	u, err := url.Parse(input)
	if err != nil {
		return protocol.PairingOffer{}, fmt.Errorf("parse pairing URL: %w", err)
	}
	if u.Scheme != "kaji" && u.Scheme != "paseo" && u.Scheme != "https" {
		return protocol.PairingOffer{}, fmt.Errorf("unsupported pairing scheme %q", u.Scheme)
	}
	encoded := u.Query().Get("offer")
	if encoded == "" && strings.HasPrefix(u.Fragment, "offer=") {
		encoded = strings.TrimPrefix(u.Fragment, "offer=")
	}
	if encoded == "" {
		return protocol.PairingOffer{}, errors.New("missing offer query parameter")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		raw, err = base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return protocol.PairingOffer{}, fmt.Errorf("decode pairing offer: %w", err)
		}
	}
	var offer protocol.PairingOffer
	if err := json.Unmarshal(raw, &offer); err != nil {
		return protocol.PairingOffer{}, fmt.Errorf("unmarshal pairing offer: %w", err)
	}
	// Also tolerate Paseo v2 offer field names (daemonPublicKeyB64 / relay.endpoint).
	if offer.DaemonPublicKey == "" {
		var v2 struct {
			DaemonPublicKeyB64 string `json:"daemonPublicKeyB64"`
			Relay              *struct {
				Endpoint string `json:"endpoint"`
				UseTLS   bool   `json:"useTls"`
			} `json:"relay"`
		}
		if json.Unmarshal(raw, &v2) == nil {
			if v2.DaemonPublicKeyB64 != "" {
				offer.DaemonPublicKey = v2.DaemonPublicKeyB64
			}
			if v2.Relay != nil && v2.Relay.Endpoint != "" && offer.RelayURL == "" {
				scheme := "ws://"
				if v2.Relay.UseTLS {
					scheme = "wss://"
				}
				if strings.Contains(v2.Relay.Endpoint, "://") {
					offer.RelayURL = v2.Relay.Endpoint
				} else {
					offer.RelayURL = scheme + v2.Relay.Endpoint
				}
			}
		}
	}
	return offer, nil
}
