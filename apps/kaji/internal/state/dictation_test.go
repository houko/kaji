//go:build ((darwin && !ios) || (linux && !android) || windows) && (amd64 || arm64)

package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// startDictationApp starts an app without a daemon, so that what is sent waits in the outbox, with session "mine" on screen and a draft in its composer.
func startDictationApp(t *testing.T) (*nsgotest.App, *AppState) {
	t.Helper()
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{Idiom: core.IdiomPhone, Speech: true}), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	s.ActiveHostID.Set("far")
	s.SelectedSessionID.Set("mine")
	app.Settle()
	s.ComposerDraft.Set("Draft")
	app.Settle()
	return app, s
}

// recording is one engine in the middle of a recording: hear reports what it recognized so far, and finish its last word on it. Both report nothing once the engine was turned off.
type recording struct{ hear, finish func(text string) }

var dictationEngines = []struct {
	name  string
	start func(app *nsgotest.App, s *AppState) recording
}{
	{DictationSystem, func(app *nsgotest.App, s *AppState) recording {
		s.ToggleVoiceDictation(s.Scope)
		app.Settle()
		hear := func(final bool) func(string) {
			return func(text string) {
				if app.Speech != nil {
					app.HearSpeech(text, final)
				}
			}
		}
		return recording{hear(false), hear(true)}
	}},
	{DictationServer, func(app *nsgotest.App, s *AppState) recording {
		s.VoiceRecording.Set(true)
		u := s.currentUtterance(true)
		app.Settle()
		// The daemon's answers may be on their way when the recording ends.
		return recording{func(text string) { s.partialTranscript(u.draft, text) }, func(text string) { s.finishTranscript(u.draft, text, nil) }}
	}},
	{DictationLocal, func(app *nsgotest.App, s *AppState) recording {
		s.VoiceRecording.Set(true)
		r := &localDictation{cancel: func() {}, draft: s.newDictationDraft()}
		return recording{func(text string) { r.partial(s, text, 0) }, func(text string) { r.commit(s, text) }}
	}},
}

func TestDictationKeepsToItsDraft(t *testing.T) {
	for _, engine := range dictationEngines {
		for _, tt := range []struct {
			name   string
			change func(s *AppState) // what the user does after "hello wor" was heard
			final  string            // the engine's last word, "hello world again" by default
			want   string            // the composer on screen at the end
			mine   string            // what session "mine" keeps, want by default
			ends   bool              // whether the change turns the microphone off
		}{
			{name: "listens", change: func(*AppState) {}, want: "Draft hello world again"},
			{name: "rewrites and punctuates", change: func(*AppState) {}, final: "Hello, world.", want: "Draft Hello, world."},
			{name: "text added", change: func(s *AppState) { s.ComposerDraft.Set("Draft hello wor, typed") }, want: "Draft hello wor, typed again"},
			{name: "recognized word changed", change: func(s *AppState) { s.ComposerDraft.Set("Draft hello there") }, final: "Hello, world. Again.", want: "Draft hello there Again."},
			{name: "everything deleted", change: func(s *AppState) { s.ComposerDraft.Set("") }, want: "again"},
			{name: "sent", change: func(s *AppState) { s.SendPrompt(s.ComposerDraft.GetUntracked()) }, want: "", ends: true},
			{name: "another session", change: func(s *AppState) { s.SelectedSessionID.Set("theirs") }, want: "Their draft", mine: "Draft hello wor", ends: true},
			{name: "composer closed", change: (*AppState).EndDictation, want: "Draft hello wor", ends: true},
		} {
			t.Run(engine.name+"/"+tt.name, func(t *testing.T) {
				app, s := startDictationApp(t)
				s.Chat.put(s.Chat.SessionDraftKey("theirs"), ComposerDraftEntry{Text: "Their draft"})
				r := engine.start(app, s)
				r.hear("hello wor")
				app.Settle()
				if got := s.ComposerDraft.GetUntracked(); got != "Draft hello wor" {
					t.Fatalf("while listening the draft is %q", got)
				}
				tt.change(s)
				app.Settle()
				if tt.ends && (s.VoiceRecording.GetUntracked() || app.Speech != nil || s.Speech.utterance != nil) {
					t.Fatal("the microphone is still on")
				}
				if !tt.ends {
					r.hear("hello world")
				}
				if tt.final == "" {
					tt.final = "hello world again"
				}
				r.finish(tt.final)
				app.Settle()
				if got := s.ComposerDraft.GetUntracked(); got != tt.want {
					t.Fatalf("the draft is %q, want %q", got, tt.want)
				}
				if tt.mine != "" {
					s.SelectedSessionID.Set("mine")
					app.Settle()
					if got := s.ComposerDraft.GetUntracked(); got != tt.mine {
						t.Fatalf("the draft it began in is %q, want %q", got, tt.mine)
					}
				}
			})
		}
	}
}

func TestVoiceModeSendsOnce(t *testing.T) {
	for _, engine := range dictationEngines {
		t.Run(engine.name, func(t *testing.T) {
			app, s := startDictationApp(t)
			s.VoiceModeEnabled.Set(true)
			r := engine.start(app, s)
			r.hear("run the")
			r.finish("Run the tests")
			app.Settle()
			// A recognizer that repeats its last word sends nothing more.
			if engine.name == DictationSystem {
				r.finish("Run the tests")
				app.Settle()
			}
			sent := core.Untracked(s.Scope, s.Outbox.Entries)
			if len(sent) != 1 || sent[0].Text != "Draft Run the tests" {
				t.Fatalf("sent %+v", sent)
			}
			if got := s.ComposerDraft.GetUntracked(); got != "" {
				t.Fatalf("the sent message is back in the composer: %q", got)
			}
		})
	}
}

func TestJoinDictated(t *testing.T) {
	for _, tt := range []struct{ prefix, words, want string }{
		{"", "hello", "hello"},
		{"hello", "", "hello"},
		{"hello", "world", "hello world"},
		{"hello ", "world", "hello world"},
		{"line\n", "next", "line\nnext"},
		{"hello", ", world", "hello, world"},
		{"你好", "世界", "你好世界"},
		{"你好，", "Kaji", "你好，Kaji"},
		{"こんにちは", "カジ", "こんにちはカジ"},
		{"データー", "です", "データーです"},
		{"打开", "Kaji", "打开 Kaji"},
		{"Kaji", "你好", "Kaji 你好"},
		{"안녕", "세계", "안녕 세계"},
	} {
		if got := joinDictated(tt.prefix, tt.words); got != tt.want {
			t.Errorf("%q and %q: %q, want %q", tt.prefix, tt.words, got, tt.want)
		}
	}
}

func TestAfterHeard(t *testing.T) {
	for _, tt := range []struct{ text, heard, want string }{
		{"hello world", "", "hello world"},
		{"hello world", "hello wor", ""},
		{"Hello, world. Again", "hello world", "Again"},
		{"hello", "hello world", ""},
		{"你好，世界。再见", "你好世界", "再见"},
		{"打开Kaji看看", "打开 kaji", "看看"},
	} {
		if got := afterHeard(tt.text, tt.heard); got != tt.want {
			t.Errorf("%q after %q: %q, want %q", tt.text, tt.heard, got, tt.want)
		}
	}
}
