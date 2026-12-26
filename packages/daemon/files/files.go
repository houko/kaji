//go:build !js

package files

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Service provides safe workspace-scoped file listing, reading, writing, and directory search.
type Service struct {
	observerOnce sync.Once
	observer     *Observer

	gitMu   sync.RWMutex
	gitRuns map[string]*gitStatusRun // absolute workspace root -> its latest status read

	walkCache workspaceWalkCache
	trashed   trashedEntries

	extras atomic.Pointer[func(root string) []string] // see SetExtraDirs
}

func NewService() *Service { return &Service{} }

// Observer returns the service's shared file observer, creating it on first use.
func (s *Service) Observer() *Observer {
	s.observerOnce.Do(func() { s.observer = NewObserver(s) })
	return s.observer
}

// Close releases the file observer, if one was created.
func (s *Service) Close() {
	s.observerOnce.Do(func() {})
	if s.observer != nil {
		s.observer.Close()
	}
}

// resolveSafe is locate for an entry that is to be used, which a file of Kaji's own database must not be.
func resolveSafe(root, rel string) (string, error) {
	_, full, err := resolveSafeWithRoot(root, rel)
	return full, err
}

func resolveSafeWithRoot(root, rel string) (string, string, error) {
	absRoot, full, err := locateWithRoot(root, rel)
	if err == nil && store.OwnFile(full) {
		return "", "", store.ErrOwnFile
	}
	return absRoot, full, err
}

// locate finds the entry rel names in root. An absolute path names itself, so it must lie in root.
func locate(root, rel string) (string, error) {
	_, full, err := locateWithRoot(root, rel)
	return full, err
}

func locateWithRoot(root, rel string) (string, string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	cleanRel := filepath.Clean(rel)
	if filepath.IsAbs(cleanRel) {
		inside, ok := relativeInside(absRoot, cleanRel)
		if real, err := filepath.EvalSymlinks(absRoot); !ok && err == nil {
			inside, ok = relativeInside(real, cleanRel)
		}
		if !ok {
			return "", "", fmt.Errorf("%s is outside the workspace; give a path inside it, relative to its root", rel)
		}
		cleanRel = inside
	}
	if cleanRel == "." || cleanRel == "" {
		return absRoot, absRoot, nil
	}
	full := filepath.Join(absRoot, cleanRel)
	if full != absRoot && !strings.HasPrefix(full, absRoot+string(filepath.Separator)) {
		return "", "", errors.New("path escapes workspace root")
	}
	return absRoot, full, nil
}

// InWorkspace is how the workspace at root names the entry name: relative to root, in slashes. An absolute name must lie in root.
func InWorkspace(root, name string) (string, error) {
	full, err := locate(root, name)
	if err != nil {
		return "", err
	}
	return relativeTo(root, full), nil
}

func relativeInside(dir, path string) (string, bool) {
	rel, err := filepath.Rel(dir, path)
	return rel, err == nil && filepath.IsLocal(rel)
}

// hiddenEntries are the VCS, dependency and build folders the file tree leaves out.
var hiddenEntries = map[string]bool{".git": true, "node_modules": true, ".nsgo": true}

// List returns directory entries inside root/rel sorted directories-first, skipping heavy VCS/build dirs. A folder whose only entry is another folder comes as one entry with it, named "a/b" with the path of the innermost folder. The further folders of the workspace come last in the listing of its root.
func (s *Service) List(root, rel string) ([]protocol.FileEntry, error) {
	absRoot, dir, err := s.resolve(root, rel)
	if err != nil {
		return nil, err
	}
	var dirRel string
	if dir != absRoot {
		dirRel = relativeToAbs(absRoot, dir)
		if dirRel == "." {
			dirRel = ""
		}
	}
	states := s.gitStates(absRoot)
	out, err := listDirEntries(dir, dirRel, states)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b protocol.FileEntry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return compareLowerASCII(a.Name, b.Name)
	})
	if own, _ := filepath.Abs(root); absRoot != own {
		for i := range out {
			out[i].Path = filepath.ToSlash(filepath.Join(absRoot, filepath.FromSlash(out[i].Path)))
		}
	} else if dir == absRoot {
		out = append(out, s.extraEntries(root, out)...)
	}
	return out, nil
}

