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
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Service provides Speech-to-Text (OpenAI-compatible transcription API or local whisper-cli with downloadable ggml models), streaming dictation sessions, and Text-to-Speech (OpenAI-compatible speech API or OS-native macOS `say` / Linux `espeak`). Settings resolve per site (dictation / voiceMode).
type Service struct {
	getCfg    func() protocol.SpeechConfig
	httpCli   *http.Client
	models    *ModelLibrary
	dictation *DictationManager
	account   *everyAPIAccount
}

func NewService(getCfg func() protocol.SpeechConfig) *Service {
	s := &Service{
		getCfg:  getCfg,
		httpCli: &http.Client{Timeout: 30 * time.Second},
	}
	s.dictation = NewDictationManager(s.transcribeSegment, "")
	s.dictation.recognize = s.recognize
	return s
}

// WithHomeDir enables the local model library under homeDir/models/local-speech and dictation debug recordings (KAJI_DICTATION_DEBUG=1) under homeDir/recordings/dictation.
func (s *Service) WithHomeDir(homeDir string) *Service {
	if strings.TrimSpace(homeDir) == "" {
		return s
	}
	s.models = NewModelLibrary(filepath.Join(homeDir, "models", "local-speech"))
	debugDir := ""
	if isDictationDebugEnabled() {
		debugDir = filepath.Join(homeDir, "recordings", "dictation")
	}
	s.dictation = NewDictationManager(s.transcribeSegment, debugDir)
	s.dictation.recognize = s.recognize
	return s
}

// Models returns the local speech model library, or nil when no home directory is configured.
func (s *Service) Models() *ModelLibrary { return s.models }

// Dictation returns the streaming dictation session manager.
func (s *Service) Dictation() *DictationManager { return s.dictation }

func (s *Service) Status() protocol.SpeechStatus {
	cfg := s.getCfg()
	stt := s.resolveSTT(protocol.SpeechSiteDictation)
	tts := s.resolveTTS(protocol.SpeechSiteVoiceMode)
	st := protocol.SpeechStatus{
		Enabled:     cfg.Enabled,
		Model:       defaultSTTModel,
		Voice:       tts.Voice,
		STTProvider: stt.Provider,
		// Native dictation runs client-side through NSGo core.StartSpeech, so STT is always available.
		STTReady:    true,
		TTSProvider: tts.Provider,
		TTSReady:    tts.Provider != "",
		Dictation:   s.siteStatus(protocol.SpeechSiteDictation),
		VoiceMode:   s.siteStatus(protocol.SpeechSiteVoiceMode),
	}
	if stt.Provider == providerOpenAI {
		st.Model = stt.Model
	} else if m := strings.TrimSpace(cfg.Model); m != "" {
		st.Model = m
	}
	if s.models != nil {
		st.LocalModelsDir = s.models.Dir()
	}
	return st
}

// Transcribe converts base64-encoded WAV/audio into text via the site's STT engine.
func (s *Service) Transcribe(ctx context.Context, req protocol.SpeechTranscribeRequest) (protocol.SpeechTranscribeResponse, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.AudioBase64))
	if err != nil || len(raw) == 0 {
		return protocol.SpeechTranscribeResponse{}, errors.New("invalid or empty audioBase64 payload")
	}
	plan := s.resolveSTT(req.Site)
	if lang := strings.TrimSpace(req.Language); lang != "" {
		plan.Language = lang
	}
	text, err := s.transcribeAudio(ctx, plan, raw, req.MimeType)
	if err != nil {
		return protocol.SpeechTranscribeResponse{}, err
	}
	return protocol.SpeechTranscribeResponse{Text: text, Provider: plan.Provider}, nil
}

// transcribeSegment transcribes one committed 16 kHz mono WAV dictation segment.
func (s *Service) transcribeSegment(ctx context.Context, wav []byte, site, language string) (string, error) {
	plan := s.resolveSTT(site)
	if lang := strings.TrimSpace(language); lang != "" {
		plan.Language = lang
	}
	return s.transcribeAudio(ctx, plan, wav, "audio/wav")
}

// StartDictation opens a streaming dictation session when the site's STT engine runs on the daemon.
func (s *Service) StartDictation(owner string, req protocol.DictationStartRequest, emit DictationEmitter) (protocol.DictationStartResponse, error) {
	plan := s.resolveSTT(req.Site)
	if !plan.Enabled {
		return protocol.DictationStartResponse{}, errors.New("dictation is disabled")
	}
	if !plan.Streaming() {
		return protocol.DictationStartResponse{}, errors.New("dictation STT not configured")
	}
	if plan.Provider == providerEveryAPI {
		// Say now that nobody is signed in, not once the user has spoken.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err := s.account.credential(ctx)
		cancel()
		if err != nil {
			return protocol.DictationStartResponse{}, err
		}
	}
	resp, err := s.dictation.Start(owner, req, emit)
	resp.Provider = plan.Provider
	return resp, err
}

