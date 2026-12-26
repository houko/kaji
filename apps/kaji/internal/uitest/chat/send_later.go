//go:build !js

package chat

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SendLater covers messages that wait for their time: Send's ▾ offers times, the tray lists what waits, and a message is edited, withdrawn with a way back, given a custom time or sent at once.
func SendLater(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	waiting := func(want int) []protocol.LaterMessage {
		t.Helper()
		var got []protocol.LaterMessage
		app.WaitUntil(5*time.Second, func() bool {
			sessions, err := cl.ListSessions(ctx, "", false)
			if err != nil || len(sessions) != 1 {
				return false
			}
			got = sessions[0].LaterMessages
			return len(got) == want
		})
		if len(got) != want {
			t.Fatalf("%d messages wait, want %d: %+v", len(got), want, got)
		}
		return got
	}
	composer := func(want string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Text == want })
		if got := app.Find("id:session-composer-input").Text; got != want {
			t.Fatalf("composer = %q, want %q", got, want)
		}
	}
	menu := func(item string) {
		t.Helper()
		app.Press("id:composer-send-options")
		app.WaitFor("id:composer-send-later", 3*time.Second)
		app.Press("id:composer-send-later")
		app.WaitFor("id:"+item, 3*time.Second)
	}

	// With nothing to send there is nothing to schedule.
	app.WaitFor("id:chat-more", 3*time.Second)
	app.Press("id:composer-send-options")
	app.WaitFor("id:composer-stash-prompt", 3*time.Second)
	if app.Exists("id:composer-send-later") {
		t.Fatal("an empty composer offers to send later")
	}
	app.Key("escape")
	app.WaitForGone("id:composer-stash-prompt", 3*time.Second)

	app.Type("id:session-composer", "Check whether the nightly build passed")
	menu("composer-later-tomorrow")
	app.Settle()
	app.Screenshot("send-later/01-menu")
	app.Press("id:composer-later-tomorrow")
	composer("")
	first := waiting(1)[0]
	if at := first.SendAt.Local(); at.Hour() != 9 || !at.After(time.Now()) {
		t.Fatalf("the message goes out at %v, want 09:00 tomorrow", at)
	}

	// A custom time opens on tomorrow at 09:00.
	app.Type("id:session-composer", "Write the weekly summary")
	menu("composer-later-custom")
	app.Press("id:composer-later-custom")
	app.WaitFor("id:send-later-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("send-later/02-custom")
	app.Press("id:send-later-save")
	app.WaitForGone("id:send-later-dialog", 3*time.Second)
	composer("")
	second := waiting(2)[1]

	app.Press("id:tray-later")
	app.WaitFor("id:later-row-"+first.ID, 3*time.Second)
	app.WaitFor("id:later-row-"+second.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("send-later/03-waiting")

	// Withdrawing offers the message back; editing puts it back at once.
	app.Press("id:later-row-" + first.ID + " >> id:later-withdraw")
	waiting(1)
	app.Press("text:Restore to drafts")
	composer(first.Text)
	app.Clear("id:session-composer")
	app.Press("id:later-row-" + second.ID + " >> id:later-edit")
	waiting(0)
	composer(second.Text)
	app.WaitForGone("id:tray-later", 3*time.Second)

	// Send now sends it as the user's own message.
	menu("composer-later-1h")
	app.Press("id:composer-later-1h")
	last := waiting(1)[0]
	app.Press("id:tray-later")
	app.WaitFor("id:later-row-"+last.ID, 3*time.Second)
	app.Press("id:later-send-now")
	app.WaitFor("id:user-message >> text:Write the weekly summary", 8*time.Second)
	waiting(0)
}
