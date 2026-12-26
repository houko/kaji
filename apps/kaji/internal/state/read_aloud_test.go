package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReadAloudOnTheDevice(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	app.SetEnvironment(core.Environment{Speak: true, Locale: "en", Idiom: core.IdiomDesktop})
	app.Settle()
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-a", WorkspaceID: "a", Status: protocol.SessionStatusIdle}, {ID: "session-b", WorkspaceID: "a", Status: protocol.SessionStatusIdle}})
	open := func() {
		s.ActiveNav.Set(NavWorkspace)
		s.SelectedSessionID.Set("session-a")
		app.Settle()
	}
	open()
	key, other := SpokenKey("session-a", "reply"), SpokenKey("session-a", "other")

	s.ToggleReadAloud(key, "## テスト\n\n全部通りました。`make` で確認できます。")
	app.Settle()
	if u := app.Speaking(); u == nil || u.Text != "テスト。" || u.Lang != "ja" {
		t.Fatalf("the voice begins with %+v", u)
	}
	app.FinishSpeaking("")
	if u := app.Speaking(); u == nil || u.Text != "全部通りました。 make で確認できます。" {
		t.Fatalf("the voice goes on with %+v", u)
	}
	if !s.VoiceSpeaking.GetUntracked() || s.ReadingAloud.GetUntracked() != key {
		t.Error("the reply does not count as being read")
	}
	app.FinishSpeaking("")
	if s.VoiceSpeaking.GetUntracked() || s.ReadingAloud.GetUntracked() != "" || len(app.Spoken) != 2 {
		t.Errorf("after the end %q is being read, and %d parts were said", s.ReadingAloud.GetUntracked(), len(app.Spoken))
	}

	s.ToggleReadAloud(key, "First. Second.")
	app.Settle()
	s.ToggleReadAloud(key, "First. Second.")
	app.Settle()
	if app.Speaking() != nil || len(app.Spoken) != 3 || s.ReadingAloud.GetUntracked() != "" {
		t.Error("the second press does not stop it")
	}

	// Another reply takes the place of the one being read.
	s.ToggleReadAloud(key, "First. Second.")
	app.Settle()
	s.ToggleReadAloud(other, "Third.")
	app.Settle()
	if u := app.Speaking(); u == nil || u.Text != "Third." || s.ReadingAloud.GetUntracked() != other {
		t.Errorf("the voice says %+v", u)
	}
	if first := app.Spoken[3]; !first.Stopped {
		t.Error("the reply before it is still being read")
	}
	app.FinishSpeaking(core.SpeakLanguageUnavailable)
	app.WaitFor("text:This device has no voice for this language", 5*time.Second)
	if s.VoiceSpeaking.GetUntracked() {
		t.Error("a voice that failed counts as speaking")
	}

	// Leaving the conversation stops the voice, and a tool of its workspace over it does not.
	for name, leave := range map[string]func(){
		"another session":   func() { s.SelectedSessionID.Set("session-b") },
		"another page":      func() { s.ActiveNav.Set(NavHome) },
		"a deleted session": func() { s.Sessions.Set(nil) },
	} {
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-a", WorkspaceID: "a"}, {ID: "session-b", WorkspaceID: "a"}})
		open()
		s.ToggleReadAloud(key, "First. Second.")
		s.ActivePane.Set(PaneDiff)
		app.Settle()
		if app.Speaking() == nil {
			t.Fatalf("%s: the voice does not go on beside the changes", name)
		}
		leave()
		app.Settle()
		if app.Speaking() != nil || s.ReadingAloud.GetUntracked() != "" || s.VoiceSpeaking.GetUntracked() {
			t.Errorf("%s: the voice goes on", name)
		}
	}
	if n := d.times(protocol.MsgSpeechSynthesizeReq); n != 0 {
		t.Errorf("the text left the device %d times", n)
	}
	s.ToggleReadAloud(key, "```\ncode\n```")
	app.WaitFor("text:There is nothing to read aloud", 5*time.Second)
}

func TestReadAloudInTheVoiceTheUserSetUp(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	app.SetEnvironment(core.Environment{Speak: true, Locale: "en", Idiom: core.IdiomDesktop})
	s.SpeechStatus.Set(protocol.SpeechStatus{TTSProvider: hostSpeechProvider})
	// This host answers without sound, so the reading goes through the parts at once.
	s.ToggleReadAloud("reply", "First. Second.")
	app.WaitUntil(5*time.Second, func() bool { return s.ReadingAloud.GetUntracked() == "" })
	if n := d.times(protocol.MsgSpeechSynthesizeReq); n != 2 || len(app.Spoken) != 0 {
		t.Errorf("the service made %d parts and the device said %d", n, len(app.Spoken))
	}
}
