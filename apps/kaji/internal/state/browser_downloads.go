package state

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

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

// DownloadPath is where a page's download goes: the user's downloads folder, under a name no file there has. It is "", which refuses the download, when that folder cannot be used.
func (b *BrowserState) DownloadPath(req core.WebDownloadRequest) string {
	dir := b.downloadsFolder()
	name := downloadName(req.SuggestedFilename)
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
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if tar := filepath.Ext(stem); tar == ".tar" {
		stem, ext = strings.TrimSuffix(stem, tar), tar+ext
	}
	path := filepath.Join(dir, name)
	for n := 2; taken(path); n++ {
		path = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, n, ext))
	}
	return path
}

// downloadName is the name a page suggests, without what would lead out of the folder or hide the file in it.
func downloadName(suggested string) string {
	name := filepath.Base(strings.ReplaceAll(suggested, `\`, "/"))
	if name = strings.TrimLeft(name, ". "); name == "" || name == "/" {
		return "download"
	}
	return name
}

// NoteDownload records how far a download of tab id got, and says when it ended.
func (b *BrowserState) NoteDownload(id string, d core.WebDownload) {
	next := BrowserDownload{ID: d.ID, TabID: id, Name: filepath.Base(d.Path), Path: d.Path, Bytes: d.Bytes, State: d.State}
	if d.Path == "" {
		next.Name = downloadName(d.Filename)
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
