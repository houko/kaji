//go:build !js

package chat

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// FailedUpload covers a file that does not reach the workspace: its chip stays with the message, which waits for it, and trying again attaches it.
func FailedUpload(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// A file where the folder of uploads goes makes every upload fail.
	kaji := filepath.Join(fixture.DemoWorkspaceCwd(t, d), ".kaji")
	uploads := filepath.Join(kaji, "uploads")
	if err := os.MkdirAll(kaji, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uploads, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "build-log.txt")
	if err := os.WriteFile(log, []byte("exit status 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.Type("id:session-composer", "Why does the build fail?")
	if fixture.Headless() {
		app.DropFiles("id:session-composer-input", (&url.URL{Scheme: "file", Path: filepath.ToSlash(log)}).String())
	} else {
		// A real window takes a drop only from the system.
		app.Post(func() { st.AttachLocalFile(log) })
	}
	app.WaitFor("id:composer-upload-failed >> text:build-log.txt", 10*time.Second)
	app.Focus("id:session-composer-input")
	app.Key("enter")
	app.Settle()
	if got := app.Find("id:session-composer-input").Text; got != "Why does the build fail?" {
		t.Fatalf("the message left without its file: composer = %q", got)
	}
	app.Screenshot("failed-upload/failed")

	if err := os.Remove(uploads); err != nil {
		t.Fatal(err)
	}
	app.Press("id:composer-upload-retry")
	app.WaitForGone("id:composer-upload-failed", 10*time.Second)
	// The composer keeps the message back while the file is on its way.
	app.WaitForGone("id:composer-upload", 10*time.Second)
	app.WaitFor("id:session-composer >> text:build-log.txt", 5*time.Second)
	app.Focus("id:session-composer-input")
	app.Key("enter")
	app.WaitFor("id:user-message >> text:build-log.txt", 10*time.Second)
}
