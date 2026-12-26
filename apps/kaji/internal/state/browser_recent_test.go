package state

import (
	"fmt"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func recentURLs(b *BrowserState, profile, query, current string) []string {
	var out []string
	for _, p := range b.RecentPages(profile, query, current) {
		out = append(out, p.URL)
	}
	return out
}

func TestRecentPagesAreWhereTheUserWent(t *testing.T) {
	_, b, id := newConsoleTestState(t)
	at := func(tab, url, title string) { b.NoteLoad(tab, core.WebNavigation{URL: url, Title: title}) }
	want := func(when, profile, query, current string, urls ...string) {
		t.Helper()
		if got := recentURLs(b, profile, query, current); !slices.Equal(got, urls) {
			t.Fatalf("%s the pages are %q, want %q", when, got, urls)
		}
	}
	const orders, docs, app = "http://localhost:3000/orders", "https://www.example.com/docs/", "https://app.example.org/"
	at(id, orders, "Orders")
	at(id, docs, "How to order")
	at(id, app, "")
	at(id, orders, "All orders")
	at(id, "about:blank", "")
	want("without a query", "", "", "", orders, app, docs)
	want("at a page", "", "", orders, app, docs)
	want("for the start of an address", "", "exam", "", docs, app)
	want("for a word of a title", "", "ORDER", "", orders, docs)
	want("for a whole address", "", "https://example.com/docs", "")
	if p := b.RecentPages("", "local", "")[0]; p.Name() != "All orders" || p.Address() != "localhost:3000/orders" {
		t.Fatalf("the page is %q at %q", p.Name(), p.Address())
	}

	at(id, "https://user:secret@example.net/", "")
	want("an address with a password", "", "example.net/", "", []string{}...)
	want("an address with a password, found by a part of it,", "", "le.net", "", "https://example.net/")

	at(b.OpenTab("ws-1", "", false, true).ID, "https://session.example/", "")
	want("a session's tab", "", "session", "")
	b.uses.Set(map[string]browserUse{"se-1": {tab: id}})
	at(id, "https://session.example/", "")
	want("a tab a session works in", "", "session", "")
	b.uses.Set(map[string]browserUse{})

	b.NoteFailure(id, &core.WebError{URL: "https://gone.example/", Message: "Not found"})
	want("a page that could not be loaded", "", "gone", "")

	b.ForgetPage(b.RecentPages("", "local", "")[0])
	want("a forgotten page", "", "local", "")

	work := b.OpenTabIn("work", "ws-1", "", false, false).ID
	at(work, docs, "Docs")
	want("in a profile", "work", "", "", docs)
	b.forgetPagesOf("work")
	want("once a profile is gone", "work", "", "")
	want("once another profile is gone", "", "docs", "", docs)

	for i := range recentPagesMax + 5 {
		at(id, fmt.Sprintf("https://many.example/%d", i), "")
	}
	if n := len(b.recent.GetUntracked()); n != recentPagesMax {
		t.Fatalf("%d pages are kept", n)
	}
	if n := len(b.RecentPages("", "", "")); n != recentPagesShown {
		t.Fatalf("%d pages are offered", n)
	}
}
