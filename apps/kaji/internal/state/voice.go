package state

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	DictationSystem = "system"
	DictationServer = "server"
	DictationLocal  = "x-asr"
)

// Speaking is derived from VoiceSpeaking.
const (
	VoicePhasePreparing    = "preparing"
	VoicePhaseIdle         = "idle"
	VoicePhaseListening    = "listening"
	VoicePhaseTranscribing = "transcribing"
	VoicePhaseWaiting      = "waiting"
)

// dictationChunkSamples batches microphone callbacks into ~100 ms chunks before they go over the wire.
const dictationChunkSamples = 1600

// SpeechState holds client-side streaming dictation, voice-mode routing, and the local model list.
type SpeechState struct {
	Phase       *core.Signal[string]
	UseSession  *core.Signal[bool]
	LocalModels *core.Signal[[]protocol.LocalSpeechModel]
	LocalStatus *core.Signal[string]
	startLocal  func()
	stopLocal   func(commit bool)

	mu             sync.Mutex
	utterance      *utteranceStream
	epoch          int // counts the ends of dictation, so that what a recording hears later is dropped (UI goroutine)
	voiceSessionID string
	polling        bool
}

func newSpeechState(cx *core.Scope) *SpeechState {
	return &SpeechState{
		Phase:       core.NewSignal(cx, VoicePhaseIdle),
		LocalStatus: core.NewSignal(cx, ""),
		UseSession:  core.NewSignal(cx, false),
		LocalModels: core.NewSignalFunc(cx, []protocol.LocalSpeechModel(nil), nil),
	}
}

// CancelLocalDictation discards an unfinished recording when its voice overlay closes.
func (sp *SpeechState) CancelLocalDictation() {
	if sp.stopLocal != nil {
		sp.stopLocal(false)
	}
}

// VoiceSessionID returns the hidden voice-mode orchestration session, if one is known.
func (sp *SpeechState) VoiceSessionID() string {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.voiceSessionID
}

// trackVoiceSession records the voice-mode orchestration session and reports whether a snapshot belongs to it, so session lists can hide it.
func (s *AppState) trackVoiceSession(a protocol.SessionSnapshot) bool {
	if a.Labels[protocol.VoiceSessionLabel] == "" {
		return false
	}
	if !a.Archived {
		s.Speech.mu.Lock()
		if s.Speech.voiceSessionID == "" {
			s.Speech.voiceSessionID = a.ID
		}
		s.Speech.mu.Unlock()
	}
	return true
}

// utteranceStream feeds microphone audio for one utterance into a daemon dictation stream. If the daemon cannot stream, it falls back to a one-shot upload of the captured audio when the utterance ends.
type utteranceStream struct {
	chunks chan []int16
	finish chan struct{}
	cancel chan struct{}
	once   sync.Once
	draft  *dictationDraft // where the transcript goes (UI goroutine)

	mu      sync.Mutex
	samples []int16
}

func (u *utteranceStream) push(chunk []int16) {
	u.mu.Lock()
	// Keep at most ~60 s of 16 kHz audio for the one-shot fallback.
	if len(u.samples) < 16000*60 {
		u.samples = append(u.samples, chunk...)
	}
	u.mu.Unlock()
	select {
	case u.chunks <- append([]int16(nil), chunk...):
	default:
		// The sender fell behind; the fallback buffer still has the audio but the live stream will miss it.
	}
}

func (u *utteranceStream) sampleCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.samples)
}

func (u *utteranceStream) end(finish bool) {
	u.once.Do(func() {
		if finish {
			close(u.finish)
		} else {
			close(u.cancel)
		}
	})
}

// streamingSite returns the speech site for the current mode and whether the daemon can stream it.
func (s *AppState) streamingSite() (string, bool) {
	site := protocol.SpeechSiteDictation
	if s.VoiceModeEnabled.GetUntracked() {
		site = protocol.SpeechSiteVoiceMode
	}
	st := s.SpeechStatus.GetUntracked()
	ss := st.Dictation
	if site == protocol.SpeechSiteVoiceMode {
		ss = st.VoiceMode
	}
	if ss == nil {
		// Older daemons without per-site status: stream whenever a server STT engine exists.
		return site, st.STTProvider == "openai" || st.STTProvider == "whisper-cli"
	}
	return site, ss.Streaming
}

