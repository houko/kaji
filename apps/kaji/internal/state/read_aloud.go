package state

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// speechTimeout bounds the making of one part of a text.
	speechTimeout = time.Minute
	// speechAhead is how many parts are made before they are needed, so that one follows the other without a pause.
	speechAhead = 2
	// spokenElse is what is read when it is no message, as the test of the voice.
	spokenElse = "voice"
)

// hostSpeechProvider is the voice service that the user set up on the host.
const hostSpeechProvider = "openai"

// SpokenKey names the message itemID of session sessionID in ReadingAloud.
func SpokenKey(sessionID, itemID string) string { return sessionID + "\x00" + itemID }

// ToggleReadAloud reads the message key, whose Markdown is text, or stops when it is being read.
func (s *AppState) ToggleReadAloud(key, text string) {
	if s.ReadingAloud.GetUntracked() == key {
		s.StopAudioPlayback()
		return
	}
	s.readAloud(key, text)
}

// SpeakText reads the Markdown text aloud in place of what is being read.
func (s *AppState) SpeakText(text string) { s.readAloud(spokenElse, text) }

// readAloud speaks text on the device the app runs on, part by part: in the voice of the service the user set up on the host, or else in the device's own voice, which keeps the text on the device.
func (s *AppState) readAloud(key, text string) {
	s.StopAudioPlayback()
	parts := chatview.Spoken(text)
	if len(parts) == 0 {
		s.NotifyInfo(locales.ReadAloudNothing(s.Scope))
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.stopReading = cancel
	s.mu.Unlock()
	s.ReadingAloud.Set(key)
	s.VoiceSpeaking.Set(true)
	cl := s.Client()
	switch {
	case cl != nil && s.SpeechStatus.GetUntracked().TTSProvider == hostSpeechProvider:
		s.playParts(ctx, hostSpeech(ctx, cl, parts))
	case core.Untracked(s.Scope, s.Scope.Env().CanSpeak):
		s.sayParts(ctx, parts, chatview.SpokenLanguage(text))
	case cl != nil:
		// This device has no voice, so the host makes the sound, as it can.
		s.playParts(ctx, hostSpeech(ctx, cl, []string{strings.Join(parts, " ")}))
	default:
		s.endReading(ctx, core.SpeakUnavailable)
	}
}

// watchReading stops the voice once the conversation it reads from is left, as the button that stops it is gone then.
func (s *AppState) watchReading(cx *core.Scope) {
	cx.Effect(func() {
		if sessionID, _, ok := strings.Cut(s.ReadingAloud.Get(), "\x00"); ok && !s.conversationOpen(sessionID) {
			cx.Untrack(s.StopAudioPlayback)
		}
	})
}

// conversationOpen reports whether the conversation of session id is on screen or behind a tool of its workspace (tracked).
func (s *AppState) conversationOpen(id string) bool {
	if a := s.Session(id); a == nil || a.Archived {
		return false
	}
	if s.CompactLayout.Get() {
		return s.SelectedSessionID.Get() == id && slices.ContainsFunc(s.Shell.PhoneRoutes(), PhoneRoute.ofWorkspace)
	}
	return s.ActiveNav.Get() == NavWorkspace && (s.SelectedSessionID.Get() == id || s.SessionSplitVisible() && s.SplitSessionID.Get() == id)
}

// endReading is called once the reading ctx belongs to has ended by itself. It does nothing after another began or it was stopped.
func (s *AppState) endReading(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	s.StopAudioPlayback()
	switch {
	case errors.Is(err, core.SpeakLanguageUnavailable):
		s.NotifyError(locales.ReadAloudNoVoice(s.Scope))
	case err != nil:
		s.NotifyError(locales.VoicePlaybackFailed(s.Scope, err.Error()))
	}
}

// sayParts speaks parts in the device's own voice.
func (s *AppState) sayParts(ctx context.Context, parts []string, language string) {
	if ctx.Err() != nil {
		return
	}
	if len(parts) == 0 {
		s.endReading(ctx, nil)
		return
	}
	said := func(stopped bool, err error) {
		switch {
		case err != nil:
			s.endReading(ctx, err)
		case stopped:
			// Something else speaks now.
			s.endReading(ctx, nil)
		default:
			s.sayParts(ctx, parts[1:], language)
		}
	}
	// The app's own scope speaks: the button that was pressed goes away, and would take the voice with it.
	s.Scope.Run(func() {
		if err := s.Scope.Speak(parts[0], core.Voice{Lang: language}, said); err != nil {
			s.endReading(ctx, err)
		}
	})
}

// spokenPart is one part of a text as sound, or why there is none.
type spokenPart struct {
	wav []byte
	err error
}

// hostSpeech has the host make the sound of parts, a few ahead of what is taken.
func hostSpeech(ctx context.Context, cl *client.Client, parts []string) <-chan spokenPart {
	out := make(chan spokenPart, speechAhead)
	go func() {
		defer close(out)
		for _, text := range parts {
			part := makeSpeech(ctx, cl, text)
			select {
			case out <- part:
			case <-ctx.Done():
				return
			}
			if part.err != nil {
				return
			}
		}
	}()
	return out
}

func makeSpeech(ctx context.Context, cl *client.Client, text string) spokenPart {
	ctx, cancel := context.WithTimeout(ctx, speechTimeout)
	defer cancel()
	res, err := cl.SpeechSynthesize(ctx, protocol.SpeechSynthesizeRequest{Text: text})
	if err != nil {
		return spokenPart{err: err}
	}
	// A host that speaks itself sends nothing to play.
	wav, err := base64.StdEncoding.DecodeString(res.AudioBase64)
	if err != nil {
		err = errors.New("the voice service sent no audio")
	}
	return spokenPart{wav: wav, err: err}
}

// playParts plays parts one after another.
func (s *AppState) playParts(ctx context.Context, parts <-chan spokenPart) {
	go func() {
		part, more := <-parts
		s.Scope.Post(func() {
			switch {
			case ctx.Err() != nil:
			case !more || part.err != nil:
				s.endReading(ctx, part.err)
			case len(part.wav) == 0:
				s.playParts(ctx, parts)
			default:
				if err := s.playWAV(part.wav, func() { s.playParts(ctx, parts) }); err != nil {
					s.endReading(ctx, err)
				}
			}
		})
	}()
}
