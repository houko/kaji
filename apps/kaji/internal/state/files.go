package state

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/office"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// On-disk states of an open editor tab.
const (
	DiskChanged = "changed"
	DiskDeleted = "deleted"
)

// File viewers an open file can be shown with.
const (
	FileViewerPreview = "preview"
	FileViewerSource  = "source"
)

func openFileTabFrom(res protocol.FileReadResponse) OpenFileTab {
	return OpenFileTab{
		Path:     res.Path,
		Size:     res.Size,
		Language: res.Language,
		Content:  res.Content,
		Original: res.Content,
		Revision: res.Revision,
		Kind:     res.Kind,
		Binary:   res.Binary,
	}
}

// PreviewKind returns which rendered preview a file supports: "markdown", "html", "table", "image", or "" for source only.
func PreviewKind(path, kind string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return "markdown"
	case ".html", ".htm":
		return "html"
	case ".csv", ".tsv":
		return "table"
	}
	if kind == protocol.FileKindImage {
		return "image"
	}
	return ""
}

func viewerKey(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		return "name:" + filepath.Base(path)
	}
	return "ext:" + strings.TrimPrefix(ext, ".")
}

// FileViewer returns the viewer for path: the one remembered for its extension, else the preview when the file has one (Paseo's built-in panels claim their files before Source). The source of an Office document is its editor.
func (s *AppState) FileViewer(path, kind string) string {
	pk := PreviewKind(path, kind)
	if doc := office.KindOf(path); doc != "" {
		if v := s.FileViewerPrefs.Get()[viewerKey(path)]; v == FileViewerSource || v == FileViewerPreview {
			return v
		}
		// A workbook is mostly opened to work in it.
		if doc == office.KindWorkbook {
			return FileViewerSource
		}
		return FileViewerPreview
	}
	if pk == "" {
		return FileViewerSource
	}
	// Images that are not text (PNG, JPEG, ...) have no source view.
	if pk == "image" && kind == protocol.FileKindImage && !strings.EqualFold(filepath.Ext(path), ".svg") {
		return FileViewerPreview
	}
	if s.sourceViews.Get()[path] {
		return FileViewerSource
	}
	if v := s.FileViewerPrefs.Get()[viewerKey(path)]; v == FileViewerSource || v == FileViewerPreview {
		return v
	}
	return FileViewerPreview
}

// SetFileViewer remembers the viewer for every file sharing path's extension.
func (s *AppState) SetFileViewer(path, viewer string) {
	s.setSourceView(path, false)
	key := viewerKey(path)
	_ = s.FileViewerPrefs.Update(func(prev map[string]string) map[string]string {
		next := make(map[string]string, len(prev)+1)
		for k, v := range prev {
			next[k] = v
		}
		next[key] = viewer
		return next
	})
}

// ActiveOpenFileTab returns the active editor tab (tracked).
func (s *AppState) ActiveOpenFileTab() (OpenFileTab, bool) {
	cur := s.OpenFilePath.Get()
	tabs := s.OpenFiles.Get()
	for i := range tabs {
		if tabs[i].Path == cur {
			return tabs[i], true
		}
	}
	return OpenFileTab{}, false
}

func (s *AppState) updateOpenTab(path string, fn func(*OpenFileTab)) (OpenFileTab, bool) {
	tabs := append([]OpenFileTab(nil), s.OpenFiles.GetUntracked()...)
	for i := range tabs {
		if tabs[i].Path == path {
			fn(&tabs[i])
			s.OpenFiles.Set(tabs)
			if s.OpenFilePath.GetUntracked() == path {
				s.OpenFileLang.Set(tabs[i].Language)
				s.OpenFileContent.Set(tabs[i].Content)
				s.OpenFileOriginal.Set(tabs[i].Original)
			}
			return tabs[i], true
		}
	}
	return OpenFileTab{}, false
}

