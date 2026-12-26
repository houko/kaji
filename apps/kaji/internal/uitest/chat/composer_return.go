//go:build !js

package chat

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// steeredDemo is the demo agent as a provider that takes messages into a running turn, with a second model that has no thinking efforts.
type steeredDemo struct{ *providers.MockProvider }

func (p steeredDemo) ID() string             { return "harbor" }
func (p steeredDemo) SupportsSteering() bool { return true }

func (p steeredDemo) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.MockProvider.Snapshot(ctx)
	s.Provider, s.Label, s.Description = p.ID(), "Harbor", ""
	s.Models[0].Provider = p.ID()
	s.Models = append(s.Models, protocol.AgentModelDefinition{Provider: p.ID(), ID: "plain", Label: "Plain", IsSelectable: true})
	return s
}

// ComposerSaysWhatReturnDoes covers the composer's placeholder and its chip: idle it asks for work, while the agent runs it says that Return queues and, where the provider takes messages into a turn, which key steers it, in the split composer too, and a waiting permission goes before both; and the chip names the thinking effort of a model that has several.
func ComposerSaysWhatReturnDoes(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{steeredDemo{providers.NewMockProvider()}, providers.NewMockProvider()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "composer-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := filepath.Join(root, "harbor")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Watch the build", InitialSession: &protocol.SessionConfig{Provider: "harbor", Model: "kaji-fast", Mode: "default", ThinkingOption: "medium", Title: "Watch the build"}})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-composer", 5*time.Second)

	const queues, steers = `^\S+ queues a message for after this turn$`, `^\S+ queues a message, (\S+) steers the running turn$`
	says := func(composer, want string) string {
		t.Helper()
		re := regexp.MustCompile(want)
		app.WaitUntil(8*time.Second, func() bool { return re.MatchString(app.Find("id:" + composer + "-input").Input.Placeholder) })
		app.Settle()
		return app.Find("id:" + composer + "-input").Input.Placeholder
	}
	chip := func(want string) {
		t.Helper()
		app.WaitFor("id:composer-config-face >> text:/"+want+"/", 5*time.Second)
	}

	// 1. Idle, with a model that has several thinking efforts, then with one that has none, and back.
	says("session-composer", `^Ask a session`)
	chip("^Harbor · Kaji Demo Fast · Medium · ")
	app.Screenshot("composer-return/01-idle")
	choose := func(model string) {
		t.Helper()
		app.Press("id:composer-config")
		app.Press("id:composer-model")
		app.WaitFor("id:composer-model-"+model, 3*time.Second)
		app.Press("id:composer-model-" + model)
	}
	choose("plain")
	chip("^Harbor · Plain · ")
	if text := app.Find("id:composer-config-face >> text:/^Harbor/").Text; strings.Contains(text, "Medium") || strings.Count(text, " · ") != 2 {
		t.Fatalf("the chip of a model without thinking efforts says %q", text)
	}
	choose("kaji-fast")
	chip("^Harbor · Kaji Demo Fast · Medium · ")

	// 2. The agent runs, and can be steered: the text names the key, follows a change of it, and leaves it out once it has none.
	app.Type("id:session-composer", "Follow the build log, hang forever")
	app.Key("enter")
	before := says("session-composer", steers)
	app.Screenshot("composer-return/02-running")
	bind := func(combo string) {
		t.Helper()
		app.Post(func() { st.Shell.SetShortcut("composer.send.alternate", combo) })
		app.Settle()
	}
	bind("mod+shift+j")
	if after := says("session-composer", steers); after == before {
		t.Fatalf("with another key the composer still says %q", after)
	}
	bind("")
	says("session-composer", queues)
	bind("mod+enter")
	if after := says("session-composer", steers); after != before {
		t.Fatalf("with the key it had the composer says %q, not %q", after, before)
	}

	// 3. An agent whose provider takes nothing into a turn, beside the first: the split composer says that Return queues and no more.
	other, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: res.Workspace.ID, Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Title: "Review the build"}, Prompt: "Read the build log, hang forever"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:session-tab-"+other.ID, 5*time.Second)
	app.Press("id:session-tab-" + res.Session.ID)
	app.Post(func() { st.OpenSessionSplit(other.ID) })
	app.WaitFor("id:pane-session-split", 5*time.Second)
	says("session-split-composer", queues)
	says("session-composer", steers)
	app.Screenshot("composer-return/03-split")
	app.Press("id:session-split-ungroup")
	app.WaitForGone("id:pane-session-split", 3*time.Second)

	// 4. In a narrow window the chip still starts with the model.
	app.Resize(900, 700)
	chip("^Harbor · Kaji Demo Fast · Medium · ")
	app.Settle()
	app.Screenshot("composer-return/04-narrow")
	app.Resize(1280, 820)

	// 5. A permission that waits goes before what Return does otherwise.
	asks, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: res.Workspace.ID, Cwd: dir, Config: protocol.SessionConfig{Provider: "harbor", Title: "Check the build"}, Prompt: "Run shell verification with permission"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:session-tab-"+asks.ID, 5*time.Second)
	app.Press("id:session-tab-" + asks.ID)
	app.WaitFor("id:attention-slot >> id:permission-card", 8*time.Second)
	says("session-composer", `^Type a reason and send to deny$`)
	app.Screenshot("composer-return/05-permission")
}
