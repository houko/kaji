//go:build !js

package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func signedIn(app *nsgotest.App, profiles ...string) {
	app.Post(func() {
		app.WebDataStores = map[string][]core.WebCookie{}
		for _, p := range profiles {
			app.WebDataStores[p] = []core.WebCookie{{Name: "user", Value: "ana", Domain: "example.com", Path: "/"}}
		}
		app.WebCookies = []core.WebCookie{{Name: "user", Value: "ben", Domain: "example.com", Path: "/"}}
	})
}

// TestBrowserProfilesStayApart signs out of one profile and deletes another: what the rest holds stays, and so do their tabs.
func TestBrowserProfilesStayApart(t *testing.T) {
	s, app := startLinks(t, "local")
	b := s.Browser
	var work, client string
	var plain, inWork, inClient BrowserTab
	app.Post(func() {
		work, client = b.AddProfile("  Work \n account "), b.AddProfile("Client")
		plain = b.OpenTab("ws", "https://example.com/", true, false)
		inWork = b.OpenTabIn(work, "ws", "https://example.com/mail", true, false)
		inClient = b.OpenTabIn(client, "ws", "https://example.com/client", true, false)
		b.CloseTab(b.OpenTabIn(client, "ws", "https://example.com/closed", true, false).ID)
	})
	app.Settle()
	if got := core.Untracked(s.Scope, func() string { return b.ProfileName(work) }); got != "Work account" {
		t.Fatalf("the profile is named %q", got)
	}
	for name, fits := range map[string]bool{"": false, "  ": false, "client": false, "work  account": false, "default": false, "Shop": true} {
		if got := core.Untracked(s.Scope, func() bool { return b.ProfileNameFits("", name) }); got != fits {
			t.Errorf("%q fits: %v", name, got)
		}
	}

	signedIn(app, work, client)
	app.Post(func() { b.SignOut(work) })
	app.Settle()
	if len(app.WebDataStores[work]) != 0 || len(app.WebDataStores[client]) != 1 || len(app.WebCookies) != 1 {
		t.Fatalf("after signing out of one: %+v, default %+v", app.WebDataStores, app.WebCookies)
	}

	app.Post(func() { b.DeleteProfile(client) })
	app.Settle()
	if !slices.Equal(app.DeletedWebDataStores, []string{client}) || len(app.WebCookies) != 1 {
		t.Fatalf("deleted %v, default %+v", app.DeletedWebDataStores, app.WebCookies)
	}
	if got := core.Untracked(s.Scope, b.Profiles); len(got) != 1 || got[0].ID != work {
		t.Fatalf("the profiles are %+v", got)
	}
	if _, ok := b.Tab(inClient.ID); ok {
		t.Fatal("a tab of the deleted profile is open")
	}
	for _, id := range []string{plain.ID, inWork.ID} {
		if _, ok := b.Tab(id); !ok {
			t.Fatal("a tab of another profile closed")
		}
	}
	if core.Untracked(s.Scope, b.CanReopenTab) {
		t.Fatal("a page of the deleted profile can open again")
	}
}

// TestTabTakesAProfile loads the page of a tab in another profile and keeps the profile for the windows of the page and for a tab opened again.
func TestTabTakesAProfile(t *testing.T) {
	s, app := startLinks(t, "local")
	b := s.Browser
	var tab BrowserTab
	var work string
	app.Post(func() {
		work = b.AddProfile("Work")
		tab = b.OpenTab("ws", "https://example.com/", true, false)
		b.NoteNavigation(tab.ID, core.WebNavigation{URL: "https://example.com/inbox", CanGoBack: true})
		b.UseProfile(tab.ID, work)
	})
	app.Settle()
	if got, _ := b.Tab(tab.ID); got.Profile != work || got.SourceURL != "https://example.com/inbox" || got.CanGoBack {
		t.Fatalf("the tab is %+v", got)
	}
	app.Post(func() {
		b.OpenWindow(tab.ID, core.WebWindowRequest{URL: "https://example.com/letter", UserInitiated: true})
	})
	app.Settle()
	letter := b.Tabs.GetUntracked()[1]
	if letter.Profile != work {
		t.Fatalf("the window of the page is %+v", letter)
	}
	app.Post(func() { b.CloseTab(letter.ID); b.ReopenTab() })
	app.Settle()
	if got := b.Tabs.GetUntracked()[1]; got.URL != letter.URL || got.Profile != work {
		t.Fatalf("the tab opened again is %+v", got)
	}
}

// TestProfileDeletionEnds tries a deletion again that the end of the app cut off, and brings a profile back whose data stays.
func TestProfileDeletionEnds(t *testing.T) {
	saved := nsgotest.Storage(map[string]string{"app.locale": "en", "kaji.browserProfiles": `{"version":0,"value":[{"id":"p1","name":"Work","leaving":true},{"id":"p2","name":"Client"}]}`})
	s, app := startLinks(t, "local", saved)
	app.Settle()
	if got := core.Untracked(s.Scope, s.Browser.Profiles); len(got) != 1 || got[0].ID != "p2" || !slices.Equal(app.DeletedWebDataStores, []string{"p1"}) {
		t.Fatalf("the profiles are %+v, deleted %v", got, app.DeletedWebDataStores)
	}

	// Here the web view keeps no profiles, so the deletion fails.
	s, app = startLinks(t, "local", saved, nsgotest.Environment(core.Environment{HasWebView: true}))
	app.Settle()
	if got := core.Untracked(s.Scope, s.Browser.Profiles); len(got) != 2 {
		t.Fatalf("the profiles are %+v", got)
	}
	app.WaitFor("text:/^Could not delete the profile Work: /", 3e9)
}
