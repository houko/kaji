package state

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// BrowserDownload is a file a page of the browser gave to the app to keep. Nothing opens it.
type BrowserDownload struct {
	ID    string
	TabID string
	Name  string
	Path  string
	Bytes int64
	State core.WebDownloadState
}

// downloadsFolder is the user's folder for downloads, "" on a device without one that apps can reach.
func (b *BrowserState) downloadsFolder() string {
	dir, err := b.app.Scope.UserDir(core.DownloadsDir)
	if err != nil {
		return ""
	}
	return dir
}

// ownDownloads is where a web view saves what the app does not choose a place for, a folder for each file (core.WebView.OnDownload).
func (b *BrowserState) ownDownloads() string {
	return filepath.Join(b.app.Scope.DataDir(), "downloads")
}

// KeepsDownloads reports whether downloads go to the user's own folder. Elsewhere they stay with the app until the user saves them.
func (b *BrowserState) KeepsDownloads() bool { return b.downloadsFolder() != "" }

// PlacesDownloads reports whether the web view asks DownloadPath before it takes a file. Android's asks nobody and saves into ownDownloads.
func (b *BrowserState) PlacesDownloads() bool { return b.KeepsDownloads() || runtime.GOOS == "ios" }

// downloadsUnasked is how many files the pages of a tab may give before the user is asked, as nothing says whether the user caused a download.
const downloadsUnasked = 5

// letsDownload counts a download of tab id, and has the user asked about more than downloadsUnasked.
func (b *BrowserState) letsDownload(id string) bool {
	if b.given[id] < downloadsUnasked {
		b.given[id]++
		return true
	}
	if b.given[id] == downloadsUnasked {
		// One notice, however often the page tries.
		b.given[id]++
		cx := b.app.Scope
		tab, _ := b.Tab(id)
		b.app.Toasts.Show(ui.ToastContent{ID: "browser-files-" + id, Title: locales.BrowserDownloadsHeld(cx, BrowserURLLabel(tab.URL)), Action: locales.BrowserDownloadsAllow(cx),
			OnAction: func() { delete(b.given, id) },
			// Turned down or gone, the next file asks again.
			OnClose: func() {
				if b.given[id] > downloadsUnasked {
					b.given[id] = downloadsUnasked
				}
			},
		})
	}
	return false
}

// DownloadPath is where a download of tab id goes: the user's downloads folder, under a name no file there has, or a folder of its own with the app where there is none. It is "", which refuses the download, when the tab gave many files already or the folder cannot be used.
func (b *BrowserState) DownloadPath(id string, req core.WebDownloadRequest) string {
	if !b.letsDownload(id) {
		return ""
	}
	dir := b.downloadsFolder()
	if dir == "" {
		dir = filepath.Join(b.ownDownloads(), uuid.NewString())
	}
	name := downloadName(req.SuggestedFilename, runtime.GOOS == "windows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		b.app.NotifyError(locales.BrowserDownloadFailed(b.app.Scope, name, err.Error()))
		return ""
	}
	taken := func(path string) bool {
		if slices.ContainsFunc(b.Downloads.GetUntracked(), func(d BrowserDownload) bool { return d.State == core.WebDownloadStarted && d.Path == path }) {
			return true
		}
		_, err := os.Lstat(path)
		return !errors.Is(err, fs.ErrNotExist)
	}
	stem, ext := splitName(name)
	path := filepath.Join(dir, name)
	for n := 2; taken(path); n++ {
		path = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, n, ext))
	}
	return path
}

// splitName splits name before its ending, "" when it has none.
func splitName(name string) (stem, ext string) {
	ext = filepath.Ext(name)
	stem = strings.TrimSuffix(name, ext)
	if tar := filepath.Ext(stem); tar == ".tar" {
		stem, ext = strings.TrimSuffix(stem, tar), tar+ext
	}
	return stem, ext
}

// downloadNameBytes is the longest name of a download. File systems take 255 bytes, of which the number of a second file and the name NSGo gives a file on its way need some.
const downloadNameBytes = 180

