//go:build !js

package mobile

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileComesBack ends the app in the background, as a phone does for want of memory: it starts on the conversation it showed. One that ended in front, or was left long ago, starts on its first page.
func MobileComesBack(t *testing.T) {
	const kept = "kaji.leftConversation"
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Login", InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Explain the login flow"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	env := core.Environment{Locale: "en"}
	start := func(entry string) *nsgotest.App {
		entries := map[string]string{}
		if entry != "" {
			entries[kept] = entry
		}
		return fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(390, 844), nsgotest.Environment(env), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(entries))
	}

	app := start("")
	app.WaitFor("id:tab-bar", 10*time.Second)
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 10*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 10*time.Second)
	left := env
	left.Lifecycle = core.LifecycleBackground
	app.SetEnvironment(left)
	entry, ok := app.Storage().GetItem(kept)
	if !ok {
		t.Fatal("nothing says which conversation was left")
	}
	// Back in front, the app keeps none for the next start.
	app.SetEnvironment(env)
	if front, _ := app.Storage().GetItem(kept); front == entry {
		t.Fatal("an app in front still has a conversation to come back to")
	}

	again := start(entry)
	again.WaitFor("id:session-conversation >> id:user-message >> text:Explain the login flow", 10*time.Second)
	again.Press("id:btn-mobile-back")
	again.WaitForGone("id:session-conversation", 5*time.Second)
	again.WaitFor("id:tab-bar", 5*time.Second)

	long := `{"version":0,"value":{"server":` + strconv.Quote(d.ServerID()) + `,"session":` + strconv.Quote(res.Session.ID) + `,"at":` + strconv.FormatInt(time.Now().Add(-2*time.Hour).Unix(), 10) + `}}`
	later := start(long)
	// Control lists the session, so the app knows it.
	later.WaitUntil(10*time.Second, func() bool { return later.Exists("text:Login") })
	later.Settle()
	if later.Exists("id:session-conversation") {
		t.Fatal("a conversation left two hours ago opened by itself")
	}
}
