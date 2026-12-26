//go:build !js

package speech

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func asrReply(flags byte, text string, zipped bool) []byte {
	payload, _ := json.Marshal(map[string]any{"result": map[string]any{"text": text}})
	encoding := byte(asrJSON)
	if zipped {
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		_, _ = zw.Write(payload)
		_ = zw.Close()
		payload, encoding = b.Bytes(), asrJSON|asrGzip
	}
	frame := []byte{asrVersion, asrResult<<4 | flags | asrSequenced, encoding, 0, 0, 0, 0, 1}
	frame = binary.BigEndian.AppendUint32(frame, uint32(len(payload)))
	return append(frame, payload...)
}

// fakeGateway answers as EveryAPI does: a partial text after the first audio, the final one after the last.
func fakeGateway(t *testing.T, audioBytes *atomic.Int64) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/audio/stream", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key" || r.URL.Query().Get("model") != callSTTModel {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for first := true; ; {
			_, frame, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			if frame[1]>>4 == asrConfig {
				var cfg struct {
					Audio struct{ Rate int } `json:"audio"`
				}
				if json.Unmarshal(frame[8:], &cfg) != nil || cfg.Audio.Rate != 16000 {
					t.Errorf("configuration %s", frame[8:])
				}
				continue
			}
			audioBytes.Add(int64(len(frame) - 8))
			if frame[1]&asrLast != 0 {
				_ = conn.Write(r.Context(), websocket.MessageBinary, asrReply(asrLast, "open the readme", true))
				continue
			}
			if first {
				first = false
				_ = conn.Write(r.Context(), websocket.MessageBinary, asrReply(0, "open the", false))
			}
		}
	})
	mux.HandleFunc("/v1/audio/speech", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "Bearer key" || !strings.Contains(string(body), callTTSModel) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(encodeWAV16(make([]int16, 240), 24000))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func callService(source CredentialSource) *Service {
	return NewService(func() protocol.SpeechConfig { return protocol.SpeechConfig{Enabled: true} }).WithEveryAPI(source)
}

func TestCallStreamsToEveryAPI(t *testing.T) {
	// A call must not follow what the other speech features use.
	t.Setenv("OPENAI_API_KEY", "other")
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:1")
	var heard atomic.Int64
	gw := fakeGateway(t, &heard)
	svc := callService(func(context.Context) (Credential, error) { return Credential{BaseURL: gw.URL + "/v1", Key: "key"}, nil })
	events := make(chan protocol.DictationStreamEvent, 64)
	const format = "audio/pcm;rate=24000;bits=16"
	res, err := svc.StartDictation("me", protocol.DictationStartRequest{DictationID: "c1", Site: protocol.SpeechSiteCall, Format: format}, func(ev protocol.DictationStreamEvent) { events <- ev })
	if err != nil || res.Provider != providerEveryAPI {
		t.Fatalf("start = %+v, %v", res, err)
	}
	next := func(kind string) protocol.DictationStreamEvent {
		t.Helper()
		for {
			select {
			case ev := <-events:
				if ev.Kind == kind {
					return ev
				}
				if ev.Kind == protocol.DictationEventError {
					t.Fatalf("stream failed: %s", ev.Error)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("no %s event", kind)
			}
		}
	}
	chunk := base64.StdEncoding.EncodeToString(make([]byte, 2*2400)) // 100 ms
	for seq := range 10 {
		svc.Dictation().Chunk(protocol.DictationChunkMessage{DictationID: "c1", Seq: seq, AudioBase64: chunk, Format: format})
	}
	if ev := next(protocol.DictationEventPartial); ev.Text != "open the" {
		t.Fatalf("partial = %q", ev.Text)
	}
	if _, err := svc.Dictation().Finish(protocol.DictationFinishRequest{DictationID: "c1", FinalSeq: 9}); err != nil {
		t.Fatal(err)
	}
	if ev := next(protocol.DictationEventFinal); ev.Text != "open the readme" {
		t.Fatalf("final = %q", ev.Text)
	}
	// One second at 16 kHz, give or take the resampler's edge.
	if n := heard.Load(); n < 31900 || n > 32100 {
		t.Fatalf("the gateway got %d bytes of audio", n)
	}
	if n := svc.Dictation().Active(); n != 0 {
		t.Fatalf("%d streams left", n)
	}
	speech, err := svc.Synthesize(t.Context(), protocol.SpeechSynthesizeRequest{Text: "Hello", Site: protocol.SpeechSiteCall})
	if err != nil || speech.Provider != providerEveryAPI || speech.AudioBase64 == "" {
		t.Fatalf("synthesize = %+v, %v", speech, err)
	}
}

func TestCallNeverFallsBackFromEveryAPI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "other")
	signedOut := errors.New("signed out")
	for name, svc := range map[string]*Service{
		"no account": NewService(func() protocol.SpeechConfig { return protocol.SpeechConfig{} }),
		"signed out": callService(func(context.Context) (Credential, error) { return Credential{}, signedOut }),
	} {
		if _, err := svc.StartDictation("me", protocol.DictationStartRequest{DictationID: "c", Site: protocol.SpeechSiteCall}, nil); err == nil {
			t.Errorf("%s: a call started", name)
		}
		if res, err := svc.Synthesize(t.Context(), protocol.SpeechSynthesizeRequest{Text: "Hello", Site: protocol.SpeechSiteCall}); err == nil {
			t.Errorf("%s: spoke through %s", name, res.Provider)
		}
	}
}

