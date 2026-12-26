package state

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxCopiedFiles is how many files one copy may have. More, such as a node_modules, is hardly meant.
const maxCopiedFiles = 2000

// FileCopy is what the user dropped or picked on this device, on its way into a folder of a workspace.
type FileCopy struct {
	ID                  uint64
	HostID, WorkspaceID string
	// Dir is the folder it goes to, "" for the workspace itself.
	Dir string
	// Name is the file on its way, "" while the copy waits or once it ended.
	Name        string
	Done, Files int
	Sent, Bytes int64
	// Failed is what did not arrive. The copy stays until the user tries again or lets it go.
	Failed []FileCopyFailure
	Ended  bool

	cwd string
}

// FileCopyFailure is a file or folder that did not arrive.
type FileCopyFailure struct {
	Name, Reason string
	entry        *copyEntry
}

// CanRetry reports whether trying again may bring something of what is missing.
func (c FileCopy) CanRetry() bool {
	return slices.ContainsFunc(c.Failed, func(f FileCopyFailure) bool { return f.entry != nil })
}

// copyEntry is one file, or one folder with everything in it.
type copyEntry struct {
	// path is where it goes: from the workspace, or from the folder that holds it.
	path       string
	folder     bool
	inside     []copyEntry
	size       int64
	executable bool
	open       func() (io.ReadCloser, error)
}

func (e copyEntry) count() (files int, bytes int64) {
	if !e.folder {
		return 1, e.size
	}
	for _, in := range e.inside {
		n, b := in.count()
		files, bytes = files+n, bytes+b
	}
	return files, bytes
}

// DropFiles copies the files and folders of a drop into the folder dir of the workspace on screen. Nothing there is replaced: what has a name that is taken gets the next free one. What is in dir already stays as it is, as in a file manager. shown hears what was added at the top of dir, once, on the graph goroutine.
func (s *AppState) DropFiles(dir string, uris []string, shown func(paths []string)) {
	into := ""
	if ws := s.SelectedWorkspace(); ws != nil && s.FilesOnThisDevice() {
		into = filepath.Join(ws.Cwd, filepath.FromSlash(dir))
	}
	s.copyFiles(dir, shown, func(r *copyReader) {
		for _, uri := range uris {
			if p, err := droppedPath(uri, runtime.GOOS == "windows"); err != nil {
				r.fail(path.Base(uri), err)
			} else if p != "" && into != "" && (sameFolder(p, into) || sameFolder(filepath.Dir(p), into)) {
				continue
			} else if p != "" {
				r.local(p)
			} else if f, err := core.FileFromURL(uri); err != nil {
				r.fail(path.Base(uri), err)
			} else {
				r.picked(f)
			}
		}
	})
}

