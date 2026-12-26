package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestAFailedLoadReachesTheCommandThatWaits(t *testing.T) {
	_, b, id := newConsoleTestState(t)
	const page = "http://localhost:3000/orders"
	tab := func() BrowserTab {
		t.Helper()
		got, ok := b.Tab(id)
		if !ok {
			t.Fatal("the tab is gone")
		}
		return got
	}
	loaded := b.addLoadWaiter(id)
	b.NoteLoad(id, core.WebNavigation{URL: "http://localhost:3000/invoices", Title: "Invoices"})
	if err := <-loaded; err != nil {
		t.Fatalf("a page that loaded reports %v", err)
	}

	failed := b.addLoadWaiter(id)
	b.NoteNavigation(id, core.WebNavigation{URL: page, Loading: true})
	b.NoteFailure(id, &core.WebError{URL: page, Message: "Could not connect to the server."})
	if err := <-failed; err == nil || err.Error() != "Could not connect to the server." {
		t.Fatalf("the command waiting for the page heard %v", err)
	}
	b.NoteNavigation(id, core.WebNavigation{URL: "http://localhost:3000/invoices", Title: "Invoices"})
	if got := tab(); got.URL != page || got.Failed == "" || got.Loading || got.Title != "" {
		t.Fatalf("after the failure the tab is %+v", got)
	}
	b.Reload(id)
	if got := tab(); got.URL != page || got.SourceURL != page || got.Failed != "" || !got.Loading {
		t.Fatalf("tried again, the tab is %+v", got)
	}
}

func TestAPageWhoseProcessEndsIsLoadedAgainOnce(t *testing.T) {
	_, b, id := newConsoleTestState(t)
	gone := &core.WebError{URL: "http://localhost:3000/invoices", Message: "The page's process ended", Err: core.ErrWebProcessGone}
	fails := func(want bool) {
		t.Helper()
		b.NoteFailure(id, gone)
		if got, _ := b.Tab(id); got.Failed != "" != want {
			t.Fatalf("the tab is %+v, failed should be %v", got, want)
		}
	}
	fails(false)
	b.NoteLoad(id, core.WebNavigation{URL: "http://localhost:3000/invoices"})
	fails(false)
	fails(true)
}