// subscribeOpenFile asks the daemon to push changes for an open tab and loads the bytes of image and Office tabs.
func (s *AppState) subscribeOpenFile(cl *client.Client, cwd, path string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sub, err := cl.SubscribeFile(ctx, cwd, path)
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			if s.Client() != cl {
				return
			}
			selected, kept := s.workspaceSelected(cwd), false
			if selected {
				s.updateOpenTab(path, func(t *OpenFileTab) {
					if t.SubscriptionID == "" {
						t.SubscriptionID, kept = sub.SubscriptionID, true
					}
				})
			}
			if !kept {
				// The tab closed or the workspace changed while subscribing, or the user left the workspace and came back, and the tab has the subscription asked for before.
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					_ = cl.UnsubscribeFile(ctx, sub.SubscriptionID)
				}()
			}
			if selected {
				s.applyFileVersion(path, sub.Initial)
			}
		})
	}()
	for _, t := range s.OpenFiles.GetUntracked() {
		if t.Path == path {
			s.loadTabData(cl, cwd, t)
		}
	}
}

// loadTabData loads the bytes an image or Office tab shows, unless it has them.
func (s *AppState) loadTabData(cl *client.Client, cwd string, t OpenFileTab) {
	doc := t.Office()
	if !doc && !isImagePath(t.Path) || t.Data != nil {
		return
	}
	set := func(data []byte, problem string) {
		s.Scope.Post(func() {
			if !s.workspaceSelected(cwd) {
				return
			}
			if data != nil {
				s.ViewedFiles.PutImage(s.ActiveHostID.GetUntracked(), cwd, t.Path, data)
			}
			s.updateOpenTab(t.Path, func(cur *OpenFileTab) {
				// Edits of a document are saved over the revision its bytes are of, so the two must belong together.
				if !doc || cur.Revision == t.Revision {
					cur.Data, cur.DataError = data, problem
				}
			})
		})
	}
	if doc && t.Size > protocol.MaxFileDownloadBytes {
		set(nil, locales.OfficeTooLarge(s.Scope, FormatBytes(protocol.MaxFileDownloadBytes)))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		data, err := cl.DownloadFile(ctx, cwd, t.Path)
		if err == nil && doc {
			var v protocol.FileVersion
			if v, err = cl.FileVersion(ctx, cwd, t.Path); err == nil && v.Status == protocol.FileVersionReady && v.Revision != t.Revision {
				// The file changed since the tab read it.
				s.Scope.Post(func() { s.reloadOpenFile(t.Path, true) })
				return
			}
		}
		if err == nil {
			set(data, "")
		} else if doc {
			set(nil, err.Error())
		}
	}()
}

// SetOfficeEdits makes edits (office.Edits.String) the unsaved state of the Office document open at path.
func (s *AppState) SetOfficeEdits(path, edits string) {
	s.updateOpenTab(path, func(t *OpenFileTab) { t.Content = edits })
}

func isImagePath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp", ".ico":
		return true
	}
	return false
}

// unsubscribeOpenFiles releases the daemon subscriptions of tabs being closed.
func (s *AppState) unsubscribeOpenFiles(tabs []OpenFileTab) {
	cl := s.Client()
	if cl == nil {
		return
	}
	var ids []string
	for _, t := range tabs {
		if t.SubscriptionID != "" {
			ids = append(ids, t.SubscriptionID)
		}
	}
	if len(ids) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, id := range ids {
			_ = cl.UnsubscribeFile(ctx, id)
		}
	}()
}

// resubscribeOpenFiles re-establishes subscriptions after a reconnect (they live per connection) or the return to a workspace (they end when the user leaves it) and reconciles each tab with the version now on disk.
func (s *AppState) resubscribeOpenFiles() {
	cl := s.Client()
	ws := s.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	for _, t := range s.OpenFiles.GetUntracked() {
		s.updateOpenTab(t.Path, func(t *OpenFileTab) { t.SubscriptionID = "" })
		s.subscribeOpenFile(cl, ws.Cwd, t.Path)
		// A tab opened from the offline cache reads the file again now that the host is back.
		if !t.OfflineAt.IsZero() {
			s.reloadOpenFile(t.Path, true)
		}
	}
}

