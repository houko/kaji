//go:build !js

package state

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-cloudflare/cftest"
	"github.com/nsgo-dev/nsgo-cloudflare/session"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// lockedKeychain waits before each change while it is held, as a system that asks the user does, and fails with err when set.
type lockedKeychain struct {
	held  sync.Mutex
	mu    sync.Mutex
	token string
	err   error
	reads int
}

func (k *lockedKeychain) Get(string) (string, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.reads++
	return k.token, k.token != "", k.err
}

func (k *lockedKeychain) Set(_, value string) error { return k.change(value) }
func (k *lockedKeychain) Delete(string) error       { return k.change("") }

func (k *lockedKeychain) change(value string) error {
	k.held.Lock()
	defer k.held.Unlock()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.err == nil {
		k.token = value
	}
	return k.err
}

func (k *lockedKeychain) kept() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.token
}

func (k *lockedKeychain) readCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.reads
}

func (k *lockedKeychain) fail(err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.err = err
}

// startCloudflare runs a window over keychain, or over the test's own when nil.
func startCloudflare(t *testing.T, fake *cftest.Server, keychain *lockedKeychain, opts ...nsgotest.Option) (*nsgotest.App, *AppState) {
	t.Helper()
	var s *AppState
	client := fake.Session().HTTPClient()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		boot := BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true, CloudflareHTTP: client}
		if keychain != nil {
			boot.Cloudflare = newCloudflareLogin(cx, client, keychain)
		}
		s = NewAppState(cx, boot)
		return core.View{}
	}, opts...)
	return app, s
}

func signInCloudflare(t *testing.T, app *nsgotest.App, s *AppState) {
	t.Helper()
	login, c := s.Cloudflare.Login, session.Credentials{Token: cftest.Token}
	app.Post(func() { login.SignedIn(session.New(c, login.Config), c) })
	app.Settle()
}

func signedInToCloudflare(s *AppState) bool { return s.Cloudflare.Login.Session.GetUntracked() != nil }

func TestCloudflareKeepsTokenInKeychainOnly(t *testing.T) {
	app, s := startCloudflare(t, cftest.Demo(), nil)
	app.Post(s.Cloudflare.Show)
	app.WaitUntil(5*time.Second, func() bool { return !s.Cloudflare.Login.Loading.GetUntracked() })
	if signedInToCloudflare(s) || s.Cloudflare.Login.Notice.GetUntracked() != "" {
		t.Fatal("an empty keychain signed in or was reported as broken")
	}
	signInCloudflare(t, app, s)
	app.Post(func() { s.Cloudflare.Service.Set("dns"); s.Cloudflare.Account.Set(cftest.AccountID) })
	kept := func() string { v, _, _ := s.Scope.Secrets().Get(cloudflareSecret); return v }
	app.WaitUntil(5*time.Second, func() bool { return kept() == cftest.Token })

	stored := app.Storage()
	for _, key := range stored.Keys() {
		if v, _ := stored.GetItem(key); strings.Contains(v, cftest.Token) {
			t.Errorf("storage keeps the token in %q", key)
		}
	}
	if v, _ := stored.GetItem("kaji.cloudflare.service"); !strings.Contains(v, "dns") {
		t.Errorf("the service was not kept: %q", v)
	}

	app.Post(s.Cloudflare.SignOut)
	app.WaitUntil(5*time.Second, func() bool { return kept() == "" })
	if signedInToCloudflare(s) || s.Cloudflare.Account.GetUntracked() != "" {
		t.Fatal("signing out left the session or its account")
	}
}

func TestCloudflareReadsKeychainOnFirstOpening(t *testing.T) {
	keychain := &lockedKeychain{token: cftest.Token, err: errors.New("the user said no")}
	app, s := startCloudflare(t, cftest.Demo(), keychain)
	app.Settle()
	if keychain.readCount() != 0 {
		t.Fatal("the keychain was read as the app started")
	}
	app.Post(s.Cloudflare.Show)
	app.WaitUntil(5*time.Second, func() bool { return s.Cloudflare.Login.Notice.GetUntracked() != "" })
	if signedInToCloudflare(s) || !s.Cloudflare.Showing() {
		t.Fatal("a keychain that failed signed in or kept the page away")
	}
	// The next opening asks again, and those after it do not.
	keychain.fail(nil)
	app.Post(s.Cloudflare.Close)
	app.Post(s.Cloudflare.Show)
	app.WaitUntil(5*time.Second, func() bool { return signedInToCloudflare(s) })
	app.Post(s.Cloudflare.Show)
	app.Settle()
	if keychain.readCount() != 2 || s.Cloudflare.Login.Notice.GetUntracked() != "" {
		t.Fatalf("%d reads, notice %q", keychain.readCount(), s.Cloudflare.Login.Notice.GetUntracked())
	}
}

func TestCloudflareWithoutKeychain(t *testing.T) {
	keychain := &lockedKeychain{err: core.ErrSecretsUnavailable}
	app, s := startCloudflare(t, cftest.Demo(), keychain)
	notice := s.Cloudflare.Login.Notice.GetUntracked
	app.Post(s.Cloudflare.Show)
	app.WaitUntil(5*time.Second, func() bool { return !s.Cloudflare.Login.Loading.GetUntracked() })
	if notice() != "" {
		t.Fatalf("opening the page says %q", notice())
	}
	signInCloudflare(t, app, s)
	app.WaitUntil(5*time.Second, func() bool { return notice() != "" })
	if !signedInToCloudflare(s) || strings.Contains(notice(), cftest.Token) {
		t.Fatalf("not signed in, or the notice shows the token: %q", notice())
	}
	app.Post(s.Cloudflare.SignOut)
	app.Settle()
	<-s.Cloudflare.Login.asked
	app.Settle()
	if signedInToCloudflare(s) || notice() != "" {
		t.Fatalf("signing out says %q", notice())
	}
}

