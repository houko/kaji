//go:build !js

package sessions

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionFiles lists what a session wrote in a folder without git, finds a file by its folder and opens it, on a desktop and on a phone.
func SessionFiles(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "trip-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Kyoto in spring",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Travel plan"},
		InitialPrompt:  "Write the travel plan",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if wait, err := cl.WaitForFinish(ctx, res.Session.ID, int(time.Minute.Milliseconds())); err != nil || wait.TimedOut {
		t.Fatalf("the demo turn did not end: %v", err)
	}

	files, err := cl.SessionFiles(ctx, res.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, f := range files.Files {
		listed[f.Path] = f.Deleted
	}
	// The demo session also says that it edits main.go, which is not in this folder.
	for name, gone := range map[string]bool{"trip/plan.md": false, "trip/budget.csv": false, "packing.md": false, "main.go": true} {
		if got, ok := listed[name]; !ok || got != gone {
			t.Errorf("%s: listed=%v deleted=%v, want listed with deleted=%v", name, ok, got, gone)
		}
	}

	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)
	app.Press("id:chat-more")
	app.WaitFor("id:chat-more-files", 3*time.Second)
	app.Settle()
	app.Screenshot("session-files/01-menu")
	app.Press("id:chat-more-files")
	app.WaitFor("id:session-files >> text:plan.md", 5*time.Second)
	app.WaitFor("id:session-files >> text:Deleted", 3*time.Second)
	app.Settle()
	app.Screenshot("session-files/02-list")
	app.Type("id:session-files >> role:textbox", "trip plan")
	app.WaitForGone("id:session-files >> text:packing.md", 3*time.Second)
	app.Key("enter")
	app.WaitForGone("id:session-files", 3*time.Second)
	app.WaitFor("id:editor-tab-plan.md", 5*time.Second)
	app.WaitFor("text:/Three days in Kyoto/ >> nth=0", 5*time.Second)

	phone := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, res.Workspace.ID)
	phone.Press("id:ws-row-" + res.Workspace.ID)
	phone.WaitFor("id:mobile-workspace-header", 5*time.Second)
	phone.Press("id:thread-contact")
	phone.WaitFor("id:phone-contact", 3*time.Second)
	phone.Press("id:contact-more")
	phone.WaitFor("id:contact-files", 3*time.Second)
	phone.ScrollIntoView("id:contact-files")
	phone.Press("id:contact-files")
	phone.WaitFor("id:session-files-dialog >> id:session-file-trip/plan.md", 5*time.Second)
	phone.Settle()
	phone.Screenshot("session-files/03-phone")
	phone.Type("id:session-files-input", "budget")
	phone.WaitForGone("id:session-file-packing.md", 3*time.Second)
	phone.Press("id:session-file-trip/budget.csv")
	phone.WaitForGone("id:session-files-dialog", 3*time.Second)
	phone.WaitFor("text:/budget.csv/ >> nth=0", 5*time.Second)
}
