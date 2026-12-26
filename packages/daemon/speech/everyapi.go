//go:build !js

package speech

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// The models of a voice call. Both run at EveryAPI, which a call uses for all of its speech whatever the other speech settings say.
const (
	providerEveryAPI = "everyapi"
	callSTTModel     = "volc.seedasr.sauc.duration"
	callTTSModel     = "seed-tts-2.0"
)

const (
	// credentialTTL is how long the account's key is kept before the CLI is asked for it again.
	credentialTTL = 5 * time.Minute
	// recognizeTimeout ends a recognition that the gateway does not finish; it closes a connection after 130 seconds itself.
	recognizeTimeout = 135 * time.Second
	asrMessageLimit  = 1 << 20
	// asrFrameSamples is 200 ms of audio, the packet size the recognizer is meant for.
	asrFrameSamples = dictationSampleRate / 5
)

// Credential is what a request to EveryAPI needs.
type Credential struct {
	// BaseURL is the address of the OpenAI-compatible API, with its /v1.
	BaseURL string
	Key     string
}

// CredentialSource tells the credential of the account that is signed in on the daemon's computer.
type CredentialSource func(ctx context.Context) (Credential, error)

var errNoEveryAPI = errors.New("voice calls need EveryAPI on the daemon's computer")

// everyAPIAccount keeps the credential for a while: a call speaks sentence by sentence, and each answer of the CLI starts a process.
type everyAPIAccount struct {
	source CredentialSource

	mu   sync.Mutex
	held Credential
	at   time.Time
}

func (a *everyAPIAccount) credential(ctx context.Context) (Credential, error) {
	if a == nil || a.source == nil {
		return Credential{}, errNoEveryAPI
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.held.Key != "" && time.Since(a.at) < credentialTTL {
		return a.held, nil
	}
	c, err := a.source(ctx)
	if err != nil {
		return Credential{}, err
	}
	a.held, a.at = c, time.Now()
	return c, nil
}

// refused forgets a key the gateway did not take, so that a new sign-in counts at once.
func (a *everyAPIAccount) refused(status int) {
	if status != http.StatusUnauthorized && status != http.StatusForbidden {
		return
	}
	a.mu.Lock()
	a.held = Credential{}
	a.mu.Unlock()
}

// WithEveryAPI gives voice calls their account.
func (s *Service) WithEveryAPI(source CredentialSource) *Service {
	s.account = &everyAPIAccount{source: source}
	return s
}

// The Doubao ASR protocol v1, which EveryAPI's /v1/audio/stream speaks: a header of four bytes, a sequence number when flagged, the payload's size and the payload.
const (
	asrVersion = 0x11 // protocol 1, a header of one 32-bit word

	asrConfig = 0x1
	asrAudio  = 0x2
	asrResult = 0x9
	asrError  = 0xf

	asrSequenced = 0x1
	asrLast      = 0x2

	asrJSON = 0x10
	asrGzip = 0x01
)

func asrFrame(kind, flags, encoding byte, payload []byte) []byte {
	b := make([]byte, 8, 8+len(payload))
	b[0], b[1], b[2] = asrVersion, kind<<4|flags, encoding
	binary.BigEndian.PutUint32(b[4:], uint32(len(payload)))
	return append(b, payload...)
}

var errASRFrame = errors.New("speech recognition sent a message that Kaji cannot read")

// parseASRResult returns the text so far in a frame of the recognizer, and whether it is the final one.
func parseASRResult(frame []byte) (text string, last bool, err error) {
	if len(frame) < 4 || frame[0]>>4 != 1 {
		return "", false, errASRFrame
	}
	header := int(frame[0]&0xf) * 4
	kind, flags, encoding := frame[1]>>4, frame[1]&0xf, frame[2]
	if header < 4 || len(frame) < header {
		return "", false, errASRFrame
	}
	rest := frame[header:]
	word := func() (v uint32, ok bool) {
		if len(rest) < 4 {
			return 0, false
		}
		v, rest = binary.BigEndian.Uint32(rest), rest[4:]
		return v, true
	}
	if kind == asrError {
		code, _ := word()
		return "", false, fmt.Errorf("speech recognition failed (%d)", code)
	}
	if kind != asrResult {
		return "", false, nil
	}
	if flags&asrSequenced != 0 {
		if _, ok := word(); !ok {
			return "", false, errASRFrame
		}
	}
	size, ok := word()
	if !ok || uint64(size) > uint64(len(rest)) {
		return "", false, errASRFrame
	}
	payload := rest[:size]
	if encoding&0xf == asrGzip && len(payload) > 0 {
		zr, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return "", false, errASRFrame
		}
		if payload, err = io.ReadAll(io.LimitReader(zr, asrMessageLimit)); err != nil {
			return "", false, errASRFrame
		}
	}
	last = flags&asrLast != 0
	if len(payload) == 0 {
		return "", last, nil
	}
	var body struct {
		Result struct {
			Text string `json:"text"`
		} `json:"result"`
	}
	if json.Unmarshal(payload, &body) != nil {
		return "", false, errASRFrame
	}
	return body.Result.Text, last, nil
}

