//go:build !js

package speech

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func testCatalog(srvURL string, payload []byte) []localModelSpec {
	sum := sha256.Sum256(payload)
	return []localModelSpec{
		{ID: "whisper-test-en", Label: "Test EN", Languages: englishOnly, Size: int64(len(payload)), SHA256: hex.EncodeToString(sum[:]), URL: srvURL + "/good.bin", File: "ggml-test.en.bin", Default: true},
		{ID: "whisper-bad", Label: "Bad", Languages: multilingual, Size: int64(len(payload)), SHA256: strings.Repeat("0", 64), URL: srvURL + "/good.bin", File: "ggml-bad.bin"},
	}
}

func waitDone(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not finish")
	}
}

func modelByID(list []protocol.LocalSpeechModel, id string) protocol.LocalSpeechModel {
	for _, m := range list {
		if m.ID == id {
			return m
		}
	}
	return protocol.LocalSpeechModel{}
}

func TestModelLibraryDownloadVerifyDelete(t *testing.T) {
	payload := []byte(strings.Repeat("ggml", 4096))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	lib := newModelLibrary(dir, testCatalog(srv.URL, payload), srv.Client())
	defer lib.Close()

	if st := modelByID(lib.List(nil), "whisper-test-en"); st.Status != "not_installed" || !st.IsDefault {
		t.Fatalf("initial state = %+v", st)
	}
	done, err := lib.Download("whisper-test-en")
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, done)
	if st := modelByID(lib.List(map[string]bool{"whisper-test-en": true}), "whisper-test-en"); st.Status != "installed" || !st.InUse {
		t.Fatalf("after download = %+v", st)
	}
	if id, path := lib.resolveInstalled(""); id != "whisper-test-en" || path != filepath.Join(dir, "ggml-test.en.bin") {
		t.Fatalf("resolveInstalled = %q %q", id, path)
	}

	// Checksum mismatch is reported as failed and leaves nothing installed.
	done, err = lib.Download("whisper-bad")
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, done)
	if st := modelByID(lib.List(nil), "whisper-bad"); st.Status != "failed" || !strings.Contains(st.Error, "checksum") {
		t.Fatalf("bad model state = %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "ggml-bad.bin")); !os.IsNotExist(err) {
		t.Fatal("bad model file should not exist")
	}

	if err := lib.Delete("whisper-test-en"); err != nil {
		t.Fatal(err)
	}
	if st := modelByID(lib.List(nil), "whisper-test-en"); st.Status != "not_installed" {
		t.Fatalf("after delete = %+v", st)
	}
	if _, err := lib.Download("nope"); err == nil {
		t.Fatal("expected unknown model error")
	}
}

func TestModelLibraryRefusesDeleteWhileDownloading(t *testing.T) {
	payload := []byte(strings.Repeat("x", 1024))
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1024")
		_, _ = w.Write(payload[:512])
		w.(http.Flusher).Flush()
		<-release
		_, _ = w.Write(payload[512:])
	}))
	defer srv.Close()
	lib := newModelLibrary(t.TempDir(), testCatalog(srv.URL, payload), srv.Client())
	defer lib.Close()

	done, err := lib.Download("whisper-test-en")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := lib.Download("whisper-test-en")
	if again != done {
		t.Fatal("concurrent downloads should share one transfer")
	}
	deadline := time.Now().Add(5 * time.Second)
	for modelByID(lib.List(nil), "whisper-test-en").ReceivedBytes < 512 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if st := modelByID(lib.List(nil), "whisper-test-en"); st.Status != "downloading" || st.TotalBytes != 1024 {
		t.Fatalf("progress state = %+v", st)
	}
	if err := lib.Delete("whisper-test-en"); err == nil {
		t.Fatal("delete during download should fail")
	}
	close(release)
	waitDone(t, done)
	if st := modelByID(lib.List(nil), "whisper-test-en"); st.Status != "installed" {
		t.Fatalf("final state = %+v", st)
	}
}

