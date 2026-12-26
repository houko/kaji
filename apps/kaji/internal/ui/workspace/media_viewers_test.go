//go:build !js

package workspace

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestSoundPlayer plays a sound only when asked, follows it, pauses, and starts again after its end.
func TestSoundPlayer(t *testing.T) {
	const uri = "http://127.0.0.1:1/jingle.wav"
	failed := false
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return soundPlayer(cx, "jingle.wav", audio.Source{URI: uri}, func(error) { failed = true })
	}, nsgotest.Size(600, 300), nsgotest.Environment(core.Environment{Audio: true}), nsgotest.Storage(map[string]string{"app.locale": "en"}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{uri: 65 * time.Second}
	})
	app.WaitFor("text:1:05", 3*time.Second)
	if app.Players[0].Playing {
		t.Fatal("the sound plays by itself")
	}
	app.Press("label:Play")
	app.Advance(2 * time.Second)
	if !app.Players[0].Playing || !slices.Contains(app.Texts(), "0:02") {
		t.Fatalf("after two seconds: playing %v, %q", app.Players[0].Playing, app.Texts())
	}
	app.Press("label:Pause")
	app.Advance(time.Second)
	if app.Players[0].Playing || !slices.Contains(app.Texts(), "0:02") {
		t.Fatalf("paused: playing %v, %q", app.Players[0].Playing, app.Texts())
	}
	app.Press("label:Play")
	app.Advance(70 * time.Second)
	if app.Players[0].Playing || !app.Exists("label:Play") {
		t.Fatal("the sound goes on after its end")
	}
	app.Press("label:Play")
	app.Advance(time.Second)
	if !slices.Contains(app.Texts(), "0:01") || failed {
		t.Fatalf("played again: %q, failed %v", app.Texts(), failed)
	}
}

func TestPlayerTime(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0:00", 65 * time.Second: "1:05", 3725 * time.Second: "1:02:05", 900 * time.Millisecond: "0:00"} {
		if got := playerTime(d); got != want {
			t.Errorf("%v is %q, want %q", d, got, want)
		}
	}
}
