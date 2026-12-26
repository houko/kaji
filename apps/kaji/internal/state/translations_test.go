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

func TestRepliesTranslatedAsTheyArrive(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	tr := s.Translations
	lang := i18n.Language(s.Scope)
	asked := func() int { return d.times(protocol.MsgMetadataTranslateReq) }
	text := func(item, source string) string { return tr.Text("session-a", item, source) }
	tr.Arrived("session-a", "reply", "Fertig.")
	app.WaitUntil(5*time.Second, func() bool { return text("reply", "Fertig.") == lang+": Fertig." })
	tr.Toggle("session-a", "reply", "Fertig.")
	tr.Arrived("session-a", "reply", "Fertig.")
	settleAnswers(app)
	if text("reply", "Fertig.") != "Fertig." || asked() != 1 {
		t.Errorf("the original the reader went back to is gone, or was asked for again: %d requests", asked())
	}

	release := d.hold(protocol.MsgMetadataTranslateReq)
	tr.Arrived("session-a", "stopped", "Halt.")
	app.WaitUntil(5*time.Second, func() bool { return tr.Running("session-a", "stopped", "Halt.") })
	tr.Toggle("session-a", "stopped", "Halt.")
	release()
	settleAnswers(app)
	tr.Arrived("session-a", "stopped", "Halt.")
	settleAnswers(app)
	if text("stopped", "Halt.") != "Halt." || asked() != 2 {
		t.Errorf("a stopped translation came back: %d requests", asked())
	}

	// One reason is told once, however many replies fail for it, and each of them is left alone after that.
	d.fail("no model", protocol.MsgMetadataTranslateReq)
	const failure = "text:/could not be translated: .*no model/"
	tr.Arrived("session-a", "third", "Drei.")
	app.WaitFor(failure, 5*time.Second)
	app.Press("id:toast-1-close")
	app.WaitForGone(failure, 5*time.Second)
	tr.Arrived("session-a", "fourth", "Vier.")
	app.WaitUntil(5*time.Second, func() bool { return asked() == 4 })
	settleAnswers(app)
	tr.Arrived("session-a", "fourth", "Vier.")
	settleAnswers(app)
	if app.Exists(failure) || asked() != 4 {
		t.Errorf("the same failure is told again, or tried again: %d requests", asked())
	}
}