func compareLowerASCII(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		ca, cb := a[i], b[i]
		if ca >= 0x80 || cb >= 0x80 {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

// onlyFolderDir returns the name of the single visible subdirectory inside full, or ("", false).
func onlyFolderDir(full string) (string, bool) {
	f, err := os.Open(full)
	if err != nil {
		return "", false
	}
	defer f.Close()
	// Enough entries to meet a second one past every hidden one, however many the folder holds.
	entries, _ := f.ReadDir(len(hiddenEntries) + 2)
	var only os.DirEntry
	for _, inner := range entries {
		if hiddenEntries[inner.Name()] {
			continue
		}
		if only != nil || !inner.IsDir() {
			return "", false
		}
		only = inner
	}
	if only == nil {
		return "", false
	}
	return only.Name(), true
}

// Read reads a file within root and detects language + binary content.
func (s *Service) Read(root, rel string) (protocol.FileReadResponse, error) {
	_, full, err := s.resolve(root, rel)
	if err != nil {
		return protocol.FileReadResponse{}, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return protocol.FileReadResponse{}, err
	}
	if info.IsDir() {
		return protocol.FileReadResponse{}, errors.New("cannot read a directory")
	}
	// Opening a named pipe waits for somebody to write into it.
	if !info.Mode().IsRegular() {
		return protocol.FileReadResponse{}, errors.New("requested path is not a file")
	}
	if info.Size() > MaxEditableFileBytes {
		kind, mimeType := classifyFile(rel, readSample(full))
		return protocol.FileReadResponse{
			Path:       rel,
			Size:       info.Size(),
			Binary:     true,
			Revision:   fileRevision(info, nil),
			ModifiedAt: formatModTime(info.ModTime()),
			Kind:       kind,
			MimeType:   mimeType,
		}, nil
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return protocol.FileReadResponse{}, err
	}
	if int64(len(b)) != info.Size() {
		if fresh, serr := os.Stat(full); serr == nil {
			info = fresh
		}
	}
	isBinary := !utf8.Valid(b) || bytes.IndexByte(b[:min(512, len(b))], 0) >= 0
	kind, mimeType := classifyFile(rel, b)
	resp := protocol.FileReadResponse{
		Path:       rel,
		Language:   DetectLanguage(rel),
		Size:       info.Size(),
		Binary:     isBinary,
		Revision:   fileRevision(info, b),
		ModifiedAt: formatModTime(info.ModTime()),
		Kind:       kind,
		MimeType:   mimeType,
	}
	if !isBinary {
		resp.Content = string(b)
	}
	return resp, nil
}

// Write creates or updates a file within root.
func (s *Service) Write(root, rel, content string) error {
	return s.WriteBytes(root, rel, []byte(content))
}

// WriteBytes creates or updates raw file bytes within root.
func (s *Service) WriteBytes(root, rel string, data []byte) error {
	defer s.changed(root, rel)
	base, full, err := s.resolve(root, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	if err := ignoreUploads(base, filepath.Dir(full)); err != nil {
		return err
	}
	info, err := os.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return os.WriteFile(full, data, 0o644)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("requested path is not a file")
	}
	// Replacing a file takes no permission to write to it, which its owner may have withheld.
	f, err := os.OpenFile(full, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_ = f.Close()
	return replaceFile(full, data, info.Mode().Perm(), nil)
}

// ignoreUploads keeps attachments out of git when dir is root's upload directory: they are no part of the project, so they must not be committed with its changes nor make its worktree count as changed. The rule lives in the directory itself, which leaves the project's own ignore files alone.
func ignoreUploads(root, dir string) error {
	uploads, err := resolveSafe(root, protocol.AttachmentUploadDir)
	if err != nil || dir != uploads {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".gitignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString("*\n")
	return errors.Join(err, f.Close())
}

// ReadBytes reads raw file bytes within root (up to 16 MiB).
func (s *Service) ReadBytes(root, rel string) ([]byte, error) {
	_, full, err := s.resolve(root, rel)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("cannot read a directory")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("requested path is not a file")
	}
	if info.Size() > protocol.MaxFileDownloadBytes {
		return nil, errors.New("file exceeds 16 MiB transfer limit")
	}
	return os.ReadFile(full)
}

// ReadRange reads up to length bytes of a file within root from offset on, at most one download's worth, and returns the size of the whole file with them.
func (s *Service) ReadRange(root, rel string, offset, length int64) (data []byte, size int64, err error) {
	if offset < 0 || length <= 0 || length > protocol.MaxFileDownloadBytes {
		return nil, 0, errors.New("the range of the file is invalid")
	}
	_, full, err := s.resolve(root, rel)
	if err != nil {
		return nil, 0, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return nil, 0, err
	}
	// Opening a pipe would wait for its other end.
	if !info.Mode().IsRegular() {
		return nil, 0, errors.New("only a file can be read in parts")
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	if info, err = f.Stat(); err != nil {
		return nil, 0, err
	}
	data = make([]byte, min(length, max(info.Size()-offset, 0)))
	n, err := f.ReadAt(data, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	return data[:n], info.Size(), nil
}

// Delete removes a file, or a folder with everything in it, for good. The workspace root itself is refused, and an entry that is not there is an error rather than a success.
func (s *Service) Delete(root, rel string) error {
	defer s.changed(root, rel)
	full, err := s.deletable(root, rel)
	if err != nil {
		return err
	}
	return os.RemoveAll(full)
}

// deletable finds the entry rel of root that is to be removed.
func (s *Service) deletable(root, rel string) (string, error) {
	base, full, err := s.resolve(root, rel)
	if err != nil {
		return "", err
	}
	if full == base {
		return "", errors.New("cannot delete the workspace root")
	}
	_, err = os.Lstat(full)
	return full, err
}

// Rename moves oldRel to newRel. It never replaces an existing entry, not even another link to the same file; a change of case alone is allowed, though a case-insensitive disk already finds the new name.
func (s *Service) Rename(root, oldRel, newRel string) error {
	defer s.changed(root, oldRel, newRel)
	oldBase, oldFull, err := s.resolve(root, oldRel)
	if err != nil {
		return err
	}
	newBase, newFull, err := s.resolve(root, newRel)
	if err != nil {
		return err
	}
	if oldFull == oldBase || newFull == newBase {
		return errors.New("cannot rename the workspace root")
	}
	if oldFull != newFull {
		// Lstat, so that a link counts as taken even when it leads nowhere.
		target, err := os.Lstat(newFull)
		if err == nil {
			source, err := os.Lstat(oldFull)
			if err != nil {
				return err
			}
			if !os.SameFile(source, target) || !strings.EqualFold(oldFull, newFull) {
				return fmt.Errorf("%q already exists", filepath.Base(newFull))
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return os.Rename(oldFull, newFull)
}

// SuggestDirectories searches either cwd (relative workspace entries) or user home (absolute project paths).
func (s *Service) SuggestDirectories(cwd, query string, limit int) []protocol.DirectorySuggestion {
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 50)
	q := strings.ToLower(strings.TrimSpace(query))
	var out []protocol.DirectorySuggestion

	if cwd != "" {
		absRoot, err := filepath.Abs(cwd)
		if err != nil {
			return nil
		}
		visit := func(path string, d os.DirEntry, err error) error {
			if err != nil || path == absRoot {
				return nil
			}
			name := d.Name()
			if d.IsDir() && (name == ".git" || name == "node_modules" || name == ".nsgo" || name == "dist") {
				return filepath.SkipDir
			}
			relSlash := filepath.ToSlash(path)
			if rel, ok := relativeInside(absRoot, path); ok {
				relSlash = filepath.ToSlash(rel)
			}
			if q == "" || strings.Contains(strings.ToLower(relSlash), q) {
				out = append(out, protocol.DirectorySuggestion{
					Path:  relSlash,
					Name:  name,
					IsDir: d.IsDir(),
				})
				if len(out) >= limit {
					return filepath.SkipAll
				}
			}
			return nil
		}
		_ = filepath.WalkDir(absRoot, visit)
		for _, dir := range s.searchDirs(cwd) {
			if len(out) < limit {
				_ = filepath.WalkDir(dir, visit)
			}
		}
		return out
	}

	// Host project directory discovery under home/Workspace or home.
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	searchRoot := home
	if strings.HasPrefix(query, "/") || strings.HasPrefix(query, "~") {
		expanded := query
		if strings.HasPrefix(expanded, "~") {
			expanded = filepath.Join(home, strings.TrimPrefix(expanded, "~"))
		}
		if info, err := os.Stat(expanded); err == nil && info.IsDir() {
			searchRoot = expanded
			q = ""
		} else {
			searchRoot = filepath.Dir(expanded)
			q = strings.ToLower(filepath.Base(expanded))
		}
	}
	entries, err := os.ReadDir(searchRoot)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Name()), q) {
			continue
		}
		full := filepath.Join(searchRoot, e.Name())
		_, gitErr := os.Stat(filepath.Join(full, ".git"))
		out = append(out, protocol.DirectorySuggestion{
			Path:  full,
			Name:  e.Name(),
			IsDir: true,
			IsGit: gitErr == nil,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

// DetectLanguage maps file extensions to Chroma/editor language names.
func DetectLanguage(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".go":
		return "go"
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx", ".mjs":
		return "javascript"
	case ".rs":
		return "rust"
	case ".py":
		return "python"
	case ".yaml", ".yml":
		return "yaml"
	case ".json":
		return "json"
	case ".md", ".markdown":
		return "markdown"
	case ".sh", ".zsh", ".bash":
		return "bash"
	case ".sql":
		return "sql"
	case ".css":
		return "css"
	case ".html", ".htm":
		return "html"
	case ".toml":
		return "toml"
	case ".swift":
		return "swift"
	case ".kt":
		return "kotlin"
	case ".java":
		return "java"
	case ".c", ".h":
		return "c"
	case ".cpp", ".cc", ".hpp":
		return "cpp"
	default:
		return "plaintext"
	}
}
