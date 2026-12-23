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
	fixture.PressMobileTab(app, "tab-home")

	app.WaitFor("id:home-surface", 3*time.Second)
	app.WaitFor("id:welcome-start-demo", 5*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Settle()
	if chip, mic := app.Find("id:composer-config-face").WindowFrame(), app.Find("id:composer-mic").WindowFrame(); chip.Origin.X+chip.Size.Width > mic.Origin.X+1 {
		t.Fatalf("composer config chip %+v overlaps microphone control %+v on mobile", chip, mic)
	}
	if plus, findBtn := app.Find("id:btn-new-agent").WindowFrame(), app.Find("id:btn-chat-find").WindowFrame(); plus.Size.Width < 20 || plus.Origin.X+plus.Size.Width > findBtn.Origin.X+1 {
		t.Fatalf("new agent button %+v clipped or overlaps find button %+v on mobile", plus, findBtn)
	}
	app.Screenshot("13-mobile-chat")

	// Verify mobile bottom-sheet Explorer opens cleanly: Files in the header's ⋯.
	app.Press("id:ws-mobile-more")
	app.Press("id:ws-mobile-files")
	app.WaitFor("id:compact-explorer-sheet", 3*time.Second)
	app.Screenshot("14-mobile-explorer-sheet")
}
