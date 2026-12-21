//go:build !js

package workspaces

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

func InteractionMotion(t *testing.T) {
	var opts []nsgotest.Option
	if fixture.Headless() {
		opts = append(opts, nsgotest.ManualFrames())
	}
	opts = append(opts, fixture.EnglishStorage(map[string]string{
		"kaji.language": `{"version":0,"value":"zh-Hans"}`,
	}))
	app, _, _ := fixture.StartApprovalsTestApp(t, opts...)
	fixture.NewAgentDraft(app)
	app.WaitForGone("text:Analysis for", 5*time.Second)
	app.Advance(350 * time.Millisecond)
	fixture.ShowDocument(app, "design")
	app.Advance(40 * time.Millisecond)
	if !fixture.Headless() {
		app.Screenshot("motion-pane")
	} else {
		frame := app.Animated("id:primary-pane-host")
		if frame.Opacity <= 0.72 || frame.Opacity >= 1 || frame.Transform.TranslateY <= 0 {
			t.Fatalf("missing pane transition: opacity=%v y=%v", frame.Opacity, frame.Transform.TranslateY)
		}
	}
	fixture.ShowDocument(app, "chat")
	fixture.ShowDocument(app, "design")
	app.Advance(350 * time.Millisecond)
	app.WaitFor("id:design-brief", 3*time.Second)
	app.Press("id:btn-toggle-sidebar")
	app.Advance(55 * time.Millisecond)
	if !fixture.Headless() {
		app.Screenshot("motion-sidebar")
	} else {
		host := app.Find("id:journal-destination")
		if x := host.ShownFrame.Origin.X; x <= host.Frame.Origin.X || x >= host.Frame.Origin.X+244 {
			t.Fatalf("missing sidebar transition: shown=%v target=%v", x, host.Frame.Origin.X)
		}
	}
	app.Advance(350 * time.Millisecond)
	app.Press("id:btn-toggle-sidebar")
	app.Advance(350 * time.Millisecond)
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	if !fixture.Headless() {
		return
	}
	app.Advance(300 * time.Millisecond)
	app.Key("mod+alt+8")
	app.Advance(55 * time.Millisecond)
	if !app.Exists("id:design-brief") || app.Animated("id:primary-pane-host").Opacity >= 1 {
		t.Fatal("keyboard navigation skipped the pane transition")
	}
	app.Key("mod+alt+1")
	app.Advance(350 * time.Millisecond)
	assertIncoming := func(host string) {
		t.Helper()
		app.Advance(45 * time.Millisecond)
		if opacity := app.Animated("id:" + host).Opacity; opacity <= 0.72 || opacity >= 1 {
			t.Fatalf("%s did not ease in, opacity = %v", host, opacity)
		}
		app.Advance(300 * time.Millisecond)
		if app.Animated("id:"+host).Opacity != 1 {
			t.Fatalf("%s did not settle", host)
		}
	}
	app.Press("id:explorer-tab-ports")
	assertIncoming("right-explorer")
	app.Press("id:explorer-tab-files")
	assertIncoming("right-explorer")
	app.Resize(390, 844)
	app.Advance(350 * time.Millisecond)
	app.Press("id:ws-mobile-design")
	app.Advance(450 * time.Millisecond)
	app.Press("id:pane-sheet-close")
	app.Advance(50 * time.Millisecond)
	if !app.Exists("id:pane-sheet >> id:design-brief") {
		t.Fatal("sheet discarded its contents before the exit animation finished")
	}
	app.Advance(500 * time.Millisecond)
	if app.Exists("id:pane-sheet") || !app.Exists("id:pane-chat") {
		t.Fatal("mobile sheet did not return to chat")
	}

	app.Resize(1280, 820)
	app.Advance(350 * time.Millisecond)
	if !app.Exists("id:left-sidebar") {
		app.Press("id:btn-toggle-sidebar")
		app.Advance(350 * time.Millisecond)
	}
	for _, nav := range []string{"home", "fleet", "automations", "settings"} {
		app.Press("id:nav-" + nav)
		assertIncoming("destination-host")
	}
	fixture.SelectSettingsSection(app, "providers")
	assertIncoming("settings-detail-host")
	fixture.SelectSettingsSection(app, "models")
	assertIncoming("settings-detail-host")
}
