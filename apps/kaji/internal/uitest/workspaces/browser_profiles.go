//go:build !js

package workspaces

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// startShop serves a page that says who is signed in, which a cookie keeps. seen is the last one it was asked as.
func startShop(t *testing.T) (url string, seen *atomic.Value) {
	t.Helper()
	seen = &atomic.Value{}
	seen.Store("")
	mux := http.NewServeMux()
	mux.HandleFunc("/sign-in/{name}", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "user", Value: r.PathValue("name"), Path: "/", MaxAge: 3600})
		http.Redirect(w, r, "/", http.StatusFound)
	})
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		who, title := "nobody", "Sign in to see your orders"
		if c, err := r.Cookie("user"); err == nil {
			who, title = c.Value, "Orders of "+c.Value
		}
		seen.Store(who)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, `<!doctype html><title>Shop</title><style>body{font:15px system-ui;margin:36px;color:#223}</style><h1>%s</h1><p>Signed in: %s</p>`, html.EscapeString(title), html.EscapeString(who))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, seen
}

// BrowserProfiles signs in to one site as two people, each in a profile of its own, signs one of them out and deletes the profile: the other one stays signed in.
func BrowserProfiles(t *testing.T) {
	shop, seen := startShop(t)
	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	fixture.ShowToolPane(app, "browser")
	app.WaitFor("id:browser-url-input", 3*time.Second)
	visit := func(path string) {
		t.Helper()
		app.Clear("id:browser-url-input")
		app.Type("id:browser-url-input", shop+path)
		app.Press("id:browser-go-btn")
	}
	// Only a real web view asks the site.
	as := func(who string) {
		t.Helper()
		if fixture.Headless() {
			return
		}
		app.WaitUntil(15*time.Second, func() bool { return seen.Load() == who })
		app.Settle()
	}
	store := func() string { return pageView(app.FindMounted("id:browser-tab-stack")).Web.DataStore }
	choose := func(item string) {
		t.Helper()
		app.Press("id:browser-profile")
		app.WaitFor(item, 3*time.Second)
		app.Press(item)
	}

	visit("/sign-in/Ana")
	as("Ana")
	if got := store(); got != "" {
		t.Fatalf("a new page is in the profile %q", got)
	}

	choose("id:browser-profile-new")
	app.WaitFor("id:browser-profile-name-input", 3*time.Second)
	app.Type("id:browser-profile-name-input", "Work")
	app.Settle()
	app.Screenshot("browser-profiles/new")
	app.Press("id:browser-profile-name-submit")
	app.WaitForGone("id:browser-profile-name-input", 5*time.Second)
	as("nobody")
	work := store()
	if work == "" {
		t.Fatal("the page did not move to the new profile")
	}
	visit("/sign-in/Ben")
	as("Ben")

	// The first person is in a tab beside it.
	app.Press("id:browser-new-tab-btn")
	choose("id:browser-profile-default")
	visit("/")
	as("Ana")
	app.WaitFor("id:browser-tab-1 >> text:Work", 3*time.Second)
	app.Settle()
	pause()
	app.Screenshot("browser-profiles/default")
	app.Press("id:browser-tab-1")
	app.Settle()
	pause()
	app.Screenshot("browser-profiles/work")

	choose("id:browser-profile-sign-out")
	app.WaitFor("id:browser-profile-sign-out-confirm-run", 3*time.Second)
	app.Settle()
	app.Screenshot("browser-profiles/sign-out")
	app.Press("id:browser-profile-sign-out-confirm-run")
	app.WaitFor("text:Signed out of all sites in Work", 10*time.Second)
	as("nobody")
	fixture.ExpireToasts(app)

	choose("id:browser-profile-delete")
	app.WaitFor("id:browser-profile-delete-confirm-run", 3*time.Second)
	app.Settle()
	app.Screenshot("browser-profiles/delete")
	app.Press("id:browser-profile-delete-confirm-run")
	app.WaitFor("text:Deleted the profile Work", 15*time.Second)
	app.WaitForGone("id:browser-tab-1", 3*time.Second)
	fixture.ExpireToasts(app)
	if fixture.Headless() && (len(app.DeletedWebDataStores) != 1 || app.DeletedWebDataStores[0] != work) {
		t.Fatalf("deleted %v, want %s", app.DeletedWebDataStores, work)
	}
	seen.Store("")
	visit("/?again")
	as("Ana")
	if got := store(); got != "" {
		t.Fatalf("the page that stayed is in the profile %q", got)
	}
}

// pause lets the platform draw a page, which no view of the app tells.
func pause() {
	if !fixture.Headless() {
		time.Sleep(time.Second)
	}
}

// BrowserProfilesPhone makes a profile from the browser's menu on a phone.
func BrowserProfilesPhone(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-browser", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-browser")
	app.Press("id:contact-pane-browser")
	menu := func() {
		t.Helper()
		app.WaitFor("id:browser-more", 5*time.Second)
		app.Press("id:browser-more")
		app.WaitFor("id:browser-profile", 3*time.Second)
		app.Press("id:browser-profile")
		app.WaitFor("id:browser-profile-default", 3*time.Second)
	}
	menu()
	app.Press("id:browser-profile-new")
	app.WaitFor("id:browser-profile-name-input", 3*time.Second)
	app.Type("id:browser-profile-name-input", "Work")
	app.Press("id:browser-profile-name-submit")
	app.WaitForGone("id:browser-profile-name-input", 5*time.Second)
	menu()
	app.WaitFor("text:Work", 3*time.Second)
	app.WaitFor("id:browser-profile-delete", 3*time.Second)
	app.Settle()
	app.Screenshot("browser-profiles/phone")
	app.Press("id:browser-profile-delete")
	app.WaitFor("id:browser-profile-delete-confirm-run", 3*time.Second)
	app.Press("id:browser-profile-delete-confirm-run")
	app.WaitFor("text:Deleted the profile Work", 10*time.Second)
}
