//go:build !js

package speech

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// Service provides Speech-to-Text (OpenAI Whisper API or local whisper-cli)
// and Text-to-Speech (OpenAI TTS API or OS-native macOS `say` / Linux `espeak`).
type Service struct {
	getCfg  func() protocol.SpeechConfig
	httpCli *http.Client
}

func NewService(getCfg func() protocol.SpeechConfig) *Service {
	return &Service{
		getCfg:  getCfg,
		httpCli: &http.Client{Timeout: 30 * time.Second},
	}
}

func (s *Service) apiKey(cfg protocol.SpeechConfig) string {
	envName := strings.TrimSpace(cfg.APIKeyEnv)
	if envName == "" {
		envName = "OPENAI_API_KEY"
	}
	return strings.TrimSpace(os.Getenv(envName))
}

func (s *Service) Status() protocol.SpeechStatus {
	cfg := s.getCfg()
	key := s.apiKey(cfg)
	st := protocol.SpeechStatus{
		Enabled: cfg.Enabled,
		Model:   cfg.Model,
		Voice:   cfg.Voice,
	}
	if st.Model == "" {
		st.Model = "whisper-1"
	}
	if st.Voice == "" {
		st.Voice = "alloy"
	}
	if key != "" || cfg.STTEndpoint != "" {
		st.STTReady = true
		st.STTProvider = "openai"
	} else if _, err := exec.LookPath("whisper-cli"); err == nil {
		st.STTReady = true
		st.STTProvider = "whisper-cli"
	} else {
		st.STTProvider = "native"
		st.STTReady = true // client-side NSGo core.StartSpeech native dictation
	}

	if key != "" || cfg.TTSEndpoint != "" {
		st.TTSReady = true
		st.TTSProvider = "openai"
	} else if runtime.GOOS == "darwin" {
		if _, err := exec.LookPath("say"); err == nil {
			st.TTSReady = true
			st.TTSProvider = "macos-say"
		}
	} else if _, err := exec.LookPath("espeak"); err == nil {
		st.TTSReady = true
		st.TTSProvider = "espeak"
	}
	return st
}

// Transcribe converts base64-encoded WAV/audio into text via OpenAI Whisper API or local whisper-cli.
func (s *Service) Transcribe(ctx context.Context, req protocol.SpeechTranscribeRequest) (protocol.SpeechTranscribeResponse, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.AudioBase64))
	if err != nil || len(raw) == 0 {
		return protocol.SpeechTranscribeResponse{}, errors.New("invalid or empty audioBase64 payload")
	}
	cfg := s.getCfg()
	key := s.apiKey(cfg)

	if key != "" || cfg.STTEndpoint != "" {
		endpoint := strings.TrimSpace(cfg.STTEndpoint)
		if endpoint == "" {
			endpoint = "https://api.openai.com/v1/audio/transcriptions"
		}
		model := strings.TrimSpace(cfg.Model)
		if model == "" {
			model = "whisper-1"
		}
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		ext := "wav"
		if strings.Contains(req.MimeType, "webm") {
			ext = "webm"
		}
		fw, err := mw.CreateFormFile("file", "audio."+ext)
		if err != nil {
			return protocol.SpeechTranscribeResponse{}, err
		}
		_, _ = fw.Write(raw)
		_ = mw.WriteField("model", model)
		if req.Language != "" {
			_ = mw.WriteField("language", req.Language)
		}
		_ = mw.Close()

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
		if err != nil {
			return protocol.SpeechTranscribeResponse{}, err
		}
		httpReq.Header.Set("Content-Type", mw.FormDataContentType())
		if key != "" {
			httpReq.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := s.httpCli.Do(httpReq)
		if err != nil {
			return protocol.SpeechTranscribeResponse{}, err
		}
		defer resp.Body.Close()
		respBytes, _ := io.ReadAll(resp.Body)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return protocol.SpeechTranscribeResponse{}, fmt.Errorf("stt api (%d): %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
		}
		var parsed struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err != nil {
			return protocol.SpeechTranscribeResponse{}, err
		}
		return protocol.SpeechTranscribeResponse{Text: strings.TrimSpace(parsed.Text), Provider: "openai"}, nil
	}

	// Local whisper-cli fallback
	if bin, err := exec.LookPath("whisper-cli"); err == nil {
		tmp := filepath.Join(os.TempDir(), fmt.Sprintf("kaji-stt-%d.wav", time.Now().UnixNano()))
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			return protocol.SpeechTranscribeResponse{}, err
		}
		defer os.Remove(tmp)
		out, err := exec.CommandContext(ctx, bin, "-f", tmp, "-nt").Output()
		if err != nil {
			return protocol.SpeechTranscribeResponse{}, fmt.Errorf("whisper-cli: %w", err)
		}
		return protocol.SpeechTranscribeResponse{Text: strings.TrimSpace(string(out)), Provider: "whisper-cli"}, nil
	}

	return protocol.SpeechTranscribeResponse{}, errors.New("no server STT provider configured (set OPENAI_API_KEY, STTEndpoint, or install whisper-cli; or use built-in native dictation)")
}

// Synthesize converts text to speech via OpenAI TTS API or macOS `say` / Linux `espeak`.
func (s *Service) Synthesize(ctx context.Context, req protocol.SpeechSynthesizeRequest) (protocol.SpeechSynthesizeResponse, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return protocol.SpeechSynthesizeResponse{}, errors.New("text cannot be empty")
	}
	cfg := s.getCfg()
	key := s.apiKey(cfg)
	voice := strings.TrimSpace(req.Voice)
	if voice == "" {
		voice = strings.TrimSpace(cfg.Voice)
	}
	if voice == "" {
		voice = "alloy"
	}

	if key != "" || cfg.TTSEndpoint != "" {
		endpoint := strings.TrimSpace(cfg.TTSEndpoint)
		if endpoint == "" {
			endpoint = "https://api.openai.com/v1/audio/speech"
		}
		payload, _ := json.Marshal(map[string]any{
			"model":           "tts-1",
			"input":           text,
			"voice":           voice,
			"response_format": "wav",
		})
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return protocol.SpeechSynthesizeResponse{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if key != "" {
			httpReq.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := s.httpCli.Do(httpReq)
		if err != nil {
			return protocol.SpeechSynthesizeResponse{}, err
		}
		defer resp.Body.Close()
		audioBytes, _ := io.ReadAll(resp.Body)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return protocol.SpeechSynthesizeResponse{}, fmt.Errorf("tts api (%d): %s", resp.StatusCode, strings.TrimSpace(string(audioBytes)))
		}
		return protocol.SpeechSynthesizeResponse{
			AudioBase64: base64.StdEncoding.EncodeToString(audioBytes),
			MimeType:    "audio/wav",
			Provider:    "openai",
		}, nil
	}

	if runtime.GOOS == "darwin" {
		if bin, err := exec.LookPath("say"); err == nil {
			if err := exec.CommandContext(ctx, bin, text).Start(); err == nil {
				return protocol.SpeechSynthesizeResponse{Provider: "macos-say", SpokenLocal: true}, nil
			}
		}
	}
	if bin, err := exec.LookPath("espeak"); err == nil {
		if err := exec.CommandContext(ctx, bin, text).Start(); err == nil {
			return protocol.SpeechSynthesizeResponse{Provider: "espeak", SpokenLocal: true}, nil
		}
	}
	return protocol.SpeechSynthesizeResponse{}, errors.New("no TTS provider available")
}