// openOfflineCopy opens the viewed-file cache's copy of path in a tab marked with when it was fetched; without one, it reports why the file could not be read.
func (s *AppState) openOfflineCopy(host, cwd, path string, cause error) {
	if !s.ViewedFiles.Enabled() {
		s.NotifyError(cause.Error())
		return
	}
	go func() {
		res, img, at, ok := s.ViewedFiles.Offline(host, cwd, path)
		s.Scope.Post(func() {
			if !ok {
				s.NotifyError(locales.FileOfflineUnavailable(s.Scope, path))
				return
			}
			if !s.workspaceSelected(cwd) {
				return
			}
			tab := openFileTabFrom(res)
			tab.Data = img
			tab.OfflineAt = at
			s.showOpenFileTab(tab)
		})
	}()
}

// WatchFile calls changed on the graph goroutine with the version of cwd/path now on disk, which may be missing, and with every later one until stop. A watch ends with cl's connection.
func (s *AppState) WatchFile(cl *client.Client, cwd, path string, changed func(protocol.FileVersion)) (stop func()) {
	id, stopped := "", false
	unsubscribe := func(id string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = cl.UnsubscribeFile(ctx, id)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sub, err := cl.SubscribeFile(ctx, cwd, path)
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			if stopped {
				go unsubscribe(sub.SubscriptionID)
				return
			}
			id = sub.SubscriptionID
			if s.fileWatches == nil {
				s.fileWatches = make(map[string]func(protocol.FileVersion))
			}
			s.fileWatches[id] = changed
			changed(sub.Initial)
		})
	}()
	return func() {
		stopped = true
		if id != "" {
			delete(s.fileWatches, id)
			go unsubscribe(id)
			id = ""
		}
	}
}

// applyFileUpdate routes a pushed file.update to the watch or the tab that subscribed.
func (s *AppState) applyFileUpdate(ev protocol.FileUpdatePayload) {
	if changed := s.fileWatches[ev.SubscriptionID]; changed != nil {
		changed(ev.Version)
		return
	}
	for _, t := range s.OpenFiles.GetUntracked() {
		if t.SubscriptionID != "" && t.SubscriptionID == ev.SubscriptionID {
			s.applyFileVersion(t.Path, ev.Version)
			return
		}
	}
}

// applyFileVersion reconciles an open tab with an on-disk version: a clean tab reloads silently (a session edited the file), a dirty tab keeps its buffer and shows the changed-on-disk banner, and a vanished file shows the deleted banner.
func (s *AppState) applyFileVersion(path string, v protocol.FileVersion) {
	var tab OpenFileTab
	found := false
	for _, t := range s.OpenFiles.GetUntracked() {
		if t.Path == path {
			tab, found = t, true
			break
		}
	}
	if !found {
		return
	}
	switch v.Status {
	case protocol.FileVersionMissing:
		s.updateOpenTab(path, func(t *OpenFileTab) { t.DiskState, t.DiskRevision = DiskDeleted, "" })
	case protocol.FileVersionReady:
		if v.Revision == tab.Revision {
			if tab.DiskState != "" {
				s.updateOpenTab(path, func(t *OpenFileTab) { t.DiskState, t.DiskRevision = "", "" })
			}
			return
		}
		if tab.Dirty() {
			s.updateOpenTab(path, func(t *OpenFileTab) { t.DiskState, t.DiskRevision = DiskChanged, v.Revision })
			return
		}
		s.reloadOpenFile(path, true)
	}
}

// workspaceSelected reports whether cwd is still the selected workspace, so async results for a workspace the user left never land in a same-named tab of the new one.
func (s *AppState) workspaceSelected(cwd string) bool {
	ws := s.SelectedWorkspace()
	return ws != nil && filepath.Clean(ws.Cwd) == filepath.Clean(cwd)
}

// ReloadOpenFile replaces a tab's buffer with the file on disk, discarding local edits.
func (s *AppState) ReloadOpenFile(path string) {
	s.reloadOpenFile(path, false)
}