// downloadName is the name a page suggests as a file can have it: without what would lead out of the folder, hide the file in it or make its ending look like another one, and on Windows without what names something else there than a file.
func downloadName(suggested string, windows bool) string {
	name := suggested[strings.LastIndexAny(suggested, `/\`)+1:]
	name = strings.Map(func(r rune) rune {
		switch {
		case r == unicode.ReplacementChar || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp):
			return -1
		case windows && strings.ContainsRune(`<>:"|?*`, r):
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(strings.TrimLeft(name, ". "), ". ")
	stem, ext := splitName(name)
	if len(ext) > 32 {
		stem, ext = name, ""
	}
	if room := downloadNameBytes - len(ext); len(stem) > room {
		for !utf8.RuneStart(stem[room]) {
			room--
		}
		stem = strings.TrimRight(stem[:room], ". ")
	}
	if name = stem + ext; name == "" {
		return "download"
	}
	if device, _, _ := strings.Cut(name, "."); windows && windowsDevice.MatchString(strings.TrimRight(device, " ")) {
		name = "_" + name
	}
	return name
}

// windowsDevice matches the names Windows gives devices, with any ending.
var windowsDevice = regexp.MustCompile(`(?i)^(con|prn|aux|nul|conin\$|conout\$|(com|lpt)[0-9¹²³])$`)

// NoteDownload records how far a download of tab id got, and says when it ended.
func (b *BrowserState) NoteDownload(id string, d core.WebDownload) {
	next := BrowserDownload{ID: d.ID, TabID: id, Name: filepath.Base(d.Path), Path: d.Path, Bytes: d.Bytes, State: d.State}
	if d.Path == "" {
		next.Name = downloadName(d.Filename, false)
	}
	b.Downloads.Update(func(list []BrowserDownload) []BrowserDownload {
		list = slices.Clone(list)
		if i := slices.IndexFunc(list, func(o BrowserDownload) bool { return o.TabID == id && o.ID == d.ID }); i >= 0 {
			list[i] = next
			return list
		}
		return slices.Insert(list, 0, next)
	})
	cx := b.app.Scope
	switch d.State {
	case core.WebDownloadFinished:
		if b.KeepsDownloads() {
			markDownloaded(d.Path)
		}
		b.app.Toasts.Show(ui.ToastContent{Title: locales.BrowserDownloaded(cx, next.Name), Action: b.DownloadAction(cx), OnAction: func() { b.TakeDownload(next) }})
	case core.WebDownloadFailed:
		b.app.NotifyError(locales.BrowserDownloadFailed(cx, next.Name, d.Message))
	}
}

// DownloadAction names what TakeDownload does.
func (b *BrowserState) DownloadAction(cx *core.Scope) string {
	if b.KeepsDownloads() {
		return locales.ExplorerRevealFinder(cx)
	}
	return locales.ExplorerSaveToDevice(cx)
}

// TakeDownload shows a finished download in the file manager, or lets the user save it where the app cannot do so by itself.
func (b *BrowserState) TakeDownload(d BrowserDownload) {
	s := b.app
	if b.KeepsDownloads() {
		s.Scope.RevealFile(d.Path, func(err error) {
			if err != nil {
				s.NotifyError(locales.ExplorerRevealFailed(s.Scope, d.Name, err.Error()))
			}
		})
		return
	}
	s.Scope.SaveFile(core.SaveOptions{Name: d.Name, Path: d.Path}, func(saved bool, _ string, err error) {
		switch {
		case err != nil:
			s.NotifyError(locales.ExplorerSaveFailed(s.Scope, d.Name, err.Error()))
		case saved:
			s.NotifyInfo(locales.FileSaved(s.Scope, d.Name))
		}
	})
}

// ForgetDownload takes an ended download off the list. The file in the user's folder stays; a copy the app keeps goes with the entry that led to it.
func (b *BrowserState) ForgetDownload(d BrowserDownload) {
	b.Downloads.Update(func(list []BrowserDownload) []BrowserDownload {
		return slices.DeleteFunc(slices.Clone(list), func(o BrowserDownload) bool { return o.TabID == d.TabID && o.ID == d.ID })
	})
	if dir := filepath.Dir(d.Path); filepath.Dir(dir) == b.ownDownloads() {
		go func() { _ = os.RemoveAll(dir) }()
	}
}

// Downloading reports whether a page is still being asked for a file (tracked). Its web view has to stay until then.
func (b *BrowserState) Downloading() bool {
	return slices.ContainsFunc(b.Downloads.Get(), func(d BrowserDownload) bool { return d.State == core.WebDownloadStarted })
}

// EndDownloads says that what tab id was still fetching ended with its web view.
func (b *BrowserState) EndDownloads(id string) {
	for _, d := range b.Downloads.GetUntracked() {
		if d.TabID == id && d.State == core.WebDownloadStarted {
			b.NoteDownload(id, core.WebDownload{ID: d.ID, Filename: d.Name, Path: d.Path, State: core.WebDownloadFailed, Message: locales.BrowserDownloadPageClosed(b.app.Scope)})
		}
	}
}