func TestCloudflareSignOutWhileTokenIsWritten(t *testing.T) {
	keychain := &lockedKeychain{}
	app, s := startCloudflare(t, cftest.Demo(), keychain)
	keychain.held.Lock()
	signInCloudflare(t, app, s)
	app.Post(s.Cloudflare.SignOut)
	app.Settle()
	if signedInToCloudflare(s) {
		t.Fatal("signing out waits for the keychain")
	}
	keychain.held.Unlock()
	<-s.Cloudflare.Login.asked
	if keychain.kept() != "" {
		t.Fatal("the token was written after it was deleted")
	}

	// A token the keychain does not delete would sign in again, so the page says so.
	signInCloudflare(t, app, s)
	<-s.Cloudflare.Login.asked
	keychain.fail(errors.New("locked"))
	app.Post(s.Cloudflare.SignOut)
	app.WaitUntil(5*time.Second, func() bool { return strings.Contains(s.Cloudflare.Login.Notice.GetUntracked(), "locked") })
}

// TestCloudflareWindowsShareLogin signs out in one window for both, while each keeps a page of its own.
func TestCloudflareWindowsShareLogin(t *testing.T) {
	var first, second *AppState
	client := cftest.Demo().Session().HTTPClient()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		first = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true, CloudflareHTTP: client})
		second = NewAppState(cx.Child(), BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true, Tailnet: first.Tailnet, Cloudflare: first.Cloudflare.Shared()})
		return core.View{}
	})
	app.Post(first.Cloudflare.Show)
	app.WaitUntil(5*time.Second, func() bool { return !first.Cloudflare.Login.Loading.GetUntracked() })
	if second.Cloudflare.Showing() {
		t.Error("the page opened in both windows")
	}
	signInCloudflare(t, app, first)
	if !signedInToCloudflare(second) {
		t.Fatal("the other window is not signed in")
	}
	app.Post(second.Cloudflare.SignOut)
	app.Settle()
	if signedInToCloudflare(first) {
		t.Fatal("the other window is still signed in")
	}
}

// TestCloudflareStaysWhileKajiNavigates changes the place under the page without the user, who may have typed something in the console.
func TestCloudflareStaysWhileKajiNavigates(t *testing.T) {
	app, s := startCloudflare(t, cftest.Demo(), nil)
	app.Post(func() { s.ActiveNav.Set(NavHome); s.Cloudflare.Show() })
	app.Settle()
	for _, change := range []struct {
		name string
		do   func()
	}{
		{"an agent's browser command", func() { s.Browser.revealBrowserPane(BrowserTab{ID: "tab", WorkspaceID: "one"}) }},
		{"a workspace that is ready", func() { s.SelectWorkspace("two") }},
	} {
		app.Post(change.do)
		app.Settle()
		if !s.Cloudflare.Showing() {
			t.Fatalf("%s closed the page", change.name)
		}
	}
	if s.ActiveNav.GetUntracked() != NavWorkspace || s.SelectedWorkspaceID.GetUntracked() != "two" {
		t.Error("the place under the page did not change")
	}
	app.Post(func() { s.CompactLayout.Set(true) })
	app.Settle()
	if !s.Cloudflare.Showing() {
		t.Error("another layout closed the page")
	}
}

// fakeLeaver holds something unsaved and keeps the question until the test answers it.
type fakeLeaver struct{ agree func() }

func (l *fakeLeaver) Unsaved() bool    { return true }
func (l *fakeLeaver) Ask(leave func()) { l.agree = leave }

// TestCloudflareAsksBeforeUnsavedIsLost picks another place while the console holds something unsaved.
func TestCloudflareAsksBeforeUnsavedIsLost(t *testing.T) {
	app, s := startCloudflare(t, cftest.Demo(), nil)
	c, left := s.Cloudflare, 0
	leave := func() { c.Leave(func() { left++ }) }
	app.Post(c.Show)
	app.Post(leave)
	app.Settle()
	if left != 1 || c.Showing() {
		t.Fatalf("a page with nothing to lose: left %d times, showing %v", left, c.Showing())
	}

	leaver := &fakeLeaver{}
	page := s.Scope.Child()
	app.Post(func() { c.Show(); c.Asks(page, leaver); leave() })
	app.Settle()
	if left != 1 || !c.Showing() || !c.Unsaved() || leaver.agree == nil {
		t.Fatalf("unsaved text: left %d times, showing %v", left, c.Showing())
	}
	app.Post(func() { leaver.agree() })
	app.Settle()
	if left != 2 || c.Showing() {
		t.Fatalf("once the user agreed: left %d times, showing %v", left, c.Showing())
	}

	// A page that is gone holds nothing any more.
	app.Post(page.Dispose)
	app.Settle()
	if c.Unsaved() {
		t.Error("a closed page still holds something")
	}
}

// TestCloudflareClosesForShare sends what another app shared: its chat comes out from under the page.
func TestCloudflareClosesForShare(t *testing.T) {
	s, _ := newShareTestState(t, mapBackend{}, t.TempDir())
	s.Cloudflare = &CloudflareState{Open: core.NewSignal(s.Scope, true)}
	s.Shares.Receive([]core.SharedItem{{Text: "Triage this report", MIME: "text/plain"}})
	if !s.Cloudflare.Open.GetUntracked() {
		t.Fatal("the share sheet closed the page it shows over")
	}
	s.Shares.Send(s.Shares.Current().ID, ShareTarget{HostID: "local", SessionID: "se-1"}, "Triage this report", nil)
	if s.Cloudflare.Open.GetUntracked() {
		t.Error("the page covers the chat the share went to")
	}
}
