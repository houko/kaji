//go:build !js

package state

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

func startLinks(t *testing.T, host string, opts ...nsgotest.Option) (*AppState, *nsgotest.App) {
	t.Helper()
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return ui.Toasts{Toaster: s.Toasts}
	}, append([]nsgotest.Option{nsgotest.Size(900, 600), nsgotest.Storage(map[string]string{"app.locale": "en"}), nsgotest.Secrets(map[string]string{})}, opts...)...)
	app.Post(func() {
		s.SelectedWorkspaceID.Set("ws")
		s.ActiveHostID.Set(host)
	})
	app.Settle()
	return s, app
}

func tabURLs(s *AppState) []string {
	var out []string
	for _, t := range s.Browser.Tabs.GetUntracked() {
		out = append(out, t.URL)
	}
	return out
}

// TestLinkOpensWhereItsPageIs sends a link to the browser of the system, unless the page is one that only the connected computer can reach at that address.
func TestLinkOpensWhereItsPageIs(t *testing.T) {
	for _, c := range []struct {
		host, link string
		own        bool
	}{
		{"local", "http://localhost:5173", false},
		{"studio", "https://example.com/docs", false},
		{"studio", "mailto:dev@example.com", false},
		{"studio", "http://192.168.1.4:3000", false},
		{"studio", "http://localhost:5173/a?b=c", true},
		{"studio", "http://0.0.0.0:8080", true},
		{"studio", "https://shop.localhost:8443", true},
	} {
		s, app := startLinks(t, c.host)
		app.Post(func() { s.OpenWebLink(c.link) })
		app.Settle()
		if own := slices.Equal(tabURLs(s), []string{c.link}); own != c.own || slices.Contains(app.OpenedURLs, c.link) == c.own {
			t.Errorf("%s on %s: tabs %v, system %v", c.link, c.host, tabURLs(s), app.OpenedURLs)
		}
		if shows := s.ActivePane.GetUntracked() == PaneBrowser; shows != c.own {
			t.Errorf("%s on %s: the browser shows is %v", c.link, c.host, shows)
		}
	}
}

// TestLinkLeavesOtherPagesOpen gives a link a tab of its own, except that a page which is open or a blank tab is used again.
func TestLinkLeavesOtherPagesOpen(t *testing.T) {
	s, app := startLinks(t, "local")
	open := func(link string) {
		app.Post(func() { s.OpenInBrowserTab(link) })
		app.Settle()
	}
	app.Post(func() {
		s.Browser.OpenTab("ws", "https://example.com/session", true, true)
		s.Browser.OpenTab("ws", "", true, false)
	})
	open("https://example.com/a")
	open("https://example.com/b")
	open("https://example.com/a/")
	open("https://example.com/session")
	want := []string{"https://example.com/session", "https://example.com/a/", "https://example.com/b", "https://example.com/session"}
	if got := tabURLs(s); !slices.Equal(got, want) {
		t.Fatalf("the tabs are %v, want %v", got, want)
	}
	if tabs := s.Browser.Tabs.GetUntracked(); s.Browser.Active.GetUntracked()["ws"] != tabs[3].ID {
		t.Fatal("the last link does not show")
	}
}

// TestPageOpensAnotherWindow gives the window a page asks for a tab, at once after a press and only on request otherwise.
func TestPageOpensAnotherWindow(t *testing.T) {
	s, app := startLinks(t, "local")
	var shown, behind BrowserTab
	app.Post(func() {
		behind = s.Browser.OpenTab("ws", "https://example.com/behind", true, true)
		shown = s.Browser.OpenTab("ws", "https://example.com/", true, false)
	})
	app.Settle()
	ask := func(from BrowserTab, url string, pressed bool) {
		app.Post(func() { s.Browser.OpenWindow(from.ID, core.WebWindowRequest{URL: url, UserInitiated: pressed}) })
		app.Settle()
	}
	last := func() BrowserTab { return s.Browser.Tabs.GetUntracked()[len(s.Browser.Tabs.GetUntracked())-1] }
	active := func() string { return s.Browser.Active.GetUntracked()["ws"] }

	ask(behind, "https://example.com/one", true)
	if got := last(); got.URL != "https://example.com/one" || !got.BySession || active() != shown.ID {
		t.Fatalf("a page in the background opened %+v, and %s shows", got, active())
	}
	ask(shown, "https://example.com/two", true)
	if got := last(); got.URL != "https://example.com/two" || got.BySession || active() != got.ID {
		t.Fatalf("the shown page opened %+v, and %s shows", got, active())
	}
	n := len(tabURLs(s))
	ask(shown, "javascript:alert(1)", true)
	ask(shown, "file:///etc/hosts", true)
	ask(shown, "https://example.com/offer", false)
	if len(tabURLs(s)) != n {
		t.Fatalf("the tabs are %v", tabURLs(s))
	}
	app.Press("text:Open")
	app.Settle()
	if got := last(); got.URL != "https://example.com/offer" {
		t.Fatalf("the window the user let in is %+v", got)
	}
	ask(shown, "mailto:dev@example.com", false)
	ask(shown, "mailto:shop@example.com", true)
	if !slices.Equal(app.OpenedURLs, []string{"mailto:shop@example.com"}) {
		t.Fatalf("the system was asked for %v", app.OpenedURLs)
	}
}

