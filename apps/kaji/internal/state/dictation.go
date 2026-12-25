package state

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
)

// dictationDraft is the composer draft one recording writes into. The user may go on editing it meanwhile: their version wins, and what is recognized after that goes behind it.
type dictationDraft struct {
	app     *AppState
	key     string // the composer the recording began in
	epoch   int    // SpeechState.epoch when it began
	voice   bool   // whether it began in voice mode, which sends what it hears
	prefix  string // what stands in front of the recognized words
	skip    string // the recognized words the prefix already has, as the user left them
	heard   string // all the words written so far
	written string // the draft as it was last read or written here
}

func (s *AppState) newDictationDraft() *dictationDraft {
	draft := s.ComposerDraft.GetUntracked()
	return &dictationDraft{app: s, key: s.Chat.ActiveDraftKey(), epoch: s.Speech.epoch, voice: s.VoiceModeEnabled.GetUntracked(), prefix: draft, written: draft}
}

// live reports whether the recording may still write: its composer is on screen, and dictation into it has not ended since (tracked). Sending does not end a voice conversation.
func (d *dictationDraft) live() bool {
	return (d.voice || d.epoch == d.app.Speech.epoch) && d.app.Chat.draftKey() == d.key
}

// write puts text, all that was recognized so far, into the draft and returns the part of it that stands behind the user's own version.
func (d *dictationDraft) write(text string) string {
	if cur := d.app.ComposerDraft.GetUntracked(); cur != d.written {
		d.prefix, d.skip = cur, d.heard
	}
	d.heard = strings.TrimSpace(text)
	added := afterHeard(d.heard, d.skip)
	d.written = joinDictated(d.prefix, added)
	d.app.ComposerDraft.Set(d.written)
	return added
}

// undo takes the recognized words out of the draft again, unless the user has changed it since.
func (d *dictationDraft) undo() {
	if d.live() && d.app.ComposerDraft.GetUntracked() == d.written {
		d.written = d.prefix
		d.app.ComposerDraft.Set(d.prefix)
	}
}

// EndDictation turns the microphone off and drops what is still being recognized, leaving the draft as it is. A voice conversation goes on.
func (s *AppState) EndDictation() {
	if !s.VoiceModeEnabled.GetUntracked() {
		s.cancelRecording()
	}
}

func (s *AppState) cancelRecording() {
	s.Speech.epoch++
	if s.Speech.stopLocal != nil {
		s.Speech.stopLocal(false)
		return
	}
	s.mu.Lock()
	sess, mic := s.speechSession, s.micStream
	s.speechSession, s.micStream, s.micSamples = nil, nil, nil
	s.mu.Unlock()
	if sess != nil {
		sess.Abort()
	}
	if mic != nil {
		mic.Stop()
	}
	s.endUtterance(false)
	if s.VoiceRecording.GetUntracked() || s.Speech.Phase.GetUntracked() == VoicePhaseTranscribing {
		s.VoiceRecording.Set(false)
		s.VoiceLevel.Set(0)
		s.finishUtteranceUI()
	}
}

// watchDictation ends a recording once another composer is on screen. A hands-free conversation only drops the utterance under way, as its first message moves it from the new session's composer to the session's own.
func (s *AppState) watchDictation(cx *core.Scope) {
	key := ""
	cx.Effect(func() {
		next := s.Chat.draftKey()
		cx.Untrack(func() {
			if key != "" && key != next {
				s.mu.Lock()
				handsFree := s.micStream != nil && s.VoiceModeEnabled.GetUntracked()
				s.mu.Unlock()
				if handsFree {
					s.endUtterance(false)
				} else {
					s.cancelRecording()
				}
			}
			key = next
		})
	})
}

// afterHeard returns what text says after the words of heard. An engine still rewrites and punctuates what it recognized before, so words are counted rather than compared.
func afterHeard(text, heard string) string {
	ends := wordEnds(text)
	n := len(wordEnds(heard))
	switch {
	case n == 0:
		return text
	case len(ends) <= n:
		return ""
	}
	return strings.TrimLeftFunc(text[ends[n-1]:], func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) })
}

// wordEnds returns where each word of text ends: a run of letters and digits, or a single character of a script written without spaces.
func wordEnds(text string) []int {
	var ends []int
	inWord := false
	for i, r := range text {
		word := unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
		if inWord && (!word || unspaced(r)) {
			ends = append(ends, i)
			inWord = false
		}
		switch {
		case word && unspaced(r):
			ends = append(ends, i+utf8.RuneLen(r))
		case word:
			inWord = true
		}
	}
	if inWord {
		ends = append(ends, len(text))
	}
	return ends
}

// joinDictated puts recognized words behind prefix, with a space between them unless one side is a space already or both are written without spaces.
func joinDictated(prefix, words string) string {
	if prefix == "" || words == "" {
		return prefix + words
	}
	last, _ := utf8.DecodeLastRuneInString(prefix)
	first, _ := utf8.DecodeRuneInString(words)
	if unicode.IsSpace(last) || unspaced(last) && (unspaced(first) || unicode.IsPunct(last)) || unicode.IsPunct(first) && (unspaced(first) || strings.ContainsRune(",.!?;:", first)) {
		return prefix + words
	}
	return prefix + " " + words
}

// unspaced reports whether r belongs to a script written without spaces between words, Chinese and Japanese with their punctuation and full-width forms.
func unspaced(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo) || r >= 0x3000 && r <= 0x30ff || r >= 0xff00 && r <= 0xffef
}
