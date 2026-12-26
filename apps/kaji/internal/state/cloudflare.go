//go:build !js

package state

import (
	"errors"
	"net/http"

	"github.com/nsgo-dev/nsgo-cloudflare/session"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// cloudflareSecret names the API token in the device's keychain, the only place it is kept.
const cloudflareSecret = "cloudflare-token"

// CloudflareState is one window's page of the Cloudflare console. AppState.Cloudflare is nil in a browser, which Cloudflare's API does not answer.
type CloudflareState struct {
	// Login is who is signed in, shared by the windows of the app.
	Login *CloudflareLogin
	// Open shows the page over the window.
	Open *core.Signal[bool]
	// Service and Account are the IDs of the service and the account the console shows, kept for the next time.
	Service, Account *core.Signal[string]

	leaver CloudflareLeaver
}

// CloudflareLeaver knows what the page would lose by closing, such as text not saved or a file on its way, and asks about it. The library's console.Leaver is one.
type CloudflareLeaver interface {
	Unsaved() bool
	// Ask runs leave, at once when nothing would be lost, and otherwise once the user agrees.
	Ask(leave func())
}

func (s *AppState) initCloudflare(cx *core.Scope) {
	login := s.opts.Cloudflare
	if login == nil {
		login = newCloudflareLogin(cx, s.opts.CloudflareHTTP, cx.Secrets())
	}
	service := core.NewPersisted(cx, "kaji.cloudflare.service", "", core.PersistOptions{})
	account := core.NewPersisted(cx, "kaji.cloudflare.account", "", core.PersistOptions{})
	c := &CloudflareState{Login: login, Open: core.NewSignal(cx, false), Service: core.NewSignal(cx, service.GetUntracked()), Account: core.NewSignal(cx, account.GetUntracked())}
	// A place that could not be saved costs a click the next time.
	cx.Effect(func() { _ = service.Set(c.Service.Get()) })
	cx.Effect(func() { _ = account.Set(c.Account.Get()) })
	s.Cloudflare = c
}

// Show opens the page. The keychain is read the first time, not as the app starts: it may ask the user, who may never use this page.
func (c *CloudflareState) Show() {
	c.Login.restore()
	c.Open.Set(true)
}

// Asks has leaver asked before the page closes, while cx, the page's scope, lives.
func (c *CloudflareState) Asks(cx *core.Scope, leaver CloudflareLeaver) {
	c.leaver = leaver
	cx.Cleanup(func() {
		if c.leaver == leaver {
			c.leaver = nil
		}
	})
}

// Unsaved reports whether closing the page would lose something.
func (c *CloudflareState) Unsaved() bool { return c != nil && c.leaver != nil && c.leaver.Unsaved() }

// Leave closes the page and runs then, which shows what the user picked in a menu, the tray, the command center, a link, a notification or another app: the page would cover it. When the page would lose something the user is asked first, and neither happens if they stay. Only such a choice closes the page: Kaji also changes the destination and the workspace by itself, as for an agent's browser or a workspace that is ready.
func (c *CloudflareState) Leave(then func()) {
	if !c.Unsaved() {
		c.Close()
		then()
		return
	}
	c.leaver.Ask(func() {
		c.Close()
		then()
	})
}

// Close closes the page without asking, for one that was asked about already.
func (c *CloudflareState) Close() {
	if c != nil {
		c.Open.Set(false)
	}
}

// Showing reports whether the page shows (tracked).
func (c *CloudflareState) Showing() bool { return c != nil && c.Open.Get() }

// SignOut forgets the token, on every window, and the account of this one.
func (c *CloudflareState) SignOut() {
	c.Account.Set("")
	c.Login.signOut()
}

// Shared is what another window of the app starts with.
func (c *CloudflareState) Shared() *CloudflareLogin { return c.Login }

// CloudflareLogin is the Cloudflare user the app is signed in as.
type CloudflareLogin struct {
	// Session is nil while nobody is signed in.
	Session *core.Signal[*session.Session]
	// Loading holds the page back until the keychain has answered.
	Loading *core.Signal[bool]
	// Notice says what the keychain did not do.
	Notice *core.Signal[string]

	// Config is every session's, also that of a token on trial.
	Config session.Config

	scope    *core.Scope
	keychain keychain
	// read says that the keychain was asked for the token, and asked closes once the last thing asked of it is done.
	read  bool
	asked chan struct{}
}

// keychain is what the login uses of core.Secrets.
type keychain interface {
	Get(account string) (string, bool, error)
	Set(account, value string) error
	Delete(account string) error
}

func newCloudflareLogin(cx *core.Scope, client *http.Client, secrets keychain) *CloudflareLogin {
	return &CloudflareLogin{Session: core.NewSignal[*session.Session](cx, nil), Loading: core.NewSignal(cx, false), Notice: core.NewSignal(cx, ""), Config: session.Config{HTTPClient: client}, scope: cx, keychain: secrets}
}

// SignedIn shows the console as ses and keeps its token for the next launch.
func (l *CloudflareLogin) SignedIn(ses *session.Session, c session.Credentials) {
	l.Session.Set(ses)
	l.Notice.Set("")
	l.ask(func() error { return l.keychain.Set(cloudflareSecret, c.Token) }, func(err error) {
		if err != nil && l.Session.GetUntracked() == ses {
			l.Notice.Set(locales.CloudflareNotKept(l.scope, err.Error()))
		}
	})
}

func (l *CloudflareLogin) signOut() {
	l.Session.Set(nil)
	l.Notice.Set("")
	l.ask(func() error { return l.keychain.Delete(cloudflareSecret) }, func(err error) {
		// A device without a keychain kept nothing.
		if err != nil && !errors.Is(err, core.ErrSecretsUnavailable) && l.Session.GetUntracked() == nil {
			l.Notice.Set(locales.CloudflareNotForgotten(l.scope, err.Error()))
		}
	})
}

// restore signs in with the token in the keychain, once. A keychain that failed is asked again the next time.
func (l *CloudflareLogin) restore() {
	if l.read || l.Session.GetUntracked() != nil {
		return
	}
	l.read = true
	l.Loading.Set(true)
	l.Notice.Set("")
	var c session.Credentials
	l.ask(func() (err error) {
		c.Token, _, err = l.keychain.Get(cloudflareSecret)
		return err
	}, func(err error) {
		l.Loading.Set(false)
		if err == nil && c.Valid() {
			l.Session.Set(session.New(c, l.Config))
		}
		if err != nil && !errors.Is(err, core.ErrSecretsUnavailable) {
			l.read = false
			l.Notice.Set(locales.CloudflareNotRead(l.scope, err.Error()))
		}
	})
}

// ask runs work, which uses the keychain, on a goroutine, since it may wait for the user, and after what was asked before, so the keychain ends up with what the user did last. done runs on the engine's goroutine.
func (l *CloudflareLogin) ask(work func() error, done func(error)) {
	before, finished := l.asked, make(chan struct{})
	l.asked = finished
	go func() {
		defer close(finished)
		if before != nil {
			<-before
		}
		err := work()
		l.scope.Post(func() { done(err) })
	}()
}