func TestDownloadPathTakesNoFileAway(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Downloads")
	s, app := startLinks(t, "local", nsgotest.UserDirs(map[core.StandardDir]string{core.DownloadsDir: dir}))
	place := func(name string) string {
		var path string
		app.Post(func() { path = s.Browser.DownloadPath(core.WebDownloadRequest{SuggestedFilename: name}) })
		app.Settle()
		return path
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range [][2]string{
		{"a.csv", "a.csv"}, {"a.csv", "a (2).csv"}, {"a.csv", "a (3).csv"}, {"src.tar.gz", "src.tar.gz"}, {"src.tar.gz", "src (2).tar.gz"},
		{"../../.zshrc", "zshrc"}, {`..\..\run.exe`, "run.exe"}, {"..", "download"}, {"", "download (2)"},
	} {
		path := place(c[0])
		if path != filepath.Join(dir, c[1]) {
			t.Fatalf("%q goes to %q, want %q", c[0], path, c[1])
		}
		write(path)
	}
	// A dangling link and a download that has not written its file yet hold their names too.
	if err := os.Symlink(filepath.Join(dir, "nowhere"), filepath.Join(dir, "link.txt")); err != nil {
		t.Skip(err)
	}
	app.Post(func() {
		s.Browser.NoteDownload("tab", core.WebDownload{ID: "1", Path: filepath.Join(dir, "big.iso"), State: core.WebDownloadStarted})
	})
	for name, want := range map[string]string{"link.txt": "link (2).txt", "big.iso": "big (2).iso"} {
		if got := place(name); got != filepath.Join(dir, want) {
			t.Fatalf("%q goes to %q, want %q", name, got, want)
		}
	}
}

// TestDownloadEndsWithItsPage says that a file is not coming when its web view goes, and leaves finished ones alone.
func TestDownloadEndsWithItsPage(t *testing.T) {
	s, app := startLinks(t, "local")
	note := func(id string, st core.WebDownloadState) {
		s.Browser.NoteDownload("tab", core.WebDownload{ID: id, Path: "/tmp/kaji-none/" + id + ".zip", State: st})
	}
	app.Post(func() {
		note("done", core.WebDownloadStarted)
		note("done", core.WebDownloadFinished)
		note("cut", core.WebDownloadStarted)
		s.Browser.EndDownloads("another tab")
	})
	app.Settle()
	if !core.Untracked(s.Scope, s.Browser.Downloading) {
		t.Fatal("a download ended with another tab")
	}
	app.Post(func() { s.Browser.EndDownloads("tab") })
	app.WaitFor("text:Could not download cut.zip: its page was closed", 3*time.Second)
	list := s.Browser.Downloads.GetUntracked()
	if len(list) != 2 || list[0].State != core.WebDownloadFailed || list[1].State != core.WebDownloadFinished {
		t.Fatalf("the list is %+v", list)
	}
}

// TestPhoneOffersToSaveADownload keeps a download with the app until the user saves it, and removes the app's copy with its entry.
func TestPhoneOffersToSaveADownload(t *testing.T) {
	s, app := startLinks(t, "local", nsgotest.UserDirs(nil), nsgotest.Idiom(core.IdiomPhone))
	saved := filepath.Join(t.TempDir(), "saved.csv")
	app.SaveFile = func(nsgotest.FileSave) string { return saved }
	path := filepath.Join(s.Scope.DataDir(), "downloads", "7", "orders.csv")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("order"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.Post(func() {
		s.Browser.NoteDownload("tab", core.WebDownload{ID: "7", Path: path, Bytes: 5, State: core.WebDownloadFinished})
	})
	app.WaitFor("text:Downloaded orders.csv", 3*time.Second)
	if len(app.Saves) != 0 {
		t.Fatal("the download asked for a place by itself")
	}
	app.Press("text:Save to this device…")
	app.WaitFor("text:Saved orders.csv", 3*time.Second)
	if got, err := os.ReadFile(saved); err != nil || string(got) != "order" {
		t.Fatalf("saved %q: %v", got, err)
	}
	app.Post(func() { s.Browser.ForgetDownload(s.Browser.Downloads.GetUntracked()[0]) })
	app.WaitUntil(3*time.Second, func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
}
