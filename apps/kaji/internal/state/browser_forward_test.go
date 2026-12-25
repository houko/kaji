//go:build !js && !ios && !android

package state

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startBrowserPhone is a phone that shows its toasts.
func startBrowserPhone(t *testing.T) (*AppState, *nsgotest.App) {
	t.Helper()
	var phone *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phone = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return ui.Toasts{Toaster: phone.Toasts}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	return phone, app
}

// pairBrowserPhone pairs the phone with d, waits for the connection and returns the computer's entry.
func pairBrowserPhone(t *testing.T, phone *AppState, app *nsgotest.App, d *server.Daemon, preset protocol.AccessPreset, name string) HostEntry {
	t.Helper()
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: preset})
	if err != nil {
		t.Fatal(err)
	}
	gen := phone.ConnGen.GetUntracked()
	app.Post(func() {
		if err := phone.AddHostFromPairing(inv.Link, name); err != nil {
			t.Error(err)
		}
	})
	app.WaitUntil(10*time.Second, func() bool {
		return phone.ConnGen.GetUntracked() > gen && phone.ConnStatus.GetUntracked() == "connected"
	})
	host, ok := phone.savedHost(phone.ActiveHostID.GetUntracked())
	if !ok || host.Name != name {
		t.Fatalf("connected to %+v, want %s", host, name)
	}
	return host
}

func openBrowserTab(app *nsgotest.App, phone *AppState, rawURL string) string {
	var id string
	app.Post(func() { id = phone.Browser.OpenTab("ws", rawURL, true, false).ID })
	app.Settle()
	return id
}

func browserTabNow(t *testing.T, phone *AppState, id string) BrowserTab {
	t.Helper()
	tab, ok := phone.Browser.Tab(id)
	if !ok {
		t.Fatal("the tab is gone")
	}
	return tab
}

// fetchPage loads a tab's address as its web view does.
func fetchPage(rawURL string) (string, error) {
	hc := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := hc.Get(rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

// waitClosed waits until nothing listens at a tab's address. A process the daemon of the test starts at that moment holds a closed listener open until it runs its own program.
func waitClosed(t *testing.T, app *nsgotest.App, rawURL string) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool {
		c, err := net.DialTimeout("tcp", u.Host, time.Second)
		if err != nil {
			return true
		}
		_ = c.Close()
		return false
	})
}

func startDevServer(t *testing.T, body string) (page string, hits *atomic.Int32) {
	t.Helper()
	hits = &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, body+" "+r.URL.RequestURI())
	}))
	t.Cleanup(srv.Close)
	return strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), hits
}

