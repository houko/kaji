//go:build !js

package hosts

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/browsertools"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const signInPage = `<!doctype html><html><head><title>Sign in</title><style>body{font:16px system-ui;background:#eef2f7;color:#1c2b3a;display:grid;place-items:center;min-height:90vh;margin:0}form{background:#fff;padding:28px 32px;border-radius:12px;display:grid;gap:12px;width:280px}input,button{font:inherit;padding:8px 10px;border-radius:7px;border:1px solid #b8c4d2}button{background:#2563eb;color:#fff;border:0}</style></head><body>
<form onsubmit="return false"><h2 style="margin:0">Harbor tickets</h2><input id="email" aria-label="Email" placeholder="Email"><button>Sign in</button></form></body></html>`

// BrowserMiniView has a session open and fill a page while the user reads its conversation: the conversation stays, a small view over it shows the page, a press opens the browser at that page as the session left it, and the page is still there for the user after the turn.
func BrowserMiniView(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(signInPage))
	}))
	defer page.Close()
	d := fixture.StartTestDaemon(t)
	opts := []nsgotest.Option{nsgotest.Size(1280, 820), fixture.EnglishStorage(nil)}
	desktop := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, HasWebView: true}
	if fixture.Headless() {
		opts = append(opts, nsgotest.Environment(desktop))
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, opts...)
	var pictures atomic.Int32
	if fixture.Headless() {
		app.SnapshotWeb = func(*nsgotest.View, core.WebSnapshot) ([]byte, error) {
			pictures.Add(1)
			return plainPNG(t), nil
		}
	}
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "tickets-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	made, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Harbor tickets", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Sign-in page"}, InitialPrompt: "Try the sign-in page while the build seems to hang forever"})
	if err != nil {
		t.Fatal(err)
	}
	ws := made.Workspace.ID
	fixture.WaitState(t, app, 10*time.Second, func() bool { return len(st.Workspaces.GetUntracked()) == 1 })
	app.Post(func() { st.SelectWorkspace(ws) })
	app.WaitFor("id:workspace-surface", 5*time.Second)
	fixture.WaitState(t, app, 15*time.Second, func() bool {
		a := st.Session(st.SelectedSessionID.GetUntracked())
		return a != nil && a.Status == protocol.SessionStatusRunning
	})
	session := fixture.ReadState(app, st.SelectedSessionID.GetUntracked)

	// Tool calls block until the browser answers, so they run beside the UI.
	exec := func(cmd protocol.BrowserAutomationCommand) *protocol.BrowserAutomationResult {
		t.Helper()
		ch := make(chan protocol.BrowserAutomationResponse, 1)
		go func() {
			ch <- d.ExecuteBrowserTool(ctx, browsertools.ExecuteInput{SessionID: session, WorkspaceID: ws, Command: cmd, Timeout: 25 * time.Second})
		}()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			select {
			case res := <-ch:
				if !res.OK {
					t.Fatalf("%s failed: %+v", cmd.Command, res.Error)
				}
				return res.Result
			default:
				app.Settle()
			}
		}
		t.Fatalf("%s did not answer", cmd.Command)
		return nil
	}
	tab := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: page.URL}).BrowserID
	app.WaitFor("id:browser-mini", 5*time.Second)
	webView := "id:browser-webview-" + tab
	app.WaitUntil(5*time.Second, func() bool { return len(app.QueryMounted(webView)) == 1 })
	if f := app.QueryMounted(webView)[0].Frame.Size; f.Width == 0 || f.Height == 0 {
		t.Fatalf("the page behind the conversation is %v x %v", f.Width, f.Height)
	}
	fill := `() => { document.getElementById("email").value = "mira@example.com"; return document.title }`
	read := `() => document.getElementById("email").value`
	if !fixture.Headless() {
		exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: tab, Text: "Harbor tickets", TimeoutMs: 15000})
		exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdEvaluate, BrowserID: tab, Function: fill})
		app.WaitFor("id:browser-mini-open >> text:Sign in", 5*time.Second)
	}
	app.Advance(2 * time.Second)
	// Windows renders only a page that is on screen.
	if fixture.ReadState(app, func() core.OS { return st.Scope.Env().OS() }) != core.OSWindows {
		app.WaitFor("id:browser-mini-picture", 10*time.Second)
		app.Advance(2 * time.Second)
	}
	if !app.Exists("id:pane-chat") || app.Exists("id:pane-browser") {
		t.Fatal("the session's page took the place of its conversation")
	}
	app.Settle()
	app.Screenshot("browser-mini/01-conversation")
	if fixture.Headless() {
		// taken is how many pictures three seconds bring.
		taken := func(l core.Lifecycle) int32 {
			desktop.Lifecycle = l
			app.SetEnvironment(desktop)
			app.Advance(time.Second)
			before := pictures.Load()
			for range 3 {
				app.Advance(time.Second)
			}
			return pictures.Load() - before
		}
		for range 2 {
			if n := taken(core.LifecycleBackground); n != 0 {
				t.Fatalf("%d pictures of the page for a window out of sight", n)
			}
			if n := taken(core.LifecycleActive); n < 2 {
				t.Fatalf("%d pictures of the page in three seconds", n)
			}
		}
	}

	app.Press("id:browser-mini-open")
	app.WaitFor("id:pane-browser", 5*time.Second)
	app.WaitFor(webView, 5*time.Second)
	if app.Exists("id:browser-mini") {
		t.Fatal("the small view stays beside the browser")
	}
	if !fixture.Headless() {
		if got := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdEvaluate, BrowserID: tab, Function: read}).ResultJSON; got != `"mira@example.com"` {
			t.Fatalf("the page began anew: the field holds %s", got)
		}
	}
	app.Settle()
	app.Screenshot("browser-mini/02-browser")

	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:browser-mini", 5*time.Second)
	app.Press("id:browser-mini-close")
	app.WaitForGone("id:browser-mini", 5*time.Second)
	exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdResize, BrowserID: tab, Width: 390, Height: 844})
	app.Settle()
	if app.Exists("id:browser-mini") {
		t.Fatal("the closed view came back in the same turn")
	}

	if err := cl.AbortSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(15*time.Second, func() bool {
		return fixture.ReadState(app, func() bool {
			for _, s := range st.Sessions.Get() {
				if s.ID == session {
					return s.Status != protocol.SessionStatusRunning
				}
			}
			return false
		})
	})
	app.Settle()
	if len(app.QueryMounted(webView)) != 1 {
		t.Fatal("the page went with the turn, before the user could look at it")
	}
}

// plainPNG stands for the picture of a page, which only a real web view renders.
func plainPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 5))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	img.Set(4, 2, color.RGBA{R: 0x25, G: 0x63, B: 0xeb, A: 0xff})
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
