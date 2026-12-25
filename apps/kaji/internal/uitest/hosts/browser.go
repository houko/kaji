//go:build !js

package hosts

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/browserauto"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/browsertools"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BrowserToolsVisualAcceptance(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// Session browser tools are off by default and switched on in General settings.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-general")
	app.Press("id:settings-control")
	app.WaitFor("id:settings-browser-tools-switch", 3*time.Second)
	app.Press("id:settings-browser-tools-switch")
	app.Settle()
	app.Screenshot("browser-tools-settings")

	app.Key("mod+alt+6")
	app.WaitFor("id:pane-browser", 5*time.Second)
	app.WaitFor("id:browser-tab-1", 3*time.Second)
	app.Press("id:browser-new-tab-btn")
	app.WaitFor("id:browser-tab-2", 3*time.Second)

	// A session opens a background tab and sizes it like a phone through the daemon's browser tool broker.
	results := make(chan protocol.BrowserAutomationResponse, 2)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		opened := d.ExecuteBrowserTool(ctx, browsertools.ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: "http://127.0.0.1:5173"}})
		results <- opened
		if opened.OK {
			results <- d.ExecuteBrowserTool(ctx, browsertools.ExecuteInput{Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdResize, BrowserID: opened.Result.BrowserID, Width: 390, Height: 844}})
		}
	}()
	app.WaitFor("id:browser-tab-3", 10*time.Second)
	// The app answers each tool command on its UI goroutine, so the test keeps settling it while it waits: blocking here would leave the resize unanswered until the broker gives up on it.
	for answered := 0; answered < 2; {
		app.WaitUntil(20*time.Second, func() bool { return len(results) > 0 })
		if res := <-results; !res.OK {
			t.Fatalf("browser tool failed: %+v", res.Error)
		}
		answered++
	}
	app.Press("id:browser-tab-3")
	app.WaitFor("id:browser-viewport-reset", 3*time.Second)
	app.Settle()
	app.Screenshot("browser-tools-tabs")

	app.Press("id:browser-viewport-reset")
	app.WaitForGone("id:browser-viewport-reset", 3*time.Second)
}

const browserDemoPage = `<!doctype html><html><head><title>Demo</title></head><body>
<h1>Welcome</h1>
<label for="email">Email</label><input id="email" type="email">
<select id="plan" aria-label="Plan"><option value="free">Free</option><option value="pro">Pro</option></select>
<button id="go" onclick="console.log('clicked'); alert('Signing in'); document.getElementById('out').textContent = 'Signed in as ' + document.getElementById('email').value + ' on ' + document.getElementById('plan').value;">Sign in</button>
<p id="out"></p>
</body></html>`