// A key the gateway refuses is asked for again, so that signing in anew helps at once.
func TestCallAsksAgainForARefusedKey(t *testing.T) {
	var heard atomic.Int64
	gw := fakeGateway(t, &heard)
	asked := 0
	svc := callService(func(context.Context) (Credential, error) {
		asked++
		key := "key"
		if asked == 1 {
			key = "old"
		}
		return Credential{BaseURL: gw.URL + "/v1", Key: key}, nil
	})
	speak := func() error {
		_, err := svc.Synthesize(t.Context(), protocol.SpeechSynthesizeRequest{Text: "Hello", Site: protocol.SpeechSiteCall})
		return err
	}
	if speak() == nil {
		t.Fatal("the old key was taken")
	}
	for range 2 {
		if err := speak(); err != nil {
			t.Fatal(err)
		}
	}
	if asked != 2 {
		t.Fatalf("asked %d times for the key", asked)
	}
}

func TestParseASRResultRejectsBrokenFrames(t *testing.T) {
	good := asrReply(asrLast, "hi", false)
	for cut := range good {
		if _, last, err := parseASRResult(good[:cut]); err == nil && last {
			t.Errorf("a frame cut to %d bytes was final", cut)
		}
	}
	if _, _, err := parseASRResult([]byte{asrVersion, asrError << 4, asrJSON, 0, 0, 0, 0, 7}); err == nil {
		t.Error("an error frame was no error")
	}
}

// The real gateway: KAJI_TEST_EVERYAPI_KEY is a key for it and KAJI_TEST_CALL_WAV a 16 kHz mono recording.
func TestCallLive(t *testing.T) {
	key, file := os.Getenv("KAJI_TEST_EVERYAPI_KEY"), os.Getenv("KAJI_TEST_CALL_WAV")
	if key == "" || file == "" {
		t.Skip("needs KAJI_TEST_EVERYAPI_KEY and KAJI_TEST_CALL_WAV")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	pcm, rate, err := DecodeWAVPCM16(raw)
	if err != nil || rate != dictationSampleRate {
		t.Fatalf("rate %d, %v", rate, err)
	}
	svc := callService(func(context.Context) (Credential, error) { return Credential{BaseURL: "https://api.everyapi.ai/v1", Key: key}, nil })
	audio := make(chan []int16)
	var ended time.Time
	go func() {
		for len(pcm) > 0 {
			n := min(len(pcm), 1600)
			audio <- pcm[:n]
			pcm = pcm[n:]
			time.Sleep(100 * time.Millisecond)
		}
		ended = time.Now()
		close(audio)
	}()
	partials := 0
	text, err := svc.recognize(t.Context(), audio, func(s string) { partials++; t.Logf("partial %q", s) })
	if err != nil || text == "" {
		t.Fatalf("recognize = %q, %v", text, err)
	}
	t.Logf("final %q %v after the last audio, %d partials", text, time.Since(ended), partials)
	start := time.Now()
	res, err := svc.Synthesize(t.Context(), protocol.SpeechSynthesizeRequest{Text: "Sure, I will open it now.", Site: protocol.SpeechSiteCall})
	if err != nil {
		t.Fatal(err)
	}
	wav, _ := base64.StdEncoding.DecodeString(res.AudioBase64)
	out, outRate, err := DecodeWAVPCM16(wav)
	t.Logf("spoke %d samples at %d Hz after %v, %v", len(out), outRate, time.Since(start), err)
}