// beginUtterance starts streaming a new utterance; partial transcripts update the live transcript (and, outside voice mode, the composer draft).
func (s *AppState) beginUtterance() *utteranceStream {
	u := &utteranceStream{
		chunks: make(chan []int16, 512),
		finish: make(chan struct{}),
		cancel: make(chan struct{}),
	}
	cl := s.Client()
	site, streaming := s.streamingSite()
	// The microphone's goroutine starts utterances.
	s.Scope.Post(func() { u.draft = s.newDictationDraft() })
	go s.runUtterance(u, cl, site, streaming)
	return u
}

func (s *AppState) runUtterance(u *utteranceStream, cl *client.Client, site string, streaming bool) {
	var ds *client.DictationStream
	if cl != nil && streaming {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		var err error
		ds, err = cl.StartDictationStream(ctx, client.DictationStreamOptions{
			Site: site,
			OnPartial: func(text string) {
				s.Scope.Post(func() { s.partialTranscript(u.draft, text) })
			},
		})
		cancel()
		if err != nil {
			ds = nil
		}
	}

	var batch []int16
	flush := func() {
		if ds != nil && len(batch) > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := ds.Send(ctx, batch); err != nil {
				ds.Cancel()
				ds = nil
			}
			cancel()
		}
		batch = batch[:0]
	}
	for {
		select {
		case chunk := <-u.chunks:
			batch = append(batch, chunk...)
			if len(batch) >= dictationChunkSamples {
				flush()
			}
		case <-u.cancel:
			if ds != nil {
				ds.Cancel()
			}
			return
		case <-u.finish:
			for drained := false; !drained; {
				select {
				case chunk := <-u.chunks:
					batch = append(batch, chunk...)
				default:
					drained = true
				}
			}
			flush()
			if ds == nil {
				u.mu.Lock()
				captured := u.samples
				u.mu.Unlock()
				s.Scope.Post(func() { s.submitCapturedAudio(u.draft, captured) })
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			text, err := ds.Finish(ctx)
			cancel()
			s.Scope.Post(func() {
				s.finishTranscript(u.draft, text, err)
			})
			return
		}
	}
}

// finishUtteranceUI resets the transcript and phase after an utterance resolves.
func (s *AppState) finishUtteranceUI() {
	s.VoiceLiveTranscript.Set("")
	if s.VoiceRecording.GetUntracked() {
		s.Speech.Phase.Set(VoicePhaseListening)
	} else {
		s.Speech.Phase.Set(VoicePhaseIdle)
	}
}

// partialTranscript shows what a recording has heard so far, outside voice mode in the composer as well.
func (s *AppState) partialTranscript(draft *dictationDraft, text string) {
	if !draft.live() {
		return
	}
	s.VoiceLiveTranscript.Set(text)
	if !draft.voice {
		draft.write(text)
	}
}

// finishTranscript takes the daemon's answer to a finished utterance.
func (s *AppState) finishTranscript(draft *dictationDraft, text string, err error) {
	if err != nil {
		if draft.live() {
			s.NotifyError(err.Error())
		}
		s.finishUtteranceUI()
		return
	}
	s.deliverTranscript(draft, text)
}

// deliverTranscript writes a final transcript into the composer, or in voice mode submits it to the selected session or the voice assistant session.
func (s *AppState) deliverTranscript(draft *dictationDraft, text string) {
	text = strings.TrimSpace(text)
	if text == "" || !draft.live() {
		s.finishUtteranceUI()
		return
	}
	s.VoiceLiveTranscript.Set("")
	if !draft.voice || !s.VoiceModeEnabled.GetUntracked() {
		draft.write(text)
		s.finishUtteranceUI()
		return
	}
	s.Speech.Phase.Set(VoicePhaseWaiting)
	if s.Speech.UseSession.GetUntracked() {
		s.SendVoiceUtterance(text)
		return
	}
	draft.write(text)
	s.SendPrompt(s.ComposerDraft.GetUntracked())
}