func BrowserAutomationLivePage(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(browserDemoPage))
	}))
	defer page.Close()

	var opts []nsgotest.Option
	if nsgotest.Target() == "" {
		opts = append(opts, nsgotest.Environment(core.Environment{HasWebView: true}))
	}
	app, d := fixture.StartTestApp(t, 1280, 820, opts...)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.Key("mod+alt+6")
	app.WaitFor("id:browser-tab-1", 5*time.Second)

	// Tool calls block until the browser host answers, so they run beside the UI.
	exec := func(cmd protocol.BrowserAutomationCommand) protocol.BrowserAutomationResponse {
		t.Helper()
		ch := make(chan protocol.BrowserAutomationResponse, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			ch <- d.ExecuteBrowserTool(ctx, browsertools.ExecuteInput{Command: cmd, Timeout: 25 * time.Second})
		}()
		deadline := time.Now().Add(30 * time.Second)
		delay := 2 * time.Millisecond
		for time.Now().Before(deadline) {
			select {
			case res := <-ch:
				return res
			default:
				app.Settle()
				time.Sleep(delay)
				delay = fixture.NextPollDelay(delay, 20*time.Millisecond)
			}
		}
		t.Fatalf("%s did not answer", cmd.Command)
		return protocol.BrowserAutomationResponse{}
	}
	must := func(res protocol.BrowserAutomationResponse) *protocol.BrowserAutomationResult {
		t.Helper()
		if !res.OK {
			t.Fatalf("browser command failed: %+v", res.Error)
		}
		return res.Result
	}

	opened := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: page.URL}))
	tab := opened.BrowserID
	if nsgotest.Target() == "" {
		// Headless WebViews record their configuration. A native target runs the page and its JavaScript.
		selector := "id:browser-webview-" + tab
		app.WaitUntil(3*time.Second, func() bool { return len(app.QueryMounted(selector)) == 1 })
		mounted := app.QueryMounted(selector)[0]
		// The shown tab is the empty start page, and the background tab behind it still needs a viewport for its elements to be hit.
		if mounted.Frame.Size.Width == 0 || mounted.Frame.Size.Height == 0 {
			t.Fatalf("background tab web view is %vx%v behind the start page", mounted.Frame.Size.Width, mounted.Frame.Size.Height)
		}
		web := mounted.Web
		if web.Source.Src != page.URL {
			t.Fatalf("background tab source = %q, want %q", web.Source.Src, page.URL)
		}
		if web.InjectedJavaScriptBeforeContent != browserauto.RuntimeScript {
			t.Fatal("background tab is missing the browser automation runtime")
		}
		app.Press("id:browser-tab-2")
		app.WaitFor(selector, 3*time.Second)
		return
	}
	waited := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: tab, Text: "Welcome", TimeoutMs: 15000})
	if !waited.OK && waited.Error.Code == protocol.BrowserErrUnsupported {
		t.Skip("this target has no web view")
	}
	must(waited)

	snap := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: tab}))
	refFor := func(prefix string) string {
		for _, line := range strings.Split(snap.Snapshot, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, prefix) {
				if i := strings.Index(line, "ref=@e"); i >= 0 {
					return strings.TrimSuffix(line[i+4:], "]")
				}
			}
		}
		t.Fatalf("no %q ref in snapshot:\n%s", prefix, snap.Snapshot)
		return ""
	}
	email, plan, signIn := refFor(`- textbox "Email"`), refFor(`- combobox "Plan"`), refFor(`- button "Sign in"`)

	must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdFill, BrowserID: tab, Ref: email, Value: "demo@example.com"}))
	must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSelect, BrowserID: tab, Ref: plan, Value: "Pro"}))
	clicked := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: tab, Ref: signIn, Button: "middle"})
	must(clicked)
	clicked = exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: tab, Ref: signIn, Modifiers: []string{"Shift"}})
	must(clicked)
	if len(clicked.Dialogs) != 1 || clicked.Dialogs[0].Type != "alert" || clicked.Dialogs[0].Action != "accepted" {
		t.Fatalf("click should report the handled alert: %+v", clicked.Dialogs)
	}
	must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: tab, Text: "Signed in as demo@example.com on pro", TimeoutMs: 5000}))

	evaluated := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdEvaluate, BrowserID: tab, Ref: email, Function: "(el) => ({ title: document.title, value: el.value })"}))
	if evaluated.ResultJSON != `{"title":"Demo","value":"demo@example.com"}` {
		t.Fatalf("evaluate returned %s", evaluated.ResultJSON)
	}
	logs := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdLogs, BrowserID: tab}))
	if len(logs.Console) == 0 || logs.Console[len(logs.Console)-1].Message != "clicked" || len(logs.Network) == 0 {
		t.Fatalf("logs missing the click or the page load: %+v", logs)
	}
	stale := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: tab, Ref: "@e99"})
	if stale.OK || stale.Error.Code != protocol.BrowserErrStaleRef {
		t.Fatalf("unknown ref should be stale: %+v", stale)
	}

	app.Press("id:browser-tab-2")
	app.Settle()
	shot := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdScreenshot, BrowserID: tab}))
	if shot.Width == 0 || shot.Height == 0 || shot.DataBase64 == "" {
		t.Fatalf("empty screenshot: %+v", shot.Width)
	}
	app.Screenshot("browser-tools-live-page")

	must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNavigate, BrowserID: tab, URL: page.URL + "/second"}))
	must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdBack, BrowserID: tab}))
	closed := must(exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdCloseTab, BrowserID: tab}))
	if closed.BrowserID != tab {
		t.Fatalf("close_tab answered for %s", closed.BrowserID)
	}
	app.WaitForGone("id:browser-tab-2", 3*time.Second)
}
