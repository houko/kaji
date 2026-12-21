//go:build ((darwin && !ios) || (linux && !android) || windows) && (amd64 || arm64)

package state

import (
	"context"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-voice/voice"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const LocalVoiceSupported = true

// Keep the controller on the app scope, independent of which microphone button started it.
func (s *AppState) initLocalVoice(cx *core.Scope) {
	cx.Effect(func() {
		if s.DictationEngine.Get() != DictationLocal {
			return
		}
		in := voice.New(cx, voice.Options{})
		parent := cx.Context()
		var run *localDictation
		starting := false
		reset := func() {
			run.cancel()
			run = nil
			s.Speech.stopLocal = nil
			s.VoiceRecording.Set(false)
			s.VoiceLevel.Set(0)
			s.Speech.LocalStatus.Set("")
			s.finishUtteranceUI()
		}
		abort := func() {
			if run == nil {
				return
			}
			in.Cancel()
			run.rollback(s)
			reset()
		}
		stop := func(commit bool) {
			if !commit {
				abort()
			} else if in.State().GetUntracked() == voice.StateListening {
				in.Stop()
			} else if s.Speech.Phase.GetUntracked() != VoicePhaseTranscribing {
				abort()
			}
		}
		s.Speech.startLocal = func() {
			if starting {
				return
			}
			if s.VoiceMuted.GetUntracked() {
				s.NotifyInfo(locales.VoiceStateMuted(cx))
				return
			}
			ctx, cancel := context.WithCancel(parent)
			draft := s.ComposerDraft.GetUntracked()
			r := &localDictation{cancel: cancel, base: draft, preview: draft, voiceMode: s.VoiceModeEnabled.GetUntracked(), target: s.Chat.ActiveDraftKey()}
			run = r
			starting = true
			s.Speech.stopLocal = stop
			in.Clear()
			s.Speech.LocalStatus.Set(locales.VoiceLocalPreparing(cx))
			s.Speech.Phase.Set(VoicePhasePreparing)
			s.VoiceRecording.Set(true)
			// Never open the microphone after a potentially long first-time download.
			installed := in.ModelReady().GetUntracked()
			if !installed {
				s.NotifyInfo(locales.VoiceLocalDetail(cx))
			}
			go func() {
				err := in.Prepare(ctx)
				if err == nil && installed && ctx.Err() == nil {
					err = in.Start()
					if ctx.Err() != nil {
						in.Cancel()
					}
				}
				cx.Post(func() {
					starting = false
					if run != r {
						return
					}
					if err != nil {
						abort()
						s.NotifyError(err.Error())
					} else if !installed {
						reset()
						s.NotifyInfo(locales.VoiceLocalReady(cx))
					}
				})
			}()
		}
		cx.Cleanup(func() {
			abort()
			s.Speech.startLocal = nil
		})
		cx.Effect(func() {
			st := in.State().Get()
			text := in.Text().Get()
			level := in.Level().Get().RMS
			progress := in.DownloadProgress().Get()
			if !s.VoiceRecording.Get() || run == nil {
				return
			}
			if !run.current(s) {
				abort()
				return
			}
			switch st {
			case voice.StatePreparing:
				if progress.Total > 0 && progress.Stage == "downloading" {
					s.Speech.LocalStatus.Set(locales.VoiceModelDownloading(cx, strconv.FormatInt(progress.Downloaded*100/progress.Total, 10)))
				} else {
					s.Speech.LocalStatus.Set(locales.VoiceLocalPreparing(cx))
				}
			case voice.StateListening:
				run.partial(s, text, level)
			case voice.StateFinalizing:
				s.Speech.Phase.Set(VoicePhaseTranscribing)
				s.VoiceLevel.Set(0)
			case voice.StateIdle:
				if run.started {
					r := run
					reset()
					r.commit(s, text)
				}
			case voice.StateError:
				if run.started {
					abort()
					if err := in.Error().GetUntracked(); err != nil {
						s.NotifyError(err.Error())
					}
				}
			}
		})
	})
}

type localDictation struct {
	cancel             context.CancelFunc
	base, preview      string
	target             string
	voiceMode, started bool
}

// Only overwrite the preview this recording still owns. A user edit, send or conversation switch takes precedence.
func (r *localDictation) current(s *AppState) bool {
	return !s.VoiceMuted.Get() && s.Chat.draftKey() == r.target && s.ComposerDraft.Get() == r.preview
}

func (r *localDictation) rollback(s *AppState) {
	draft := s.Chat.Draft(r.target)
	if draft.Text != r.preview || r.preview == r.base {
		return
	}
	if text, _ := s.Chat.live(r.target); text != nil {
		text.Set(r.base)
	} else {
		draft.Text = r.base
		s.Chat.put(r.target, draft)
	}
}

func (r *localDictation) partial(s *AppState, text string, level float32) {
	r.started = true
	s.Speech.LocalStatus.Set("")
	s.Speech.Phase.Set(VoicePhaseListening)
	s.VoiceLevel.Set(level)
	s.VoiceLiveTranscript.Set(text)
	if !r.voiceMode {
		r.preview = r.base
		if text != "" {
			r.preview = strings.TrimSpace(r.base + " " + text)
		}
		s.ComposerDraft.Set(r.preview)
	}
}

func (r *localDictation) commit(s *AppState, text string) {
	if strings.TrimSpace(text) == "" {
		r.rollback(s)
		return
	}
	s.deliverTranscript(r.base, text, r.voiceMode)
}
