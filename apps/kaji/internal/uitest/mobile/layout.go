//go:build !js

package mobile

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

func CompactMobileLayout(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(390, 844))
	fixture.StartPhoneDemo(app)
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	// The page slides in, which Settle does not wait for.
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:workspace-surface").WindowFrame().Origin.X == 0 })
	app.Settle()
	// At rest the composer is ＋, the field and the microphone in it, side by side.
	fits(t, app, 390, "id:btn-mobile-back", "id:thread-contact", "id:composer-add", "id:composer-mic")
	if add, field, mic := app.Find("id:composer-add").WindowFrame(), app.Find("id:session-composer-input").WindowFrame(), app.Find("id:composer-mic").WindowFrame(); add.Origin.X+add.Size.Width > field.Origin.X+1 || field.Origin.X+field.Size.Width > mic.Origin.X+1 {
		t.Fatalf("the composer's parts overlap: add %+v, field %+v, microphone %+v", add, field, mic)
	}
	app.Screenshot("13-mobile-chat")

	// Writing opens it: the text over the whole width, and under it what is attached, the model and Send.
	app.Type("id:session-composer-input", "Next step")
	app.WaitFor("id:composer-config-face", 3*time.Second)
	app.Settle()
	fits(t, app, 390, "id:composer-add", "id:composer-config-face", "id:composer-send")
	if chip, send := app.Find("id:composer-config-face").WindowFrame(), app.Find("id:composer-send").WindowFrame(); chip.Origin.X+chip.Size.Width > send.Origin.X+1 {
		t.Fatalf("composer config chip %+v overlaps Send %+v on mobile", chip, send)
	}
	app.Screenshot("14-mobile-composer")

	// The files are a page of the workspace, from who works on it.
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-editor", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-editor")
	app.Press("id:contact-pane-editor")
	app.WaitFor("id:explorer-files >> role:button >> nth=0", 5*time.Second)
	app.Settle()
	app.Screenshot("14-mobile-files")
}