func TestSiteConfigResolution(t *testing.T) {
	for _, k := range []string{"OPENAI_API_KEY", "KAJI_TEST_STT_KEY", "OPENAI_BASE_URL", "OPENAI_STT_BASE_URL", "STT_MODEL", "TTS_MODEL", "TTS_VOICE", "KAJI_DICTATION_LANGUAGE", "KAJI_VOICE_LANGUAGE", "KAJI_DICTATION_STT_PROVIDER", "KAJI_VOICE_STT_PROVIDER", "KAJI_VOICE_TTS_PROVIDER", "KAJI_DICTATION_ENABLED"} {
		t.Setenv(k, "")
	}
	t.Setenv("KAJI_TEST_STT_KEY", "sk-test")
	cfg := protocol.SpeechConfig{
		Language: "en",
		Voice:    "nova",
		Dictation: &protocol.SpeechFeatureConfig{
			STT: protocol.SpeechEngineConfig{Provider: "openai", Model: "gpt-4o-mini-transcribe", Language: "ja", BaseURL: "https://stt.example.test/v1/", APIKeyEnv: "KAJI_TEST_STT_KEY"},
		},
		VoiceMode: &protocol.SpeechFeatureConfig{
			STT: protocol.SpeechEngineConfig{Provider: "native"},
			TTS: protocol.SpeechEngineConfig{Provider: "openai", Voice: "shimmer", Speed: 1.25, Model: "gpt-4o-mini-tts"},
		},
	}
	s := NewService(func() protocol.SpeechConfig { return cfg })

	d := s.resolveSTT(protocol.SpeechSiteDictation)
	if d.Provider != providerOpenAI || d.Model != "gpt-4o-mini-transcribe" || d.Language != "ja" || d.Endpoint != "https://stt.example.test/v1/audio/transcriptions" || d.APIKey != "sk-test" || !d.Streaming() {
		t.Fatalf("dictation plan = %+v", d)
	}
	v := s.resolveSTT(protocol.SpeechSiteVoiceMode)
	if v.Provider != providerNative || v.Language != "en" || v.Streaming() {
		t.Fatalf("voice plan = %+v", v)
	}
	tts := s.resolveTTS(protocol.SpeechSiteVoiceMode)
	if tts.Provider != providerOpenAI || tts.Voice != "shimmer" || tts.Speed != 1.25 || tts.Model != "gpt-4o-mini-tts" || tts.Endpoint != defaultTTSEndpoint {
		t.Fatalf("tts plan = %+v", tts)
	}

	t.Setenv("KAJI_DICTATION_LANGUAGE", "de")
	t.Setenv("KAJI_DICTATION_ENABLED", "false")
	d = s.resolveSTT(protocol.SpeechSiteDictation)
	if d.Language != "de" || d.Enabled || d.Streaming() {
		t.Fatalf("env override plan = %+v", d)
	}
	if _, err := s.StartDictation("o", protocol.DictationStartRequest{DictationID: "x"}, nil); err == nil {
		t.Fatal("disabled dictation should refuse to start")
	}
	st := s.Status()
	if st.Dictation == nil || st.Dictation.Enabled || st.VoiceMode == nil || st.VoiceMode.TTSProvider != providerOpenAI {
		t.Fatalf("status = %+v", st)
	}
}

func TestServiceStreamsSegmentsToOpenAICompatibleEndpoint(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	var gotLang, gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		gotLang, gotModel = r.FormValue("language"), r.FormValue("model")
		f, _, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		wav, _ := io.ReadAll(f)
		if _, rate, err := DecodeWAVPCM16(wav); err != nil || rate != 16000 {
			http.Error(w, "bad wav", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"text":" hello world "}`))
	}))
	defer srv.Close()

	cfg := protocol.SpeechConfig{STTEndpoint: srv.URL, Language: "fr"}
	s := NewService(func() protocol.SpeechConfig { return cfg })
	s.dictation.SilenceCommit = 0
	log := newEventLog()
	resp, err := s.StartDictation("o", protocol.DictationStartRequest{DictationID: "svc"}, log.emit)
	if err != nil || resp.Provider != providerOpenAI {
		t.Fatalf("start = %+v, %v", resp, err)
	}
	s.Dictation().Chunk(chunkMsg("svc", 0, tone(3200, 0.5)))
	if _, err := s.Dictation().Finish(protocol.DictationFinishRequest{DictationID: "svc", FinalSeq: 0}); err != nil {
		t.Fatal(err)
	}
	if ev := log.waitKind(t, protocol.DictationEventFinal); ev.Text != "hello world" {
		t.Fatalf("final = %q", ev.Text)
	}
	if gotLang != "fr" || gotModel != defaultSTTModel {
		t.Fatalf("language=%q model=%q", gotLang, gotModel)
	}

	// One-shot transcription honours the per-request site and language.
	wav := encodeWAV16(tone(1600, 0.5), 16000)
	out, err := s.Transcribe(context.Background(), protocol.SpeechTranscribeRequest{AudioBase64: base64.StdEncoding.EncodeToString(wav), Language: "es"})
	if err != nil || out.Text != "hello world" || gotLang != "es" {
		t.Fatalf("transcribe = %+v, %v, lang=%q", out, err, gotLang)
	}
}

func TestServiceLocalModelsRequireHome(t *testing.T) {
	s := NewService(func() protocol.SpeechConfig { return protocol.SpeechConfig{} })
	if _, err := s.ListLocalModels(); err == nil {
		t.Fatal("expected error without home dir")
	}
	s.WithHomeDir(t.TempDir())
	list, err := s.ListLocalModels()
	if err != nil || len(list) != len(defaultLocalModelCatalog) {
		t.Fatalf("list = %d, %v", len(list), err)
	}
	if !strings.HasSuffix(s.Status().LocalModelsDir, filepath.Join("models", "local-speech")) {
		t.Fatalf("models dir = %q", s.Status().LocalModelsDir)
	}
}

func TestWhisperCLIStreamingNeedsBinary(t *testing.T) {
	plan := sttPlan{Enabled: true, Provider: providerWhisperCLI}
	if plan.Streaming() {
		t.Fatal("whisper-cli without a binary must not advertise streaming")
	}
	if _, err := (&Service{}).transcribeAudio(context.Background(), plan, []byte("RIFF"), "audio/wav"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("err = %v", err)
	}
	plan.Binary = "/usr/local/bin/whisper-cli"
	if !plan.Streaming() {
		t.Fatal("whisper-cli with a binary should stream")
	}
}
