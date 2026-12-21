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
		SelectedAgentID:     core.NewSignal(cx, "selected"),
		VoiceRecording:      core.NewSignal(cx, true),
		VoiceLiveTranscript: core.NewSignal(cx, ""),
	}
	s.Speech.voiceAgentID = "voice"

	s.Speech.Phase.Set(VoicePhaseWaiting)
	s.voiceTurnEnded(protocol.AgentStreamEvent{AgentID: "other", Type: protocol.StreamTurnCompleted})
	if got := s.Speech.Phase.GetUntracked(); got != VoicePhaseWaiting {
		t.Fatalf("unrelated agent changed phase to %q", got)
	}
	s.voiceTurnEnded(protocol.AgentStreamEvent{AgentID: "voice", Type: protocol.StreamTurnStarted})
	if got := s.Speech.Phase.GetUntracked(); got != VoicePhaseWaiting {
		t.Fatalf("turn start changed phase to %q", got)
	}
	s.voiceTurnEnded(protocol.AgentStreamEvent{AgentID: "voice", Type: protocol.StreamTurnCompleted})
	if got := s.Speech.Phase.GetUntracked(); got != VoicePhaseListening {
		t.Fatalf("phase after voice agent turn = %q, want listening", got)
	}

	s.VoiceRecording.Set(false)
	s.Speech.Phase.Set(VoicePhaseWaiting)
	s.voiceTurnEnded(protocol.AgentStreamEvent{AgentID: "selected", Type: protocol.StreamTurnFailed})
	if got := s.Speech.Phase.GetUntracked(); got != VoicePhaseIdle {
		t.Fatalf("phase after failed turn = %q, want idle", got)
	}
}