// sameFolder reports whether a and b are one folder, whatever links lead to it.
func sameFolder(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// AddFiles copies picked files as DropFiles copies dropped ones.
func (s *AppState) AddFiles(dir string, files []core.File, shown func(paths []string)) {
	s.copyFiles(dir, shown, func(r *copyReader) {
		for _, f := range files {
			r.picked(f)
		}
	})
}

// droppedPath is the path a file: URL of a drop names, a folder's too, which core.FileFromURL does not open. It is "" for the web's blob: URLs.
func droppedPath(raw string, windows bool) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" {
		return "", err
	}
	local := u.Host == "" || strings.EqualFold(u.Host, "localhost")
	switch {
	case !strings.HasPrefix(u.Path, "/"), !local && !windows:
		return "", fmt.Errorf("%q names no file on this computer", raw)
	case !windows:
		return u.Path, nil
	case !local:
		return strings.ReplaceAll("//"+u.Host+u.Path, "/", `\`), nil
	}
	return strings.ReplaceAll(strings.TrimPrefix(u.Path, "/"), "/", `\`), nil
}

// copyReader finds out what a copy holds, before any of it is sent.
type copyReader struct {
	msgs    locales.Messages
	entries []copyEntry
	failed  []FileCopyFailure
	files   int
	links   int
}

func (r *copyReader) fail(name string, err error) {
	r.failed = append(r.failed, FileCopyFailure{Name: name, Reason: plainFileError(err)})
}

// plainFileError leaves out the path of this device, which the name before it says well enough.
func plainFileError(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return err.Error()
}

func (r *copyReader) picked(f core.File) {
	if f.Path != "" {
		r.local(f.Path)
		return
	}
	r.files++
	if f.Size > protocol.MaxFileAddBytes {
		r.tooLarge(f.Name)
		return
	}
	r.entries = append(r.entries, copyEntry{path: path.Base(f.Name), size: f.Size, open: f.Open})
}

func (r *copyReader) tooLarge(name string) {
	r.fail(name, errors.New(r.msgs.ExplorerAddTooLarge(protocol.FormatBytes(protocol.MaxFileAddBytes))))
}

// local reads the file or folder disk of this device. A link that was dropped itself stands for what it leads to.
func (r *copyReader) local(disk string) {
	info, err := os.Stat(disk)
	if err != nil {
		r.fail(filepath.Base(disk), err)
		return
	}
	name := filepath.Base(disk)
	if !info.IsDir() {
		if e, ok := r.file(disk, name, info); ok {
			r.entries = append(r.entries, e)
		}
		return
	}
	folder := copyEntry{path: name, folder: true}
	r.folder(disk, "", &folder.inside)
	r.entries = append(r.entries, folder)
}

func (r *copyReader) file(disk, name string, info fs.FileInfo) (copyEntry, bool) {
	switch r.files++; {
	case !info.Mode().IsRegular():
		r.fail(name, errors.New(r.msgs.ExplorerAddNotAFile()))
	case info.Size() > protocol.MaxFileAddBytes:
		r.tooLarge(name)
	default:
		return copyEntry{path: name, size: info.Size(), executable: runtime.GOOS != "windows" && info.Mode()&0o111 != 0, open: func() (io.ReadCloser, error) { return os.Open(disk) }}, true
	}
	return copyEntry{}, false
}

// folder adds what is in the folder disk, at rel in the one that was dropped. Links in it are left out, as they may lead anywhere.
func (r *copyReader) folder(disk, rel string, into *[]copyEntry) {
	if r.files > maxCopiedFiles {
		return
	}
	list, err := os.ReadDir(disk)
	if err != nil {
		r.fail(filepath.Base(disk), err)
		return
	}
	empty := true
	for _, d := range list {
		at, p := filepath.Join(disk, d.Name()), path.Join(rel, d.Name())
		switch {
		case d.Name() == ".DS_Store":
			continue
		case d.IsDir():
			r.folder(at, p, into)
		case !d.Type().IsRegular():
			r.links++
			continue
		default:
			info, err := d.Info()
			if err != nil {
				r.fail(p, err)
			} else if e, ok := r.file(at, p, info); ok {
				*into = append(*into, e)
			}
		}
		empty = false
	}
	// The folders of files are made with them.
	if empty && rel != "" {
		*into = append(*into, copyEntry{path: rel, folder: true})
	}
}

func (s *AppState) copyFiles(dir string, shown func([]string), read func(*copyReader)) {
	cl, ws := s.Client(), s.SelectedWorkspace()
	if ws == nil {
		return
	}
	if cl == nil {
		s.NotifyError(locales.ExplorerAddOffline(s.Scope))
		return
	}
	if !cl.ServerInfo().Features.AddFiles {
		s.NotifyError(locales.ExplorerAddHostOutdated(s.Scope, s.ActiveHostName()))
		return
	}
	s.nextFileCopy++
	msgs := locales.For(s.Scope)
	c := FileCopy{ID: s.nextFileCopy, HostID: s.ActiveHostID.GetUntracked(), WorkspaceID: ws.ID, Dir: dir, cwd: ws.Cwd}
	s.runFileCopy(cl, c, shown, func() *copyReader {
		r := &copyReader{msgs: msgs}
		read(r)
		for i := range r.entries {
			r.entries[i].path = path.Join(dir, r.entries[i].path)
		}
		return r
	})
}

// RetryFileCopy sends what did not arrive once more.
func (s *AppState) RetryFileCopy(id uint64) {
	list := s.FileCopies.GetUntracked()
	i := slices.IndexFunc(list, func(c FileCopy) bool { return c.ID == id })
	if i < 0 || !list[i].Ended {
		return
	}
	c := list[i]
	cl := s.HostClient(c.HostID)
	if cl == nil {
		s.NotifyError(locales.ExplorerAddOffline(s.Scope))
		return
	}
	again := &copyReader{}
	for _, f := range c.Failed {
		if f.entry != nil {
			again.entries = append(again.entries, *f.entry)
		} else {
			again.failed = append(again.failed, f)
		}
	}
	s.runFileCopy(cl, FileCopy{ID: id, HostID: c.HostID, WorkspaceID: c.WorkspaceID, Dir: c.Dir, cwd: c.cwd}, nil, func() *copyReader { return again })
}

// CancelFileCopy stops a copy, which keeps what has arrived, and takes an ended one off the screen.
func (s *AppState) CancelFileCopy(id uint64) {
	if stop := s.stopFileCopy[id]; stop != nil {
		stop()
		return
	}
	s.FileCopies.Update(func(list []FileCopy) []FileCopy {
		return slices.DeleteFunc(slices.Clone(list), func(c FileCopy) bool { return c.ID == id })
	})
}

// putFileCopy shows c as it is now.
func (s *AppState) putFileCopy(c FileCopy) {
	s.FileCopies.Update(func(list []FileCopy) []FileCopy {
		list = slices.Clone(list)
		if i := slices.IndexFunc(list, func(o FileCopy) bool { return o.ID == c.ID }); i >= 0 {
			list[i] = c
			return list
		}
		return append(list, c)
	})
}

func (s *AppState) runFileCopy(cl *client.Client, c FileCopy, shown func([]string), read func() *copyReader) {
	ctx, cancel := context.WithCancel(context.Background())
	s.stopFileCopy[c.ID] = cancel
	s.putFileCopy(c)
	go func() {
		defer cancel()
		r := read()
		run := fileCopyRun{ctx: ctx, cl: cl, copy: c, show: func(c FileCopy) { s.Scope.Post(func() { s.putFileCopy(c) }) }}
		tooMany := r.files > maxCopiedFiles
		if !tooMany {
			run.send(s.fileCopyTurn, r)
		}
		stopped := ctx.Err() != nil
		s.Scope.Post(func() {
			delete(s.stopFileCopy, c.ID)
			s.endFileCopy(run.copy, run.added, r.links, tooMany, stopped, shown)
		})
	}()
}

// endFileCopy says how a copy ended. What did not arrive stays on screen with its workspace.
func (s *AppState) endFileCopy(c FileCopy, added []string, links int, tooMany, stopped bool, shown func([]string)) {
	c.Ended, c.Name = true, ""
	if stopped {
		c.Failed = nil
	}
	if s.putFileCopy(c); len(c.Failed) == 0 {
		s.CancelFileCopy(c.ID)
	}
	dir := path.Base(c.Dir)
	if c.Dir == "" {
		dir = path.Base(filepath.ToSlash(c.cwd))
	}
	here := s.ActiveHostID.GetUntracked() == c.HostID && s.SelectedWorkspaceID.GetUntracked() == c.WorkspaceID
	switch {
	case tooMany:
		s.NotifyError(locales.ExplorerAddTooMany(s.Scope, strconv.Itoa(maxCopiedFiles)))
	case stopped:
		s.NotifyInfo(locales.ExplorerAddStopped(s.Scope, c.Done, dir))
	case len(c.Failed) > 0 && !here:
		s.NotifyError(locales.ExplorerAddFailedElsewhere(s.Scope, len(c.Failed), dir))
	case len(added) > 0 && len(c.Failed) == 0:
		text := locales.ExplorerAdded(s.Scope, len(added), dir)
		if len(added) == 1 {
			text = locales.ExplorerAddedOne(s.Scope, path.Base(added[0]), dir)
		}
		if links > 0 {
			text += " " + locales.ExplorerAddLinksLeftOut(s.Scope, links)
		}
		s.NotifyInfo(text)
	}
	if !here || len(added) == 0 {
		return
	}
	if shown != nil {
		shown(added)
	}
	if ws := s.SelectedWorkspace(); ws != nil {
		s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
	}
}

// fileCopyRun is a copy on its way. It lives on one goroutine.
type fileCopyRun struct {
	ctx   context.Context
	cl    *client.Client
	copy  FileCopy
	show  func(FileCopy)
	added []string // what arrived at the top of the folder
	shown time.Time
	sent  int64 // of the files that ended
}

// send sends what r found, one file after the other and one copy after the other.
func (r *fileCopyRun) send(turn semaphore, from *copyReader) {
	r.copy.Failed = from.failed
	for _, e := range from.entries {
		n, b := e.count()
		r.copy.Files, r.copy.Bytes = r.copy.Files+n, r.copy.Bytes+b
	}
	r.show(r.copy)
	if !turn.take(r.ctx) {
		return
	}
	defer turn.give()
	for _, e := range from.entries {
		if r.ctx.Err() != nil {
			return
		}
		at, ok := r.entry(e)
		if !ok {
			continue
		}
		r.added = append(r.added, at)
		for _, in := range e.inside {
			if r.ctx.Err() != nil {
				return
			}
			in.path = path.Join(at, in.path)
			r.entry(in)
		}
	}
}

// entry adds one file or an empty folder and returns where it is.
func (r *fileCopyRun) entry(e copyEntry) (string, bool) {
	at, err := r.add(e)
	files, bytes := e.count()
	if err == nil && e.folder {
		// What is in it comes after it and counts by itself.
		return at, true
	}
	if r.sent += bytes; r.ctx.Err() != nil {
		return "", false
	}
	if err != nil {
		r.copy.Failed = append(slices.Clone(r.copy.Failed), FileCopyFailure{Name: strings.TrimPrefix(strings.TrimPrefix(e.path, r.copy.Dir), "/"), Reason: plainFileError(err), entry: &e})
	} else {
		r.copy.Done += files
	}
	r.copy.Sent = r.sent
	r.show(r.copy)
	return at, err == nil
}

func (r *fileCopyRun) add(e copyEntry) (string, error) {
	if e.folder {
		return r.cl.AddFolder(r.ctx, r.copy.cwd, e.path)
	}
	r.copy.Name = path.Base(e.path)
	f, err := e.open()
	if err != nil {
		return "", err
	}
	defer f.Close()
	return r.cl.AddFile(r.ctx, r.copy.cwd, e.path, f, e.size, e.executable, func(n int64) {
		if time.Since(r.shown) < 100*time.Millisecond {
			return
		}
		r.shown = time.Now()
		r.copy.Sent = r.sent + n
		r.show(r.copy)
	})
}

// semaphore lets one copy at a time through.
type semaphore chan struct{}

func (s semaphore) take(ctx context.Context) bool {
	select {
	case s <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s semaphore) give() { <-s }
