package protocol

// Streaming dictation, local speech model management, and the voice-mode orchestration session (ported from Paseo's dictation-stream-manager, speech-models-session, and voice-session).
const (
	// Streaming dictation. Start and finish are correlated RPCs; chunk and cancel are fire-and-forget and answered through MsgDictationStreamEvent (ack, partial, final, error).
	MsgDictationStartReq    = "dictation.start.request"
	MsgDictationStartResp   = "dictation.start.response"
	MsgDictationChunk       = "dictation.chunk"
	MsgDictationFinishReq   = "dictation.finish.request"
	MsgDictationFinishResp  = "dictation.finish.response"
	MsgDictationCancel      = "dictation.cancel"
	MsgDictationStreamEvent = "dictation.stream.event"

	// Local speech model library under $KAJI_HOME/models/local-speech.
	MsgSpeechLocalModelsListReq      = "speech.local_models.list.request"
	MsgSpeechLocalModelsListResp     = "speech.local_models.list.response"
	MsgSpeechLocalModelsDownloadReq  = "speech.local_models.download.request"
	MsgSpeechLocalModelsDownloadResp = "speech.local_models.download.response"
	MsgSpeechLocalModelsDeleteReq    = "speech.local_models.delete.request"
	MsgSpeechLocalModelsDeleteResp   = "speech.local_models.delete.response"

	// Voice-mode orchestration session.
	MsgVoiceSessionEnsureReq  = "voice.session.ensure.request"
	MsgVoiceSessionEnsureResp = "voice.session.ensure.response"
)

// DictationPCMFormat is the default wire format for dictation chunks: little-endian 16-bit mono PCM.
const DictationPCMFormat = "audio/pcm;rate=16000;bits=16"

// Speech sites select per-feature STT/TTS settings.
const (
	SpeechSiteDictation = "dictation"
	SpeechSiteVoiceMode = "voiceMode"
	// SpeechSiteCall is a voice call with a session. It always uses EveryAPI, with the account of the daemon's computer, and none of the speech settings.
	SpeechSiteCall = "call"
)

// VoiceSessionLabel marks the hidden voice-mode orchestration session; clients hide sessions carrying it.
const VoiceSessionLabel = "kaji.voice"

// Dictation stream event kinds.
const (
	DictationEventAck     = "ack"
	DictationEventPartial = "partial"
	DictationEventFinal   = "final"
	DictationEventError   = "error"
)

type DictationStartRequest struct {
	DictationID string `json:"dictationId"`
	Format      string `json:"format,omitempty"`
	Language    string `json:"language,omitempty"`
	Site        string `json:"site,omitempty"` // "dictation" (default) | "voiceMode" | "call"
}

type DictationStartResponse struct {
	DictationID string `json:"dictationId"`
	AckSeq      int    `json:"ackSeq"`
	Provider    string `json:"provider,omitempty"`
}

type DictationChunkMessage struct {
	DictationID string `json:"dictationId"`
	Seq         int    `json:"seq"`
	AudioBase64 string `json:"audioBase64"`
	Format      string `json:"format,omitempty"`
}

type DictationFinishRequest struct {
	DictationID string `json:"dictationId"`
	FinalSeq    int    `json:"finalSeq"`
}

type DictationFinishResponse struct {
	DictationID string `json:"dictationId"`
	TimeoutMs   int    `json:"timeoutMs"`
}

type DictationCancelMessage struct {
	DictationID string `json:"dictationId"`
}

// DictationStreamEvent is pushed only to the client that owns the stream.
type DictationStreamEvent struct {
	DictationID        string `json:"dictationId"`
	Kind               string `json:"kind"` // ack | partial | final | error
	AckSeq             int    `json:"ackSeq"`
	Text               string `json:"text,omitempty"`
	Error              string `json:"error,omitempty"`
	Retryable          bool   `json:"retryable,omitempty"`
	DebugRecordingPath string `json:"debugRecordingPath,omitempty"`
}

// LocalSpeechModel describes one catalog model and its install state.
type LocalSpeechModel struct {
	ID                string   `json:"id"`
	Kind              string   `json:"kind"` // "stt"
	Label             string   `json:"label"`
	Description       string   `json:"description,omitempty"`
	Languages         []string `json:"languages,omitempty"`
	DownloadSizeBytes int64    `json:"downloadSizeBytes"`
	IsDefault         bool     `json:"isDefault,omitempty"`
	InUse             bool     `json:"inUse,omitempty"`
	Status            string   `json:"status"` // installed | not_installed | downloading | failed
	ReceivedBytes     int64    `json:"receivedBytes,omitempty"`
	TotalBytes        int64    `json:"totalBytes,omitempty"`
	Error             string   `json:"error,omitempty"`
}

type LocalSpeechModelRequest struct {
	ModelID string `json:"modelId"`
}

type VoiceSessionEnsureRequest struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
}

// SpeechFeatureConfig holds per-feature (dictation / voice mode) speech overrides. Empty fields fall back to the top-level SpeechConfig.
type SpeechFeatureConfig struct {
	Disabled bool               `json:"disabled,omitempty" yaml:"disabled,omitempty"`
	STT      SpeechEngineConfig `json:"stt,omitempty" yaml:"stt,omitempty"`
	TTS      SpeechEngineConfig `json:"tts,omitempty" yaml:"tts,omitempty"`
	LLM      *VoiceLLMConfig    `json:"llm,omitempty" yaml:"llm,omitempty"`
}

// SpeechEngineConfig configures one STT or TTS engine.
type SpeechEngineConfig struct {
	Provider  string  `json:"provider,omitempty" yaml:"provider,omitempty"` // "" (auto) | "openai" | "local" | "system"
	Model     string  `json:"model,omitempty" yaml:"model,omitempty"`       // OpenAI model ID or local model ID
	Language  string  `json:"language,omitempty" yaml:"language,omitempty"`
	Voice     string  `json:"voice,omitempty" yaml:"voice,omitempty"`
	Speed     float64 `json:"speed,omitempty" yaml:"speed,omitempty"`
	BaseURL   string  `json:"baseUrl,omitempty" yaml:"base_url,omitempty"`
	APIKeyEnv string  `json:"apiKeyEnv,omitempty" yaml:"api_key_env,omitempty"`
}

// VoiceLLMConfig selects the provider/model of the voice-mode orchestration session.
type VoiceLLMConfig struct {
	Provider string `json:"provider,omitempty" yaml:"provider,omitempty"`
	Model    string `json:"model,omitempty" yaml:"model,omitempty"`
}

// SpeechSiteStatus reports the resolved engines for one speech site.
type SpeechSiteStatus struct {
	Enabled     bool   `json:"enabled"`
	STTProvider string `json:"sttProvider"`
	STTModel    string `json:"sttModel,omitempty"`
	Language    string `json:"language,omitempty"`
	TTSProvider string `json:"ttsProvider,omitempty"`
	Voice       string `json:"voice,omitempty"`
	Streaming   bool   `json:"streaming"`
}