// reloadOpenFile reads path from disk into its tab. With onlyIfClean (a live reload of an unedited tab), edits typed while the read was in flight are kept and the changed-on-disk banner is shown instead.
func (s *AppState) reloadOpenFile(path string, onlyIfClean bool) {
	cl := s.Client()
	ws := s.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	cwd := ws.Cwd
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := cl.ReadFile(ctx, cwd, path)
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			if !s.workspaceSelected(cwd) {
				return
			}
			s.ViewedFiles.PutRead(s.ActiveHostID.GetUntracked(), cwd, res)
			s.updateOpenTab(path, func(t *OpenFileTab) {
				if onlyIfClean && t.Dirty() {
					if res.Revision != t.Revision {
						t.DiskState, t.DiskRevision = DiskChanged, res.Revision
					}
					t.OfflineAt = time.Time{}
					return
				}
				sub := t.SubscriptionID
				*t = openFileTabFrom(res)
				t.Path = path
				t.SubscriptionID = sub
			})
		})
		t := openFileTabFrom(res)
		t.Path = path
		s.loadTabData(cl, cwd, t)
	}()
}

// OverwriteOpenFile saves the local buffer over the version that changed on disk.
func (s *AppState) OverwriteOpenFile(path string) {
	s.saveOpenFiles([]string{path}, false)
}

// saveOpenFiles writes the given tabs with optimistic concurrency. A tab whose file changed on disk since it was loaded is not written; it gets the changed-on-disk banner instead, unless the banner is already showing, in which case saving is the user's explicit choice to overwrite the version on disk.
func (s *AppState) saveOpenFiles(paths []string, summary bool) {
	cl := s.Client()
	ws := s.SelectedWorkspace()
	if cl == nil || ws == nil || len(paths) == 0 {
		return
	}
	type job struct {
		path, content, expected string
		legacy                  bool   // no revision known: a daemon without versioned saves
		data                    []byte // an Office document's file, which content are the edits of
	}
	timeout := 20 * time.Second
	var jobs []job
	for _, t := range s.OpenFiles.GetUntracked() {
		for _, p := range paths {
			if t.Path != p || t.Binary && !t.Office() {
				continue
			}
			if t.Office() {
				// Writing a document again changes its bytes even without edits.
				if t.Data == nil || !t.Dirty() && t.DiskState == "" {
					continue
				}
				timeout = 5 * time.Minute
			}
			expected := t.Revision
			switch t.DiskState {
			case DiskChanged:
				expected = t.DiskRevision
			case DiskDeleted:
				expected = ""
			}
			j := job{path: t.Path, content: t.Content, expected: expected, legacy: t.Revision == "" && t.DiskState == ""}
			if t.Office() {
				j.data = t.Data
			}
			jobs = append(jobs, j)
		}
	}
	if len(jobs) == 0 {
		return
	}
	cwd := ws.Cwd
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		saved := 0
		for _, j := range jobs {
			var res protocol.FileSaveResult
			var err error
			if j.data != nil {
				if res, err = saveOffice(ctx, cl, cwd, j.path, j.data, j.content, j.expected); errors.Is(err, client.ErrSaveFileDataUnsupported) {
					err = errors.New(locales.OfficeHostTooOld(s.Scope))
				}
			} else if j.legacy {
				err = cl.WriteFile(ctx, cwd, j.path, j.content)
				res.Status = protocol.FileSaveWritten
			} else {
				res, err = cl.SaveFile(ctx, cwd, j.path, j.content, j.expected)
			}
			if err == nil && res.Status == protocol.FileSaveError {
				err = fmt.Errorf("%s: %s", j.path, res.Error)
			}
			if err != nil {
				s.Scope.Post(func() { s.NotifyError(err.Error()) })
				continue
			}
			j, res := j, res
			if res.Status == protocol.FileSaveConflict {
				s.Scope.Post(func() {
					if !s.workspaceSelected(cwd) {
						return
					}
					s.applyConflict(j.path, res.Version)
					s.NotifyError(locales.FileSaveConflict(s.Scope, j.path))
				})
				continue
			}
			saved++
			s.Scope.Post(func() {
				if s.workspaceSelected(cwd) {
					s.updateOpenTab(j.path, func(t *OpenFileTab) {
						t.Original = j.content
						t.Revision = res.Version.Revision
						t.DiskState, t.DiskRevision = "", ""
					})
				}
				if !summary {
					s.NotifyInfo(locales.FileSaved(s.Scope, j.path))
				}
			})
		}
		if saved == 0 {
			return
		}
		if summary {
			s.Scope.Post(func() { s.NotifyInfo(locales.FilesSaved(s.Scope, saved)) })
		}
		s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
	}()
}

