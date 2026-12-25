//go:build !js

package server_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStreamingDictationModelsAndVoiceSession(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	var calls int
	var callsMu sync.Mutex
	stt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsMu.Lock()
		calls++
		callsMu.Unlock()
		_, _ = w.Write([]byte(`{"text":"open the settings"}`))
	}))
	defer stt.Close()

	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer cl.Close()

	// Without a server STT engine, streaming dictation is refused so clients fall back to native dictation.
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Speech.Dictation = &protocol.SpeechFeatureConfig{STT: protocol.SpeechEngineConfig{Provider: "native"}}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.StartDictationStream(ctx, client.DictationStreamOptions{}); err == nil {
		t.Fatal("expected start to fail without server STT")
	}

	cfg.Speech.Dictation = &protocol.SpeechFeatureConfig{STT: protocol.SpeechEngineConfig{Provider: "openai", BaseURL: stt.URL, Language: "en"}}
	cfg.Speech.VoiceMode = &protocol.SpeechFeatureConfig{LLM: &protocol.VoiceLLMConfig{Provider: "demo"}}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	st, err := cl.SpeechStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Dictation == nil || !st.Dictation.Streaming || st.Dictation.Language != "en" || st.LocalModelsDir == "" {
		t.Fatalf("speech status = %+v", st)
	}

	// Stream 0.6 s of 48 kHz audio in 0.1 s chunks; the daemon resamples and transcribes it.
	var partials []string
	var partialMu sync.Mutex
	ds, err := cl.StartDictationStream(ctx, client.DictationStreamOptions{
		Format: "audio/pcm;rate=48000;bits=16",
		OnPartial: func(text string) {
			partialMu.Lock()
			partials = append(partials, text)
			partialMu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for c := 0; c < 6; c++ {
		chunk := make([]int16, 4800)
		for i := range chunk {
			chunk[i] = int16(12000 * math.Sin(2*math.Pi*300*float64(c*4800+i)/48000))
		}
		if err := ds.Send(ctx, chunk); err != nil {
			t.Fatal(err)
		}
	}
	text, err := ds.Finish(ctx)
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	if text != "open the settings" {
		t.Fatalf("final text = %q", text)
	}
	if ds.AckSeq() != 5 {
		t.Fatalf("ackSeq = %d, want 5", ds.AckSeq())
	}
	partialMu.Lock()
	if len(partials) == 0 || partials[len(partials)-1] != "open the settings" {
		t.Fatalf("partials = %v", partials)
	}
	partialMu.Unlock()
	callsMu.Lock()
	if calls != 1 {
		t.Fatalf("stt calls = %d, want 1", calls)
	}
	callsMu.Unlock()

	// Local model catalog over the wire.
	models, err := cl.ListLocalSpeechModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) == 0 || models[0].Status != "not_installed" {
		t.Fatalf("models = %+v", models)
	}
	if err := cl.DeleteLocalSpeechModel(ctx, "missing-model"); err == nil {
		t.Fatal("expected unknown model error")
	}

	// Voice session is created once per cwd and reused.
	cwd := t.TempDir()
	ag, err := cl.EnsureVoiceSession(ctx, protocol.VoiceSessionEnsureRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	if ag.Provider != "demo" || ag.Labels[protocol.VoiceSessionLabel] != "orchestrator" {
		t.Fatalf("voice session = %+v", ag)
	}
	again, err := cl.EnsureVoiceSession(ctx, protocol.VoiceSessionEnsureRequest{Cwd: cwd})
	if err != nil || again.ID != ag.ID {
		t.Fatalf("second ensure = %+v, %v", again, err)
	}
	if _, err := cl.EnsureVoiceSession(ctx, protocol.VoiceSessionEnsureRequest{}); err == nil {
		t.Fatal("expected error without cwd")
	}
}
