//go:build !js

package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewFile is a file that is being added to a workspace. It holds its name from the start, so nothing else can take it meanwhile.
type NewFile struct {
	service       *Service
	workspace     string
	root          *os.Root
	name          string
	file          *os.File
	size, written int64
}

// path is how the workspace names the file.
func (f *NewFile) path() string { return nameIn(f.workspace, f.root, f.name) }

// nameIn is how the workspace at root names the slash-separated name in the opened folder in.
func nameIn(root string, in *os.Root, name string) string {
	return nameOf(root, in.Name(), filepath.Join(in.Name(), filepath.FromSlash(name)))
}

// AddFile starts a file of size bytes at rel in the workspace at root, or next to what is there already under the next free name. Folders on the way are made. No link leads out of the workspace.
func (s *Service) AddFile(root, rel string, size int64, executable bool) (*NewFile, error) {
	if size < 0 || size > protocol.MaxFileAddBytes {
		return nil, fmt.Errorf("a file may have at most %s", protocol.FormatBytes(protocol.MaxFileAddBytes))
	}
	mode := fs.FileMode(0o644)
	if executable {
		mode = 0o755
	}
	f := &NewFile{service: s, workspace: root, size: size}
	var err error
	f.root, f.name, err = s.addEntry(root, rel, false, func(in *os.Root, name string) (err error) {
		f.file, err = in.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		return err
	})
	if err != nil {
		return nil, err
	}
	return f, nil
}

// AddFolder makes an empty folder at rel in the workspace at root, or next to what is there already under the next free name, and returns its path.
func (s *Service) AddFolder(root, rel string) (string, error) {
	defer s.changed(root, rel)
	in, name, err := s.addEntry(root, rel, true, func(in *os.Root, name string) error { return in.Mkdir(name, 0o755) })
	if err != nil {
		return "", err
	}
	return nameIn(root, in, name), in.Close()
}

// addEntry has create make the entry rel, trying the next name while one is taken, and returns the opened folder of the workspace with the entry's slash-separated path in it.
func (s *Service) addEntry(root, rel string, folder bool, create func(in *os.Root, name string) error) (*os.Root, string, error) {
	absRoot, full, err := s.resolve(root, rel)
	if err != nil {
		return nil, "", err
	}
	name, ok := relativeInside(absRoot, full)
	if !ok || name == "." {
		return nil, "", errors.New("a new file needs a name")
	}
	in, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, "", err
	}
	if dir := filepath.Dir(name); dir != "." {
		err = in.MkdirAll(dir, 0o755)
	}
	stem, ext := name, ""
	if !folder {
		stem, ext = splitExt(name)
	}
	for n := 2; err == nil; n++ {
		if err = create(in, name); err == nil {
			return in, filepath.ToSlash(name), nil
		}
		if errors.Is(err, fs.ErrExist) {
			name, err = fmt.Sprintf("%s (%d)%s", stem, n, ext), nil
		}
	}
	_ = in.Close()
	return nil, "", err
}

// splitExt splits name before its ending. A name that starts with its only dot has none.
func splitExt(name string) (stem, ext string) {
	base := path.Base(filepath.ToSlash(name))
	ext = path.Ext(base)
	if tar := path.Ext(strings.TrimSuffix(base, ext)); tar == ".tar" {
		ext = tar + ext
	}
	if ext == base {
		ext = ""
	}
	return strings.TrimSuffix(name, ext), ext
}

// Write adds p to the file.
func (f *NewFile) Write(p []byte) (int, error) {
	if f.written+int64(len(p)) > f.size {
		return 0, errors.New("the file is larger than announced")
	}
	n, err := f.file.Write(p)
	f.written += int64(n)
	return n, err
}

// Finish closes the complete file and returns its path in the workspace. A file that did not arrive whole is removed.
func (f *NewFile) Finish() (string, error) {
	if f.written != f.size {
		f.Abort()
		return "", fmt.Errorf("only %d of %d bytes arrived", f.written, f.size)
	}
	if err := f.file.Close(); err != nil {
		f.Abort()
		return "", err
	}
	f.service.changed(f.workspace, f.path())
	return f.path(), f.root.Close()
}

// Abort removes what arrived of the file.
func (f *NewFile) Abort() {
	_ = f.file.Close()
	_ = f.root.Remove(filepath.FromSlash(f.name))
	_ = f.root.Close()
	f.service.changed(f.workspace, f.path())
}