// A server that listens on the computer's loopback address opens in the phone's browser through the phone's connection, under the address it has on the computer.
func TestBrowserReachesTheComputersLoopback(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startBrowserPhone(t)
	pairBrowserPhone(t, phone, app, d, protocol.PresetOwner, "Workstation")
	page, _ := startDevServer(t, "dev server")
	page += "/app?x=1"

	first := openBrowserTab(app, phone, "")
	app.Post(func() { phone.Browser.Navigate(first, page) })
	app.Settle()
	tab := browserTabNow(t, phone, first)
	if tab.URL != page || tab.SourceURL == page || !strings.HasPrefix(tab.SourceURL, "http://127.0.0.1:") {
		t.Fatalf("the tab shows %q and loads %q", tab.URL, tab.SourceURL)
	}
	forward := phone.Browser.forwards[first][0].browserForward
	load := func(when string) {
		t.Helper()
		if body, err := fetchPage(tab.SourceURL); err != nil || body != "dev server /app?x=1" {
			forward.failMu.Lock()
			defer forward.failMu.Unlock()
			t.Fatalf("%s: got %q, %v; the forward says %q", when, body, err, forward.failed)
		}
	}
	load("first load")
	for range 5 {
		load("on the same tunnel")
	}

	// What the web view reports is shown as the computer's address.
	app.Post(func() { phone.Browser.NoteNavigation(first, core.WebNavigation{URL: tab.SourceURL + "#top"}) })
	app.Settle()
	if got := browserTabNow(t, phone, first).URL; got != page+"#top" {
		t.Fatalf("the address shows %q", got)
	}

	if ip := forward.listener.Addr().(*net.TCPAddr).IP; !ip.IsLoopback() {
		t.Fatalf("the forward listens on %v", ip)
	}
	// The computer closes an idle tunnel, and iOS a suspended app's listeners.
	_ = forward.tunnel.Close()
	load("after the tunnel closed")
	app.Post(phone.Browser.relisten)
	app.Settle()
	tab = browserTabNow(t, phone, first)
	forward = phone.Browser.forwards[first][0].browserForward
	load("after listening again")

	// A port that another program took while the app was suspended is replaced.
	_ = forward.listener.Close()
	waitClosed(t, app, tab.SourceURL)
	taken, err := net.Listen("tcp4", forward.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	app.Post(phone.Browser.relisten)
	app.Settle()
	if moved := browserTabNow(t, phone, first); moved.SourceURL == tab.SourceURL || moved.URL != tab.URL {
		t.Fatalf("the tab shows %q and still loads %q", moved.URL, moved.SourceURL)
	}
	app.Post(func() { phone.Browser.Navigate(first, page) })
	app.Settle()
	tab = browserTabNow(t, phone, first)
	forward = phone.Browser.forwards[first][0].browserForward
	load("on another port")

	// Tabs on one port share it until the last of them closes.
	second := openBrowserTab(app, phone, page)
	if got := browserTabNow(t, phone, second).SourceURL; got != tab.SourceURL {
		t.Fatalf("a second tab loads %q, the first %q", got, tab.SourceURL)
	}
	app.Post(func() { phone.Browser.CloseTab(first) })
	app.Settle()
	load("with one tab left")
	app.Post(func() { phone.Browser.CloseTab(second) })
	app.Settle()
	waitClosed(t, app, tab.SourceURL)

	// Any other address loads as it is.
	if got := browserTabNow(t, phone, openBrowserTab(app, phone, "https://example.com/")); got.SourceURL != "https://example.com/" || len(phone.Browser.forwards) != 0 {
		t.Fatalf("a public page loads %q with %d forwards", got.SourceURL, len(phone.Browser.forwards))
	}
}

// Leaving a computer closes its ports, so nothing of its pages reaches the next one, and coming back opens them again.
func TestBrowserForwardsStayWithTheirComputer(t *testing.T) {
	studio, _ := startPairingDaemon(t)
	attic, _ := startPairingDaemon(t)
	phone, app := startBrowserPhone(t)
	home := pairBrowserPhone(t, phone, app, studio, protocol.PresetOwner, "Studio")
	page, hits := startDevServer(t, "studio")
	app.Post(func() { phone.BrowserURL.Set(page) })
	id := openBrowserTab(app, phone, page)
	before := browserTabNow(t, phone, id)
	if _, err := fetchPage(before.SourceURL); err != nil {
		t.Fatal(err)
	}

	pairBrowserPhone(t, phone, app, attic, protocol.PresetOwner, "Attic")
	if tab := browserTabNow(t, phone, id); !tab.Away || tab.SourceURL != "" || tab.URL != page {
		t.Fatalf("the tab of the other computer is %+v", tab)
	}
	waitClosed(t, app, before.SourceURL)
	if got := phone.BrowserURL.GetUntracked(); got != "" {
		t.Fatalf("the next workspace would open %q of the other computer", got)
	}
	stale, err := openBrowserForward(phone, home.ID, "localhost", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer stale.close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := stale.dial(ctx); !errors.Is(err, errForwardOffline) {
		t.Fatalf("a forward to the computer the phone left used the connection to another: %v", err)
	}

	home, _ = phone.savedHost(home.ID)
	was := hits.Load()
	go phone.ConnectHost(home)
	app.WaitUntil(10*time.Second, func() bool {
		tab, _ := phone.Browser.Tab(id)
		return !tab.Away && tab.SourceURL != ""
	})
	if body, err := fetchPage(browserTabNow(t, phone, id).SourceURL); err != nil || body != "studio /" || hits.Load() != was+1 {
		t.Fatalf("back on the computer: got %q, %v", body, err)
	}
}

// A device whose access does not include tunnels is told so and reaches nothing.
func TestBrowserForwardNeedsTunnelAccess(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startBrowserPhone(t)
	pairBrowserPhone(t, phone, app, d, protocol.PresetOperator, "Workstation")
	page, hits := startDevServer(t, "secret")
	id := openBrowserTab(app, phone, page)
	if body, err := fetchPage(browserTabNow(t, phone, id).SourceURL); err == nil {
		t.Fatalf("an operator's phone loaded %q", body)
	}
	app.WaitFor("text:/may not open pages that run on Workstation/", 5*time.Second)
	if hits.Load() != 0 {
		t.Fatal("the server was reached")
	}
}

func TestLoopbackName(t *testing.T) {
	for host, want := range map[string]bool{"localhost": true, "app.localhost": true, "127.0.0.1": true, "127.0.1.1": true, "::1": true, "0.0.0.0": true, "192.168.1.2": false, "example.com": false, "notlocalhost": false, "": false} {
		if got := loopbackName(host); got != want {
			t.Errorf("loopbackName(%q) = %v", host, got)
		}
	}
}
