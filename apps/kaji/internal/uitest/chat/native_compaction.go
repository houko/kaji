//go:build !js

package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NativeCompaction drives native context compaction on the demo agent: /compact records a "Compacted" divider with the instructions, the chat header's auto-compact menu sets the session's own threshold, the composer's context meter names it and washes amber near it, a turn that fills the context past it compacts by itself, and the daemon default lives in settings.
func NativeCompaction(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	session := func() protocol.SessionSnapshot {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		sessions, err := cl.ListSessions(ctx, "", false)
		if err != nil || len(sessions) == 0 {
			return protocol.SessionSnapshot{}
		}
		return sessions[0]
	}
	settled := func(compactions int) func() bool {
		return func() bool {
			a := session()
			return a.Status == protocol.SessionStatusIdle && a.CompactionCount == compactions && len(a.QueuedMessages) == 0
		}
	}
	app.WaitUntil(5*time.Second, settled(0))
	send := func(text string) {
		app.Type("id:session-composer", text)
		app.Key("enter")
	}

	// /compact asks the provider to compact natively and leaves a divider with the instructions, instead of a summary prompt in the conversation.
	send("/compact keep the API decisions")
	app.WaitFor("id:compaction-card", 5*time.Second)
	app.WaitUntil(5*time.Second, settled(1))
	app.WaitUntil(3*time.Second, func() bool { return strings.HasPrefix(app.Find("id:compaction-summary").Text, "Compacted · ") })
	app.WaitFor("text:keep the API decisions", 3*time.Second)
	if app.Exists("text:Please summarize our conversation") {
		t.Fatal("/compact must not send a summary prompt")
	}
	app.Settle()
	app.Screenshot("native-compaction/01-compacted-divider")

	// The chat header's context ring gives this session its own threshold.
	app.Press("id:context-meter")
	app.WaitFor("id:auto-compact-95", 3*time.Second)
	app.Settle()
	app.Screenshot("native-compaction/02-auto-compact-menu")
	app.Press("id:auto-compact-95")
	app.WaitUntil(5*time.Second, func() bool {
		ac := session().AutoCompact
		return ac != nil && ac.Enabled && ac.ThresholdPercent == 95
	})

	// A turn that fills 92% of the window stays under 95%: the ring washes amber and shows how full the window is, its menu names the threshold, and nothing compacts.
	send("fill context with the build logs")
	app.WaitUntil(5*time.Second, func() bool {
		a := session()
		return settled(1)() && a.Usage != nil && a.Usage.ContextWindowUsed >= 100000
	})
	app.WaitFor("id:context-meter-face >> text:/^9[0-9]%$/", 3*time.Second)
	app.Press("id:context-meter")
	app.WaitFor("id:auto-compact-summary >> text:Auto-compact at 95% · Compacted 1 time", 3*time.Second)
	app.Settle()
	app.Screenshot("native-compaction/03-meter-near-threshold")
	app.Key("escape")
	app.WaitForGone("id:auto-compact-summary", 3*time.Second)

	// At 85% the next full turn compacts by itself before the session goes on.
	app.Press("id:context-meter")
	app.WaitFor("id:auto-compact-85", 3*time.Second)
	app.Press("id:auto-compact-85")
	app.WaitUntil(5*time.Second, func() bool {
		ac := session().AutoCompact
		return ac != nil && ac.ThresholdPercent == 85
	})
	send("fill context with the test output")
	app.WaitUntil(10*time.Second, settled(2))
	app.WaitFor("text:Auto-compacted", 5*time.Second)
	if a := session(); a.Usage == nil || a.Usage.ContextWindowUsed >= 100000 {
		t.Fatalf("auto-compact must shrink the context, usage = %+v", a.Usage)
	}
	app.Settle()
	app.Screenshot("native-compaction/04-auto-compacted")

	// The daemon-wide default is a setting.
	fixture.OpenSettingsSection(app, "models")
	app.WaitFor("id:settings-auto-compact-switch", 3*time.Second)
	app.ScrollIntoView("id:settings-auto-compact-switch")
	app.Settle()
	app.Screenshot("native-compaction/05-settings")
	app.Press("id:settings-auto-compact-switch")
	app.WaitUntil(5*time.Second, func() bool { return d.Config().AutoCompact.Enabled })
	if got := d.Config().AutoCompact.Threshold(); got != protocol.DefaultAutoCompactThreshold {
		t.Fatalf("default threshold = %d", got)
	}
}