func (s *Service) transcribeAudio(ctx context.Context, plan sttPlan, raw []byte, mimeType string) (string, error) {
	if !plan.Enabled {
		return "", errors.New("speech-to-text is disabled for this feature")
	}
	switch plan.Provider {
	case providerEveryAPI:
		return "", errors.New("a voice call streams its audio")
	case providerOpenAI:
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		ext := "wav"
		if strings.Contains(mimeType, "webm") {
			ext = "webm"
		}
		fw, err := mw.CreateFormFile("file", "audio."+ext)
		if err != nil {
			return "", err
		}
		_, _ = fw.Write(raw)
		_ = mw.WriteField("model", plan.Model)
		if plan.Language != "" {
			_ = mw.WriteField("language", plan.Language)
		}
		_ = mw.Close()

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, plan.Endpoint, &body)
		if err != nil {
			return "", err
		}
		httpReq.Header.Set("Content-Type", mw.FormDataContentType())
		if plan.APIKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+plan.APIKey)
		}
		resp, err := s.httpCli.Do(httpReq)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		respBytes, _ := io.ReadAll(resp.Body)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("stt api (%d): %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
		}
		var parsed struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err != nil {
			return "", err
		}
		return strings.TrimSpace(parsed.Text), nil

	case providerWhisperCLI:
		if plan.Binary == "" {
			return "", errors.New("whisper-cli is not installed; install whisper.cpp or choose another speech-to-text provider")
		}
		tmp := filepath.Join(os.TempDir(), fmt.Sprintf("kaji-stt-%d.wav", time.Now().UnixNano()))
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			return "", err
		}
		defer os.Remove(tmp)
		args := []string{"-f", tmp, "-nt", "-np"}
		if plan.ModelPath != "" {
			args = append(args, "-m", plan.ModelPath)
		}
		if plan.Language != "" {
			args = append(args, "-l", plan.Language)
		} else if plan.ModelPath != "" && !strings.HasSuffix(plan.ModelID, "-en") {
			args = append(args, "-l", "auto")
		}
		out, err := exec.CommandContext(ctx, plan.Binary, args...).Output()
		if err != nil {
			return "", fmt.Errorf("whisper-cli: %w", err)
		}
		return strings.Join(strings.Fields(string(out)), " "), nil
	}
	return "", errors.New("no server STT provider configured (set OPENAI_API_KEY, STTEndpoint, or install whisper-cli; or use built-in native dictation)")
}

// Synthesize converts text to speech via the site's TTS engine (OpenAI-compatible API, macOS `say`, or Linux `espeak`).
func (s *Service) Synthesize(ctx context.Context, req protocol.SpeechSynthesizeRequest) (protocol.SpeechSynthesizeResponse, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return protocol.SpeechSynthesizeResponse{}, errors.New("text cannot be empty")
	}
	site := req.Site
	if strings.TrimSpace(site) == "" {
		site = protocol.SpeechSiteVoiceMode
	}
	var plan ttsPlan
	if normalizeSite(site) == protocol.SpeechSiteCall {
		var err error
		if plan, err = s.callTTS(ctx); err != nil {
			return protocol.SpeechSynthesizeResponse{}, err
		}
	} else {
		plan = s.resolveTTS(site)
	}
	voice := firstNonEmpty(req.Voice, plan.Voice)

	switch plan.Provider {
	case providerOpenAI, providerEveryAPI:
		body := map[string]any{
			"model":           plan.Model,
			"input":           text,
			"voice":           voice,
			"response_format": "wav",
		}
		if plan.Speed > 0 {
			body["speed"] = plan.Speed
		}
		payload, _ := json.Marshal(body)
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, plan.Endpoint, bytes.NewReader(payload))
		if err != nil {
			return protocol.SpeechSynthesizeResponse{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if plan.APIKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+plan.APIKey)
		}
		resp, err := s.httpCli.Do(httpReq)
		if err != nil {
			return protocol.SpeechSynthesizeResponse{}, err
		}
		defer resp.Body.Close()
		audioBytes, _ := io.ReadAll(resp.Body)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			if plan.Provider == providerEveryAPI {
				s.account.refused(resp.StatusCode)
			}
			return protocol.SpeechSynthesizeResponse{}, fmt.Errorf("tts api (%d): %s", resp.StatusCode, strings.TrimSpace(string(audioBytes)))
		}
		return protocol.SpeechSynthesizeResponse{
			AudioBase64: base64.StdEncoding.EncodeToString(audioBytes),
			MimeType:    "audio/wav",
			Provider:    plan.Provider,
		}, nil
	case providerMacSay, providerEspeak:
		// Speaking goes on after the reply, so it must not end with the request's context, which the client's connection owns.
		// A reply can begin with a dash, as a list does, which both programs would take for an option.
		cmd := exec.Command(plan.Binary, "--", text)
		if err := cmd.Start(); err != nil {
			return protocol.SpeechSynthesizeResponse{}, err
		}
		go func() {
			if err := cmd.Wait(); err != nil {
				slog.Warn("speech program failed", "provider", plan.Provider, "err", err)
			}
		}()
		return protocol.SpeechSynthesizeResponse{Provider: plan.Provider, SpokenLocal: true}, nil
	}
	return protocol.SpeechSynthesizeResponse{}, errors.New("no TTS provider available")
}

var errNoModelLibrary = errors.New("local speech models are unavailable on this daemon")

// ListLocalModels reports the local model catalog with install state and which models a speech site uses.
func (s *Service) ListLocalModels() ([]protocol.LocalSpeechModel, error) {
	if s.models == nil {
		return nil, errNoModelLibrary
	}
	inUse := map[string]bool{}
	for _, site := range []string{protocol.SpeechSiteDictation, protocol.SpeechSiteVoiceMode} {
		if plan := s.resolveSTT(site); plan.Provider == providerWhisperCLI && plan.ModelID != "" {
			inUse[plan.ModelID] = true
		}
	}
	return s.models.List(inUse), nil
}

// DownloadLocalModel starts a background download; progress is visible through ListLocalModels.
func (s *Service) DownloadLocalModel(id string) error {
	if s.models == nil {
		return errNoModelLibrary
	}
	_, err := s.models.Download(id)
	return err
}

// DeleteLocalModel removes a downloaded model.
func (s *Service) DeleteLocalModel(id string) error {
	if s.models == nil {
		return errNoModelLibrary
	}
	return s.models.Delete(id)
}
