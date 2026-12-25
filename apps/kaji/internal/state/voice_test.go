package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestVoiceTurnEndedLeavesWaitingPhase(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	s := &AppState{
		Speech:              newSpeechState(cx),
		SelectedSessionID:   core.NewSignal(cx, "selected"),
		VoiceRecording:      core.NewSignal(cx, true),
		VoiceLiveTranscript: core.NewSignal(cx, ""),
	}
	s.Speech.voiceSessionID = "voice"

	s.Speech.Phase.Set(VoicePhaseWaiting)
	s.voiceTurnEnded(protocol.SessionStreamEvent{SessionID: "other", Type: protocol.StreamTurnCompleted})
	if got := s.Speech.Phase.GetUntracked(); got != VoicePhaseWaiting {
		t.Fatalf("unrelated session changed phase to %q", got)
	}
	s.voiceTurnEnded(protocol.SessionStreamEvent{SessionID: "voice", Type: protocol.StreamTurnStarted})
	if got := s.Speech.Phase.GetUntracked(); got != VoicePhaseWaiting {
		t.Fatalf("turn start changed phase to %q", got)
	}
	s.voiceTurnEnded(protocol.SessionStreamEvent{SessionID: "voice", Type: protocol.StreamTurnCompleted})
	if got := s.Speech.Phase.GetUntracked(); got != VoicePhaseListening {
		t.Fatalf("phase after voice session turn = %q, want listening", got)
	}

	s.VoiceRecording.Set(false)
	s.Speech.Phase.Set(VoicePhaseWaiting)
	s.voiceTurnEnded(protocol.SessionStreamEvent{SessionID: "selected", Type: protocol.StreamTurnFailed})
	if got := s.Speech.Phase.GetUntracked(); got != VoicePhaseIdle {
		t.Fatalf("phase after failed turn = %q, want idle", got)
	}
}