func asrStreamURL(base string) (string, error) {
	u, err := url.Parse(strings.TrimRight(base, "/") + "/audio/stream")
	if err != nil {
		return "", errors.New("EveryAPI has an invalid address")
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	default:
		return "", errors.New("EveryAPI has an invalid address")
	}
	u.RawQuery = url.Values{"model": {callSTTModel}}.Encode()
	return u.String(), nil
}

// recognize streams 16 kHz mono audio to EveryAPI until audio is closed and returns the final text. partial gets the text so far whenever it changes.
func (s *Service) recognize(ctx context.Context, audio <-chan []int16, partial func(string)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, recognizeTimeout)
	defer cancel()
	cred, err := s.account.credential(ctx)
	if err != nil {
		return "", err
	}
	address, err := asrStreamURL(cred.BaseURL)
	if err != nil {
		return "", err
	}
	conn, resp, err := websocket.Dial(ctx, address, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + cred.Key}}})
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			s.account.refused(resp.StatusCode)
			return "", fmt.Errorf("EveryAPI refused speech recognition (%d)", resp.StatusCode)
		}
		return "", fmt.Errorf("EveryAPI speech recognition: %w", err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(asrMessageLimit)

	config, _ := json.Marshal(map[string]any{
		"user":    map[string]any{"uid": "kaji"},
		"audio":   map[string]any{"format": "pcm", "codec": "raw", "rate": dictationSampleRate, "bits": 16, "channel": 1},
		"request": map[string]any{"model_name": "bigmodel", "enable_itn": true, "enable_punc": true},
	})
	if err := conn.Write(ctx, websocket.MessageBinary, asrFrame(asrConfig, 0, asrJSON, config)); err != nil {
		return "", fmt.Errorf("EveryAPI speech recognition: %w", err)
	}
	// A failed write also ends the reads below, whose error is the one that says why.
	go func() { _ = sendASRAudio(ctx, conn, audio) }()

	text := ""
	for {
		_, frame, err := conn.Read(ctx)
		if err != nil {
			return "", fmt.Errorf("EveryAPI speech recognition ended early: %w", err)
		}
		heard, last, err := parseASRResult(frame)
		if err != nil {
			return "", err
		}
		if heard != "" && heard != text {
			text = heard
			if !last {
				partial(text)
			}
		}
		if last {
			_ = conn.Close(websocket.StatusNormalClosure, "")
			return strings.TrimSpace(text), nil
		}
	}
}

func sendASRAudio(ctx context.Context, conn *websocket.Conn, audio <-chan []int16) error {
	var pending []int16
	send := func(flags byte) error {
		raw := make([]byte, 2*len(pending))
		for i, v := range pending {
			binary.LittleEndian.PutUint16(raw[2*i:], uint16(v))
		}
		pending = pending[:0]
		return conn.Write(ctx, websocket.MessageBinary, asrFrame(asrAudio, flags, 0, raw))
	}
	for {
		select {
		case chunk, more := <-audio:
			if !more {
				return send(asrLast)
			}
			if pending = append(pending, chunk...); len(pending) >= asrFrameSamples {
				if err := send(0); err != nil {
					return err
				}
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
