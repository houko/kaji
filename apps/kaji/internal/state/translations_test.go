package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTranslateAReply(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	tr := s.Translations
	lang := i18n.Language(s.Scope)
	asked := func() int { return d.times(protocol.MsgMetadataTranslateReq) }
	shows := func(want string) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool { return tr.Text("session-a", "reply", "Fertig.") == want })
	}
	tr.Toggle("session-a", "reply", "Fertig.")
	if !tr.Running("session-a", "reply", "Fertig.") || tr.Text("session-a", "reply", "Fertig.") != "Fertig." {
		t.Error("the original does not show while its translation is on its way")
	}
	shows(lang + ": Fertig.")
	if tr.Shown("session-a", "other", "Fertig.") || tr.Shown("session-b", "reply", "Fertig.") || tr.Text("session-a", "reply", "Fertig. Alles.") != "Fertig. Alles." {
		t.Error("the translation shows for another reply")
	}
	tr.Toggle("session-a", "reply", "Fertig.")
	shows("Fertig.")
	tr.Toggle("session-a", "reply", "Fertig.")
	shows(lang + ": Fertig.")
	if got := asked(); got != 1 {
		t.Errorf("going back and forth asked the model %d times", got)
	}
}

func TestStoppedAndFailedTranslationsLeaveTheOriginal(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	tr := s.Translations
	release := d.hold(protocol.MsgMetadataTranslateReq)
	tr.Toggle("session-a", "reply", "Fertig.")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgMetadataTranslateReq) == 1 })
	tr.Toggle("session-a", "reply", "Fertig.")
	release()
	settleAnswers(app)
	if tr.Running("session-a", "reply", "Fertig.") || tr.Shown("session-a", "reply", "Fertig.") {
		t.Error("a stopped translation came through")
	}
	d.fail("no model", protocol.MsgMetadataTranslateReq)
	tr.Toggle("session-a", "reply", "Fertig.")
	app.WaitFor("text:/could not be translated: .*no model/", 5*time.Second)
	if tr.Running("session-a", "reply", "Fertig.") || tr.Text("session-a", "reply", "Fertig.") != "Fertig." {
		t.Error("a failed translation did not leave the original")
	}
}
