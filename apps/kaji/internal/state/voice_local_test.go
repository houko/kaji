//go:build ((darwin && !ios) || (linux && !android) || windows) && (amd64 || arm64)

package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func localVoiceTestState(t *testing.T) (*AppState, *localDictation) {
	t.Helper()
	s := newComposerTestState(mapBackend{})
	cx := s.Scope
	t.Cleanup(cx.Dispose)
	s.Speech = newSpeechState(cx)
	s.VoiceRecording = core.NewSignal(cx, false)
	s.VoiceModeEnabled = core.NewSignal(cx, false)
	s.VoiceLiveTranscript = core.NewSignal(cx, "")
	s.VoiceLevel = core.NewSignal(cx, float32(0))
	s.VoiceMuted = core.NewSignal(cx, false)
	s.DictationEngine = core.NewPersisted(cx, "kaji.dictation-engine", DictationSystem, core.PersistOptions{})
	s.ComposerDraft.Set("draft")
	return s, &localDictation{target: s.Chat.ActiveDraftKey(), base: "draft", preview: "draft"}
}

func TestVoiceLocalSelection(t *testing.T) {
	s, _ := localVoiceTestState(t)
	s.initLocalVoice(s.Scope)
	for _, engine := range []string{DictationSystem, DictationLocal, DictationServer, DictationLocal} {
		if err := s.DictationEngine.Set(engine); err != nil {
			t.Fatal(err)
		}
		if (s.Speech.startLocal != nil) != (engine == DictationLocal) || s.VoiceRecording.GetUntracked() {
			t.Fatalf("selecting %q registered the wrong handler or activated the mic", engine)
		}
	}
	s.VoiceMuted.Set(true)
	s.ToggleVoiceDictation(s.Scope)
	if s.VoiceRecording.GetUntracked() || s.Speech.stopLocal != nil {
		t.Fatal("started a muted recording")
	}
}

func TestVoiceLocalTranscript(t *testing.T) {
	s, r := localVoiceTestState(t)
	r.partial(s, "你好", 0.4)
	r.partial(s, "你好 Kaji", 0.2)
	if !r.current(s) || s.ComposerDraft.Get() != "draft 你好 Kaji" || s.VoiceLiveTranscript.Get() != "你好 Kaji" || s.VoiceLevel.Get() != 0.2 {
		t.Fatal("partial transcript did not replace the previous hypothesis")
	}
	r.commit(s, "你好 Kaji。")
	if s.ComposerDraft.Get() != "draft 你好 Kaji。" || s.VoiceLiveTranscript.Get() != "" || s.Speech.Phase.Get() != VoicePhaseIdle {
		t.Fatal("incorrect final transcript or phase")
	}
}

func TestVoiceLocalCancellation(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*AppState)
		want   string
	}{
		{"mute", func(s *AppState) { s.VoiceMuted.Set(true) }, "draft"},
		{"edit", func(s *AppState) { s.ComposerDraft.Set("manual") }, "manual"},
		{"send", func(s *AppState) { s.ComposerDraft.Set("") }, ""},
		{"agent", func(s *AppState) { s.SelectedAgentID.Set("other") }, ""},
		{"workspace", func(s *AppState) { s.SelectedWorkspaceID.Set("other") }, ""},
		{"host", func(s *AppState) { s.ActiveHostID.Set("other") }, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, r := localVoiceTestState(t)
			r.partial(s, "preview", 0.5)
			tt.change(s)
			if r.current(s) {
				t.Fatal("stale session still owns the draft")
			}
			r.rollback(s)
			if s.Chat.ActiveDraftKey() != r.target && s.Chat.Draft(r.target).Text != r.base {
				t.Fatal("the original conversation retained an interim preview")
			}
			if got := s.ComposerDraft.Get(); got != tt.want {
				t.Fatalf("draft = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestVoiceLocalEmptyResultAndVoiceMode(t *testing.T) {
	s, r := localVoiceTestState(t)
	r.partial(s, "transient", 0.1)
	r.commit(s, "")
	if s.ComposerDraft.Get() != "draft" {
		t.Fatal("empty result left a partial transcript")
	}
	r.voiceMode = true
	r.partial(s, "spoken", 0.3)
	if s.ComposerDraft.Get() != "draft" || s.VoiceLiveTranscript.Get() != "spoken" {
		t.Fatal("voice mode leaked interim text into the composer")
	}
}
