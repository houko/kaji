//go:build !js

package chat

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// callChunk is 100 ms at the rate of a call.
const callChunk = 2400

// speakInCall has the microphone hear a second of speech.
func speakInCall(app *nsgotest.App) {
	for range 10 {
		app.EmitVoiceCapture(fixture.Tone(callChunk))
	}
}

// pauseInCall has the microphone hear a second of silence, which ends what was said.
func pauseInCall(app *nsgotest.App) {
	for range 10 {
		app.EmitVoiceCapture(make([]float32, callChunk))
	}
}

func callHeard(t *testing.T, cl *client.Client, sessionID, text string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID})
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(page.Rows, func(r protocol.TimelineRow) bool {
		return r.Item.Type == protocol.TimelineUserMessage && strings.HasSuffix(r.Item.Text, text)
	})
}

// callPlays reports whether the speakers get sound within the timeout, and leaves the rest of it to be played.
func callPlays(app *nsgotest.App, timeout time.Duration) bool {
	for end := time.Now().Add(timeout); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if slices.ContainsFunc(app.PullVoiceRender(240), func(v float32) bool { return v != 0 }) {
			return true
		}
	}
	return false
}

// VoiceCall talks to the session's agent: the user's words become a message of the session, the reply is spoken, talking over it silences it, and the panel's three keys do what they say.
func VoiceCall(t *testing.T) {
	const first, second, third = "What is in this workspace?", "Run the tests first.", "And open the readme."
	gateway := fixture.InstallFakeEveryAPI(t, first, second, third)
	app, cl, session := fixture.StartApprovalsTestApp(t)
	idle := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		a, err := cl.GetSession(ctx, session.ID)
		return err == nil && a.Status == protocol.SessionStatusIdle
	}
	app.WaitUntil(10*time.Second, idle)
	app.Settle()
	app.Screenshot("voice-call/header")

	// 1. The call connects and listens.
	app.Press("id:btn-call")
	app.WaitFor("id:call-status >> text:Listening", 10*time.Second)
	if !app.VoiceActive() {
		t.Fatal("the microphone is off")
	}
	app.Screenshot("voice-call/listening")

	// 2. What the user says shows while it is said and becomes a message of the session.
	speakInCall(app)
	app.WaitFor("id:call-caption >> text:"+first, 10*time.Second)
	app.Screenshot("voice-call/hearing")
	pauseInCall(app)
	app.WaitUntil(10*time.Second, func() bool { return callHeard(t, cl, session.ID, first) })

	// 3. The agent's reply is spoken, with its words in the panel.
	if !callPlays(app, 20*time.Second) {
		t.Fatalf("the reply is silent; asked to say %q", gateway.Spoken())
	}
	app.WaitFor("id:call-status >> text:Speaking", 5*time.Second)
	app.WaitFor("id:call-caption >> text:/I heard/", 5*time.Second)
	app.Screenshot("voice-call/speaking")

	// 4. Talking over it silences it at once, and the new words reach the agent.
	app.WaitUntil(10*time.Second, idle)
	speakInCall(app)
	app.WaitFor("id:call-caption >> text:"+second, 10*time.Second)
	if callPlays(app, 300*time.Millisecond) {
		t.Fatal("the agent talks on while the user speaks")
	}
	pauseInCall(app)
	app.WaitUntil(10*time.Second, func() bool { return callHeard(t, cl, session.ID, second) })
	if !callPlays(app, 20*time.Second) {
		t.Fatal("the second reply is silent")
	}

	// 5. The speaker key silences the agent, whose replies are not synthesized then.
	app.WaitUntil(10*time.Second, idle)
	app.Press("id:call-speaker")
	if callPlays(app, 300*time.Millisecond) {
		t.Fatal("the agent talks on with the speaker off")
	}
	said := len(gateway.Spoken())
	speakInCall(app)
	pauseInCall(app)
	app.WaitUntil(10*time.Second, func() bool { return callHeard(t, cl, session.ID, third) && idle() })
	if callPlays(app, 300*time.Millisecond) || len(gateway.Spoken()) != said {
		t.Fatalf("the agent spoke with the speaker off: %q", gateway.Spoken()[said:])
	}

	// 6. The microphone key mutes the microphone.
	app.Press("id:call-mic")
	app.WaitFor("id:call-status >> text:Muted", 5*time.Second)
	if !app.VoiceMuted() {
		t.Fatal("the microphone still hears")
	}
	app.Screenshot("voice-call/muted")
	app.Press("id:call-mic")
	app.WaitFor("id:call-status >> text:Listening", 5*time.Second)
	if app.VoiceMuted() {
		t.Fatal("the microphone stays muted")
	}

	// 7. Hanging up closes the panel and the microphone.
	app.Press("id:call-hang-up")
	app.WaitForGone("id:call-panel", 5*time.Second)
	if app.VoiceOpen() {
		t.Fatal("the microphone stays open after hanging up")
	}
}

// VoiceCallDark shows the panel in the dark theme while each side speaks.
func VoiceCallDark(t *testing.T) {
	const words = "What is in this workspace?"
	fixture.InstallFakeEveryAPI(t, words)
	app, _, _ := fixture.StartApprovalsTestApp(t, fixture.EnglishStorage(map[string]string{"kaji.appearance": `{"version":0,"value":"dark"}`}))
	app.Press("id:btn-call")
	app.WaitFor("id:call-status >> text:Listening", 10*time.Second)
	speakInCall(app)
	app.WaitFor("id:call-caption >> text:"+words, 10*time.Second)
	app.Screenshot("voice-call/dark-hearing")
	pauseInCall(app)
	if !callPlays(app, 20*time.Second) {
		t.Fatal("the reply is silent")
	}
	app.WaitFor("id:call-caption >> text:/I heard/", 5*time.Second)
	app.Screenshot("voice-call/dark-speaking")
}

// VoiceCallSignedOut covers a call without an EveryAPI account, which ends with the reason before the microphone is on.
func VoiceCallSignedOut(t *testing.T) {
	fixture.InstallSignedOutEveryAPI(t)
	app, _, _ := fixture.StartApprovalsTestApp(t)
	app.Press("id:btn-call")
	app.WaitFor("text:/not signed in/", 10*time.Second)
	app.WaitForGone("id:call-panel", 5*time.Second)
	if _, opened := app.VoiceConfig(); opened {
		t.Fatal("the microphone was opened")
	}
}

// VoiceCallWithoutMicrophone covers a user who refuses the microphone: the call ends.
func VoiceCallWithoutMicrophone(t *testing.T) {
	fixture.InstallFakeEveryAPI(t)
	app, _, _ := fixture.StartApprovalsTestApp(t)
	app.SetVoiceDenied(true)
	app.Press("id:btn-call")
	app.WaitForGone("id:call-panel", 10*time.Second)
	if app.VoiceOpen() {
		t.Fatal("a refused microphone is open")
	}
}