// voiceTurnEnded leaves the waiting phase once the session a voice utterance went to finishes, fails, or is canceled.
func (s *AppState) voiceTurnEnded(ev protocol.SessionStreamEvent) {
	switch ev.Type {
	case protocol.StreamTurnCompleted, protocol.StreamTurnFailed, protocol.StreamTurnCanceled:
	default:
		return
	}
	if s.Speech.Phase.GetUntracked() != VoicePhaseWaiting {
		return
	}
	if ev.SessionID != s.SelectedSessionID.GetUntracked() && ev.SessionID != s.Speech.VoiceSessionID() {
		return
	}
	s.finishUtteranceUI()
}

// wrapSpokenInput marks a voice-mode message as transcribed speech (Paseo voice-config.ts wrapSpokenInput).
func wrapSpokenInput(text string) string {
	return "<spoken-input>\n" + text + "\n</spoken-input>\n<instruction>This message was spoken by the user. Reply in concise plain language because your reply is read aloud.</instruction>"
}

// SendVoiceUtterance routes a voice-mode utterance to the workspace's hidden voice assistant session, creating it on first use.
func (s *AppState) SendVoiceUtterance(text string) {
	cl := s.Client()
	ws := s.SelectedWorkspace()
	if cl == nil || ws == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		s.finishUtteranceUI()
		return
	}
	req := protocol.VoiceSessionEnsureRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ag, err := cl.EnsureVoiceSession(ctx, req)
		if err == nil {
			s.Speech.mu.Lock()
			s.Speech.voiceSessionID = ag.ID
			s.Speech.mu.Unlock()
			_, err = cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: wrapSpokenInput(text), Queue: true})
		}
		if err != nil {
			s.Scope.Post(func() {
				s.NotifyError(err.Error())
				s.finishUtteranceUI()
			})
		}
	}()
}

// currentUtterance returns the live utterance, starting one when create is set.
func (s *AppState) currentUtterance(create bool) *utteranceStream {
	s.Speech.mu.Lock()
	defer s.Speech.mu.Unlock()
	if s.Speech.utterance == nil && create {
		s.Speech.utterance = s.beginUtterance()
	}
	return s.Speech.utterance
}

// endUtterance finishes (or cancels) the live utterance and detaches it.
func (s *AppState) endUtterance(finish bool) bool {
	s.Speech.mu.Lock()
	u := s.Speech.utterance
	s.Speech.utterance = nil
	s.Speech.mu.Unlock()
	if u == nil {
		return false
	}
	u.end(finish)
	return true
}

// RefreshLocalSpeechModels loads the daemon's local model catalog and keeps polling while a download runs.
func (s *AppState) RefreshLocalSpeechModels() {
	cl := s.Client()
	if cl == nil {
		return
	}
	s.Speech.mu.Lock()
	if s.Speech.polling {
		s.Speech.mu.Unlock()
		return
	}
	s.Speech.polling = true
	s.Speech.mu.Unlock()
	go func() {
		defer func() {
			s.Speech.mu.Lock()
			s.Speech.polling = false
			s.Speech.mu.Unlock()
		}()
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			list, err := cl.ListLocalSpeechModels(ctx)
			cancel()
			if err != nil {
				return
			}
			s.Scope.Post(func() { s.Speech.LocalModels.Set(list) })
			downloading := false
			for _, m := range list {
				if m.Status == "downloading" {
					downloading = true
				}
			}
			if !downloading {
				return
			}
			time.Sleep(time.Second)
		}
	}()
}

// DownloadLocalSpeechModel starts a model download on the daemon and tracks its progress.
func (s *AppState) DownloadLocalSpeechModel(id string) {
	s.localModelAction(id, func(ctx context.Context, cl *client.Client) error { return cl.DownloadLocalSpeechModel(ctx, id) })
}

// DeleteLocalSpeechModel removes a downloaded model from the daemon.
func (s *AppState) DeleteLocalSpeechModel(id string) {
	s.localModelAction(id, func(ctx context.Context, cl *client.Client) error { return cl.DeleteLocalSpeechModel(ctx, id) })
}

func (s *AppState) localModelAction(id string, fn func(context.Context, *client.Client) error) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := fn(ctx, cl)
		cancel()
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(fmt.Sprintf("%s: %v", id, err))
			}
			s.RefreshLocalSpeechModels()
			s.RefreshTunnelsAndHub()
		})
	}()
}