// saveOffice applies edits to the document in data and writes it to path.
func saveOffice(ctx context.Context, cl *client.Client, cwd, path string, data []byte, edits, expected string) (protocol.FileSaveResult, error) {
	parsed, err := office.ParseEdits(edits)
	if err != nil {
		return protocol.FileSaveResult{}, err
	}
	doc, err := office.Load(path, data, parsed)
	if err != nil {
		return protocol.FileSaveResult{}, fmt.Errorf("%s: %w", path, err)
	}
	out, err := doc.Bytes()
	if err != nil {
		return protocol.FileSaveResult{}, fmt.Errorf("%s: %w", path, err)
	}
	return cl.SaveFileData(ctx, cwd, path, out, expected)
}

func (s *AppState) applyConflict(path string, v protocol.FileVersion) {
	if v.Status == protocol.FileVersionMissing {
		s.updateOpenTab(path, func(t *OpenFileTab) { t.DiskState, t.DiskRevision = DiskDeleted, "" })
		return
	}
	s.updateOpenTab(path, func(t *OpenFileTab) { t.DiskState, t.DiskRevision = DiskChanged, v.Revision })
}

// EditorFile is the file the editor shows: the same path in another workspace is another file.
type EditorFile struct{ Host, Workspace, Path string }

// EditorPlace is where a file open in the source editor was left: how far it was scrolled and what was selected, from AnchorLine and AnchorColumn to the caret, lines from 0 and columns in UTF-16 units.
type EditorPlace struct {
	Scroll                                           core.Point
	AnchorLine, AnchorColumn, CaretLine, CaretColumn int
}

// EditorFile is the file the editor shows, with an empty path for none (tracked).
func (s *AppState) EditorFile() EditorFile {
	return EditorFile{Host: s.ActiveHostID.Get(), Workspace: s.SelectedWorkspaceID.Get(), Path: s.OpenFilePath.Get()}
}

// EditorReveal is a place in a file to select once that file shows in the source editor: Line from 1, Column and Length in UTF-16 units. With EndLine it ends on that line instead of after Length, at EndColumn or, when that is 0, with the line.
type EditorReveal struct {
	Path                 string
	Line, Column, Length int
	EndLine, EndColumn   int
}

// OpenFileAt opens relPath in the Editor and selects Length units at Line and Column, as a content search match opens.
func (s *AppState) OpenFileAt(relPath string, line, column, length int) {
	s.openFileReveal(EditorReveal{Path: relPath, Line: line, Column: column, Length: length})
}

// OpenFileReference opens the file l names in the Editor and selects the place it names: a line, the rest of a line from a column on, or a range.
func (s *AppState) OpenFileReference(l chatview.Link) {
	if l.Kind != chatview.LinkFile || l.Path == "" {
		return
	}
	if l.Line == 0 {
		s.OpenFile(l.Path)
		return
	}
	s.openFileReveal(EditorReveal{Path: l.Path, Line: l.Line, Column: max(l.Column-1, 0), EndLine: max(l.EndLine, l.Line), EndColumn: l.EndColumn})
}

// openFileReveal opens the file of r with r selected. Only the source and a table can show a place in the text, so any other file shows its source, whatever its kind usually opens as.
func (s *AppState) openFileReveal(r EditorReveal) {
	s.OpenFile(r.Path)
	s.setSourceView(r.Path, PreviewKind(r.Path, "") != "table")
	s.EditorReveal.Set(r)
}

// setSourceView makes the file at path show its source, or what its kind usually opens as.
func (s *AppState) setSourceView(path string, on bool) {
	if s.sourceViews.GetUntracked()[path] == on {
		return
	}
	next := maps.Clone(s.sourceViews.GetUntracked())
	if on {
		next[path] = true
	} else {
		delete(next, path)
	}
	s.sourceViews.Set(next)
}

