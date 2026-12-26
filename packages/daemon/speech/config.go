//go:build !js

package speech

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Provider names reported to clients. "native" means the client dictates on-device through NSGo core.StartSpeech.
const (
	providerOpenAI     = "openai"
	providerWhisperCLI = "whisper-cli"
	providerNative     = "native"
	providerMacSay     = "macos-say"
	providerEspeak     = "espeak"
)

const (
	defaultSTTEndpoint = "https://api.openai.com/v1/audio/transcriptions"
	defaultTTSEndpoint = "https://api.openai.com/v1/audio/speech"
	defaultSTTModel    = "whisper-1"
	defaultTTSModel    = "tts-1"
	defaultVoice       = "alloy"
)

// sttPlan is the resolved speech-to-text engine for one site.
type sttPlan struct {
	Enabled   bool
	Provider  string // openai | whisper-cli | native | everyapi
	Endpoint  string
	Model     string
	Language  string
	APIKey    string
	Binary    string // whisper-cli path
	ModelPath string // local ggml model file, empty = whisper-cli default
	ModelID   string // local catalog model ID when ModelPath is set
}

// Streaming reports whether the daemon itself can transcribe audio for this site.
func (p sttPlan) Streaming() bool {
	return p.Enabled && (p.Provider == providerOpenAI || p.Provider == providerEveryAPI || (p.Provider == providerWhisperCLI && p.Binary != ""))
}

// ttsPlan is the resolved text-to-speech engine for one site.
type ttsPlan struct {
	Provider string // openai | macos-say | espeak | everyapi | ""
	Endpoint string
	Model    string
	Voice    string
	Speed    float64
	APIKey   string
	Binary   string
}

func normalizeSite(site string) string {
	if strings.EqualFold(strings.TrimSpace(site), protocol.SpeechSiteCall) {
		return protocol.SpeechSiteCall
	}
	if strings.EqualFold(strings.TrimSpace(site), protocol.SpeechSiteVoiceMode) || strings.EqualFold(strings.TrimSpace(site), "voice") {
		return protocol.SpeechSiteVoiceMode
	}
	return protocol.SpeechSiteDictation
}

func featureFor(cfg protocol.SpeechConfig, site string) protocol.SpeechFeatureConfig {
	var f *protocol.SpeechFeatureConfig
	if site == protocol.SpeechSiteVoiceMode {
		f = cfg.VoiceMode
	} else {
		f = cfg.Dictation
	}
	if f == nil {
		return protocol.SpeechFeatureConfig{}
	}
	return *f
}

func firstEnv(names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" {
			return v
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func envDisabled(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "0", "false", "no", "off":
		return true
	}
	return false
}

func joinBaseURL(base, path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return ""
	}
	return base + path
}

func (s *Service) resolveSTT(site string) sttPlan {
	site = normalizeSite(site)
	if site == protocol.SpeechSiteCall {
		return sttPlan{Enabled: true, Provider: providerEveryAPI, Model: callSTTModel}
	}
	cfg := s.getCfg()
	feat := featureFor(cfg, site)
	eng := feat.STT

	plan := sttPlan{Enabled: !feat.Disabled}
	if site == protocol.SpeechSiteDictation {
		if envDisabled("KAJI_DICTATION_ENABLED") {
			plan.Enabled = false
		}
		plan.Language = firstNonEmpty(firstEnv("KAJI_DICTATION_LANGUAGE"), eng.Language, cfg.Language)
	} else {
		if envDisabled("KAJI_VOICE_MODE_ENABLED") {
			plan.Enabled = false
		}
		plan.Language = firstNonEmpty(firstEnv("KAJI_VOICE_LANGUAGE", "KAJI_DICTATION_LANGUAGE"), eng.Language, cfg.Language)
	}

	keyEnv := firstNonEmpty(eng.APIKeyEnv, cfg.APIKeyEnv, "OPENAI_API_KEY")
	plan.APIKey = firstEnv(keyEnv)
	explicitEndpoint := firstNonEmpty(joinBaseURL(eng.BaseURL, "/audio/transcriptions"), cfg.STTEndpoint)
	plan.Endpoint = firstNonEmpty(explicitEndpoint, joinBaseURL(firstEnv("OPENAI_STT_BASE_URL", "OPENAI_BASE_URL"), "/audio/transcriptions"), defaultSTTEndpoint)

	providerEnv := "KAJI_DICTATION_STT_PROVIDER"
	localModelEnv := "KAJI_DICTATION_LOCAL_STT_MODEL"
	if site == protocol.SpeechSiteVoiceMode {
		providerEnv = "KAJI_VOICE_STT_PROVIDER"
		localModelEnv = "KAJI_VOICE_LOCAL_STT_MODEL"
	}
	provider := strings.ToLower(firstNonEmpty(firstEnv(providerEnv), eng.Provider))
	var whisperBin string

	switch provider {
	case "openai":
		plan.Provider = providerOpenAI
	case "local", "whisper-cli":
		plan.Provider = providerWhisperCLI
		whisperBin, _ = exec.LookPath("whisper-cli")
	case "native":
		plan.Provider = providerNative
	default:
		switch {
		case plan.APIKey != "" || explicitEndpoint != "":
			plan.Provider = providerOpenAI
		default:
			whisperBin, _ = exec.LookPath("whisper-cli")
			if whisperBin != "" {
				plan.Provider = providerWhisperCLI
			} else {
				plan.Provider = providerNative
			}
		}
	}

	switch plan.Provider {
	case providerOpenAI:
		plan.Model = firstNonEmpty(eng.Model, firstEnv("STT_MODEL"), cfg.Model, defaultSTTModel)
	case providerWhisperCLI:
		plan.Binary = whisperBin
		if s.models != nil {
			plan.ModelID, plan.ModelPath = s.models.resolveInstalled(firstNonEmpty(firstEnv(localModelEnv), eng.Model))
		}
		plan.Model = firstNonEmpty(plan.ModelID, "whisper-cli")
	}
	return plan
}

