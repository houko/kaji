//go:build !js

package hosts

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/browsertools"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const linksPage = `<!doctype html><html><head><title>Orders</title><style>body{font:15px system-ui;margin:36px;color:#223}h1{font-size:24px}a{display:block;margin:14px 0;color:#2456c7}</style></head><body>
<h1>Orders</h1><p>3 orders are ready to ship.</p>
<a href="/order/1042" target="_blank">Order 1042</a>
<a href="/orders.csv">Save as CSV</a>
<a href="/labels.zip">Save the shipping labels</a>
</body></html>`

const linksCSV = "order,total\n1042,18.00\n1043,42.50\n"

// startOrders serves a page with a link that asks for a new window and two that give a file. The second file is only sent whole once finish is closed.
func startOrders(t *testing.T, finish <-chan struct{}) string {
	t.Helper()
	give := func(w http.ResponseWriter, name string) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	mux := http.NewServeMux()
	page := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(body))
		}
	}
	mux.HandleFunc("/{$}", page(linksPage))
	mux.HandleFunc("/order/1042", page("<!doctype html><title>Order 1042</title><body style='font:15px system-ui;margin:36px'><h1>Order 1042</h1><p>18.00, ready to ship.</p>"))
	mux.HandleFunc("/orders.csv", func(w http.ResponseWriter, _ *http.Request) {
		give(w, "orders.csv")
		_, _ = w.Write([]byte(linksCSV))
	})
	mux.HandleFunc("/labels.zip", func(w http.ResponseWriter, r *http.Request) {
		give(w, "labels.zip")
		_, _ = w.Write(make([]byte, 4096))
		w.(http.Flusher).Flush()
		select {
		case <-finish:
			_, _ = w.Write(make([]byte, 4096))
		case <-r.Context().Done():
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
}

// seedLinks is the home of a daemon with a session whose reply links a page of that computer and one of the web.
func seedLinks(t *testing.T, page string) string {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "storefront-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.SaveProject(protocol.Project{ID: "proj-shop", Name: "Shop", Path: dir}))
	must(st.SaveWorkspace(protocol.Workspace{ID: "ws-orders", ProjectID: "proj-shop", Title: "Orders page", Cwd: dir}))
	must(st.SaveSession(protocol.SessionSnapshot{ID: "se-orders", WorkspaceID: "ws-orders", ProjectID: "proj-shop", Cwd: dir, Title: "Build the orders page", Provider: "claude", Model: "claude-opus-5-5", Status: protocol.SessionStatusIdle}))
	for _, it := range []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, Text: "Build the orders page and start it."},
		{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("The orders page is running:\n\n[Open the preview](%s)\n\nIt follows this guide:\n\n[Table guide](https://example.com/tables)", page)},
	} {
		must(st.AppendTimelineRow("se-orders", 0, it))
	}
	return home
}

// BrowserLinks opens links of a session that runs on another computer: a page of that computer opens in Kaji's browser, one of the web in the system's, and the menu of a link offers the other. In the page, a link for a new window gets a tab, and a file goes to the downloads folder and stays closed.
func BrowserLinks(t *testing.T) {
	finish := make(chan struct{})
	page := startOrders(t, finish)
	local := fixture.StartTestDaemon(t)
	remote, err := server.Start(server.Options{HomeDir: seedLinks(t, page), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { remote.Close() })
	downloads := filepath.Join(t.TempDir(), "Downloads")
	opts := []nsgotest.Option{nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil), nsgotest.UserDirs(map[core.StandardDir]string{core.DownloadsDir: downloads})}
	if fixture.Headless() {
		opts = append(opts, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, HasWebView: true}))
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, opts...)
	app.Post(func() { st.ConnectHost(state.HostEntry{ID: "studio", Name: "Build machine", URL: remote.WSURL()}) })
	app.WaitFor("id:ws-row-ws-orders", 15*time.Second)
	app.Press("id:ws-row-ws-orders")
	app.WaitFor("text:/^Table guide$/", 10*time.Second)
	app.Settle()
	// Inside the first letters of a line that starts with a link.
	linkStart := core.Point{X: 6, Y: 9}
	chat := func() {
		t.Helper()
		app.Post(func() { st.ActivePane.Set(state.PaneChat) })
		app.WaitFor("text:/^Table guide$/", 5*time.Second)
	}
	tabs := func() []state.BrowserTab {
		return fixture.ReadState(app, func() []state.BrowserTab { return slices.Clone(st.Browser.Tabs.GetUntracked()) })
	}

	app.PressAt("text:/^Open the preview$/", linkStart)
	app.WaitFor("id:pane-browser", 5*time.Second)
	if got := tabs(); len(got) != 1 || strings.TrimSuffix(got[0].URL, "/") != page || got[0].HostID != "studio" {
		t.Fatalf("the page of the build machine opened as %+v", got)
	}
	first := "id:browser-webview-" + tabs()[0].ID
	if !fixture.Headless() {
		browserLinksInAPage(t, app, st, remote, downloads, finish)
		return
	}
	if len(app.OpenedURLs) != 0 {
		t.Fatalf("this computer's browser was asked for %v", app.OpenedURLs)
	}

	chat()
	app.PressAt("text:/^Table guide$/", linkStart)
	app.WaitUntil(3*time.Second, func() bool { return slices.Equal(app.OpenedURLs, []string{"https://example.com/tables"}) })
	app.RightClickAt("text:/^Open the preview$/", linkStart)
	app.ChoosePopup("Open in the system browser")
	app.WaitUntil(3*time.Second, func() bool { return len(app.OpenedURLs) == 2 && app.OpenedURLs[1] == page })
	app.RightClickAt("text:/^Table guide$/", linkStart)
	app.ChoosePopup("Open in Kaji's browser")
	app.WaitFor("id:pane-browser", 5*time.Second)
	if got := tabs(); len(got) != 2 || got[1].URL != "https://example.com/tables" {
		t.Fatalf("the guide opened as %+v", got)
	}

	// The page asks to keep the same file twice.
	for i, name := range []string{"orders.csv", "orders (2).csv"} {
		id := app.StartWebDownload(first, core.WebDownloadRequest{URL: page + "/orders.csv", SuggestedFilename: "orders.csv"}, []byte(linksCSV))
		app.WaitFor("id:browser-download-take-"+id, 3*time.Second)
		app.WaitFor("text:Downloaded "+name, 3*time.Second)
		if got, err := os.ReadFile(filepath.Join(downloads, name)); err != nil || string(got) != linksCSV {
			t.Fatalf("download %d holds %q: %v", i, got, err)
		}
		app.Press("id:browser-download-take-" + id)
		app.WaitUntil(3*time.Second, func() bool { return len(app.RevealedFiles) == i+1 })
		if got := app.RevealedFiles[i]; got != filepath.Join(downloads, name) {
			t.Fatalf("the file manager showed %q", got)
		}
		app.Press("id:browser-download-remove-" + id)
		app.WaitForGone("id:browser-download-"+id, 3*time.Second)
	}
	if len(app.OpenedURLs) != 2 {
		t.Fatalf("a download opened something: %v", app.OpenedURLs)
	}
	if got, err := os.ReadDir(downloads); err != nil || len(got) != 2 {
		t.Fatalf("taking downloads off the list left %d files: %v", len(got), err)
	}
}

// browserLinksInAPage presses the links of a page that really runs.
func browserLinksInAPage(t *testing.T, app *nsgotest.App, st *state.AppState, remote *server.Daemon, downloads string, finish chan struct{}) {
	run := func(cmd protocol.BrowserAutomationCommand) *protocol.BrowserAutomationResult {
		t.Helper()
		ch := make(chan protocol.BrowserAutomationResponse, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			ch <- remote.ExecuteBrowserTool(ctx, browsertools.ExecuteInput{Command: cmd, Timeout: 25 * time.Second})
		}()
		var res protocol.BrowserAutomationResponse
		app.WaitUntil(35*time.Second, func() bool {
			select {
			case res = <-ch:
				return true
			default:
				return false
			}
		})
		if !res.OK {
			t.Fatalf("%s failed: %+v", cmd.Command, res.Error)
		}
		return res.Result
	}
	tab := fixture.ReadState(app, func() string { return st.Browser.Tabs.GetUntracked()[0].ID })
	run(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: tab, Text: "3 orders are ready", TimeoutMs: 15000})
	app.Settle()
	app.Screenshot("browser-links/after-page")
	press := func(link string) {
		t.Helper()
		snap := run(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: tab}).Snapshot
		_, rest, ok := strings.Cut(snap, `- link "`+link+`"`)
		_, rest, found := strings.Cut(rest, "ref=")
		ref, _, end := strings.Cut(rest, "]")
		if !ok || !found || !end {
			t.Fatalf("no link %q in\n%s", link, snap)
		}
		run(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: tab, Ref: ref})
	}

	press("Save as CSV")
	app.WaitFor("text:Downloaded orders.csv", 15*time.Second)
	if got, err := os.ReadFile(filepath.Join(downloads, "orders.csv")); err != nil || string(got) != linksCSV {
		t.Fatalf("the download holds %q: %v", got, err)
	}
	if runtime.GOOS == "darwin" {
		// Gatekeeper checks what carries this mark, which WebKit sets, before it first runs.
		mark, err := exec.Command("/usr/bin/xattr", "-p", "com.apple.quarantine", filepath.Join(downloads, "orders.csv")).CombinedOutput()
		if err != nil {
			t.Fatalf("the download is not marked as one: %s", mark)
		}
	}
	fixture.ExpireToasts(app)

	// The file is still on its way while the user looks at the conversation.
	press("Save the shipping labels")
	app.WaitFor("text:labels.zip", 15*time.Second)
	app.Settle()
	app.Screenshot("browser-links/after-downloads")
	app.Post(func() { st.ActivePane.Set(state.PaneChat) })
	app.WaitFor("text:/^Table guide$/", 5*time.Second)
	if app.Exists("id:browser-downloads") {
		t.Fatal("the browser still shows beside the conversation")
	}
	close(finish)
	app.WaitFor("text:Downloaded labels.zip", 15*time.Second)
	if got, err := os.Stat(filepath.Join(downloads, "labels.zip")); err != nil || got.Size() != 8192 {
		t.Fatalf("the labels are incomplete: %v %v", got, err)
	}
	fixture.ExpireToasts(app)

	app.Post(func() { st.ActivePane.Set(state.PaneBrowser) })
	run(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: tab, Text: "3 orders are ready", TimeoutMs: 15000})
	press("Order 1042")
	app.WaitUntil(15*time.Second, func() bool {
		return fixture.ReadState(app, func() bool {
			tabs := st.Browser.Tabs.GetUntracked()
			return len(tabs) == 2 && strings.HasPrefix(tabs[1].URL, "http://localhost:") && strings.HasSuffix(tabs[1].URL, "/order/1042") && tabs[1].Title == "Order 1042" && st.Browser.Active.GetUntracked()["ws-orders"] == tabs[1].ID
		})
	})
	app.Settle()
	app.Screenshot("browser-links/after-new-tab")
}
