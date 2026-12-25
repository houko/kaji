//go:build !js

package workspaces

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// BrowserConsole covers what a page writes to its console: the errors counted on the button while the console is closed, the messages in it, and the errors added to the message.
func BrowserConsole(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><title>Invoices</title><body style="font:16px sans-serif;margin:32px"><h1>Invoices</h1><p>Three invoices are open.</p>
<script>console.log("Loaded 3 invoices"); console.warn("The total is rounded"); setTimeout(() => { const invoice = undefined; invoice.total; }, 50)</script>`))
	}))
	t.Cleanup(page.Close)

	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	fixture.ShowToolPane(app, "browser")
	app.WaitFor("id:browser-url-input", 3*time.Second)
	app.Type("id:browser-url-input", page.URL)
	app.Press("id:browser-go-btn")
	app.WaitFor("id:browser-devtools-toggle", 5*time.Second)
	// Only a real web view runs the page.
	if fixture.Headless() {
		app.Press("id:browser-devtools-toggle")
		app.WaitFor("id:browser-devtools-drawer", 3*time.Second)
		app.Type("id:browser-devtools-input", "1+1")
		app.Press("id:browser-devtools-run")
		app.WaitFor("id:browser-devtools-drawer >> text:> 1+1", 3*time.Second)
		return
	}

	app.WaitFor("id:browser-console-errors >> text:1", 15*time.Second)
	app.Press("id:browser-devtools-toggle")
	app.WaitFor("id:browser-devtools-drawer >> text:Loaded 3 invoices", 5*time.Second)
	app.WaitFor("id:browser-console-warn >> text:The total is rounded", 3*time.Second)
	app.WaitFor("id:browser-console-error", 3*time.Second)
	app.Settle()
	app.Screenshot("browser-console/open")
	app.Press("id:browser-console-send")
	fixture.ShowDocument(app, "chat")
	app.WaitFor("text:/^Console of /", 5*time.Second)
	app.Settle()
	app.Screenshot("browser-console/composer")
}