// callTTS is the engine of a voice call.
func (s *Service) callTTS(ctx context.Context) (ttsPlan, error) {
	cred, err := s.account.credential(ctx)
	if err != nil {
		return ttsPlan{}, err
	}
	return ttsPlan{Provider: providerEveryAPI, Endpoint: joinBaseURL(cred.BaseURL, "/audio/speech"), Model: callTTSModel, Voice: defaultVoice, APIKey: cred.Key}, nil
}

func (s *Service) resolveTTS(site string) ttsPlan {
	site = normalizeSite(site)
	cfg := s.getCfg()
	eng := featureFor(cfg, site).TTS

	keyEnv := firstNonEmpty(eng.APIKeyEnv, cfg.APIKeyEnv, "OPENAI_API_KEY")
	plan := ttsPlan{
		APIKey: firstEnv(keyEnv),
		Voice:  firstNonEmpty(eng.Voice, firstEnv("TTS_VOICE"), cfg.Voice, defaultVoice),
		Model:  firstNonEmpty(eng.Model, firstEnv("TTS_MODEL"), defaultTTSModel),
		Speed:  eng.Speed,
	}
	explicitEndpoint := firstNonEmpty(joinBaseURL(eng.BaseURL, "/audio/speech"), cfg.TTSEndpoint)
	plan.Endpoint = firstNonEmpty(explicitEndpoint, joinBaseURL(firstEnv("OPENAI_TTS_BASE_URL", "OPENAI_BASE_URL"), "/audio/speech"), defaultTTSEndpoint)

	providerEnv := "KAJI_DICTATION_TTS_PROVIDER"
	if site == protocol.SpeechSiteVoiceMode {
		providerEnv = "KAJI_VOICE_TTS_PROVIDER"
	}
	provider := strings.ToLower(firstNonEmpty(firstEnv(providerEnv), eng.Provider))
	useOpenAI := provider == "openai" || (provider == "" && (plan.APIKey != "" || explicitEndpoint != ""))
	if useOpenAI {
		plan.Provider = providerOpenAI
		return plan
	}
	if runtime.GOOS == "darwin" {
		if bin, err := exec.LookPath("say"); err == nil {
			plan.Provider, plan.Binary = providerMacSay, bin
			return plan
		}
	} else if bin, err := exec.LookPath("espeak"); err == nil {
		plan.Provider, plan.Binary = providerEspeak, bin
	}
	return plan
}

func (s *Service) siteStatus(site string) *protocol.SpeechSiteStatus {
	stt := s.resolveSTT(site)
	tts := s.resolveTTS(site)
	return &protocol.SpeechSiteStatus{
		Enabled:     stt.Enabled,
		STTProvider: stt.Provider,
		STTModel:    stt.Model,
		Language:    stt.Language,
		TTSProvider: tts.Provider,
		Voice:       tts.Voice,
		Streaming:   stt.Streaming(),
	}
}