// outsideWorkspace reports whether the daemon refused err's path because it leaves the workspace.
func outsideWorkspace(err error) bool {
	return strings.Contains(err.Error(), "outside the workspace") || strings.Contains(err.Error(), "path escapes workspace")
}

// RevealInExplorer shows path in the Files tree: the explorer expands its ancestors and scrolls to it.
func (s *AppState) RevealInExplorer(path string) {
	if path == "" {
		return
	}
	s.ExplorerTab.Set("files")
	s.RevealFilePath.Set("")
	s.RevealFilePath.Set(path)
}

// FilesOnThisDevice reports whether the active host's files are on the device the app runs on, where its file manager can show them. A browser has no file manager to open.
func (s *AppState) FilesOnThisDevice() bool {
	return s.LocalProviderHost() && s.Scope.Env().OS() != core.OSWeb
}

// DragOut lets a view hand the file or folder rel names to another app: a path in the workspace on screen, or a full one. Files of another computer are not on this device, so there is nothing to drag; "Save to this device" fetches them.
func (s *AppState) DragOut(rel func() string) core.DesktopViewProps {
	return core.DesktopViewProps{DragFiles: func() []string {
		ws, file := s.SelectedWorkspace(), filepath.FromSlash(rel())
		if ws == nil || file == "" || !s.FilesOnThisDevice() {
			return nil
		}
		if !filepath.IsAbs(file) {
			file = filepath.Join(ws.Cwd, file)
		}
		return []string{file}
	}}
}

// RevealInFileManager shows a workspace file or folder in this device's file manager.
func (s *AppState) RevealInFileManager(rel string) {
	ws := s.SelectedWorkspace()
	if ws == nil {
		return
	}
	s.Scope.RevealFile(filepath.Join(ws.Cwd, filepath.FromSlash(rel)), func(err error) {
		if err != nil {
			s.NotifyError(locales.ExplorerRevealFailed(s.Scope, path.Base(rel), err.Error()))
		}
	})
}

// SaveFileHere copies a workspace file from its host to a place the user chooses on the device the app runs on.
func (s *AppState) SaveFileHere(e protocol.FileEntry) {
	cl, ws := s.Client(), s.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	name := path.Base(e.Path)
	if e.Size > protocol.MaxFileDownloadBytes {
		s.NotifyError(locales.ExplorerSaveTooLarge(s.Scope, name, FormatBytes(uint64(e.Size)), FormatBytes(protocol.MaxFileDownloadBytes)))
		return
	}
	s.NotifyInfo(locales.ExplorerSaveDownloading(s.Scope, name))
	cwd := ws.Cwd
	go func() {
		// Long enough for the largest file over a slow link.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		data, err := cl.DownloadFile(ctx, cwd, e.Path)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(locales.ExplorerSaveFailed(s.Scope, name, err.Error()))
				return
			}
			s.SaveHere(name, data)
		})
	}()
}

// SaveHere writes data to a place the user chooses on the device the app runs on.
func (s *AppState) SaveHere(name string, data []byte) {
	s.Scope.SaveFile(core.SaveOptions{Name: name, Data: data}, func(saved bool, _ string, err error) {
		switch {
		case err != nil:
			s.NotifyError(locales.ExplorerSaveFailed(s.Scope, name, err.Error()))
		case saved:
			s.NotifyInfo(locales.FileSaved(s.Scope, name))
		}
	})
}

// syncDirectory refreshes projects and sessions through cursor-based directory changes, so a reconnect transfers only what changed. The mirror is reset when the client talks to a different daemon.
func (s *AppState) syncDirectory(ctx context.Context, cl *client.Client) ([]protocol.Project, []protocol.SessionSnapshot, error) {
	serverID := cl.ServerInfo().ServerID
	s.mu.Lock()
	if s.dirMirror == nil || s.dirMirrorID != serverID {
		s.dirMirror = client.NewDirectoryMirror()
		s.dirMirrorID = serverID
	}
	mirror := s.dirMirror
	s.mu.Unlock()
	if _, err := mirror.Sync(ctx, cl); err != nil {
		return nil, nil, err
	}
	return mirror.Projects(), mirror.Sessions(), nil
}
