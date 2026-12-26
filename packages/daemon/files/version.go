//go:build !js

package files

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MaxEditableFileBytes caps versioned text writes, matching the largest file Read returns as text.
const MaxEditableFileBytes = 2 * 1024 * 1024

const fileTypeSampleBytes = 8192

var imageMimeTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
	".bmp":  "image/bmp",
	".ico":  "image/x-icon",
}

// fileRevision identifies file content: size and nanosecond mtime, plus a content hash for editable files so that a same-size rewrite within one mtime tick (or an atomic replace that preserves mtime) still changes the revision.
func fileRevision(info os.FileInfo, data []byte) string {
	rev := fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
	if data != nil {
		sum := sha256.Sum256(data)
		rev += ":" + hex.EncodeToString(sum[:8])
	}
	return rev
}

// readRevision computes the revision of an open regular file, hashing its content when it is small enough to edit.
func readRevision(full string, info os.FileInfo) (string, []byte, error) {
	if info.Size() > MaxEditableFileBytes {
		return fileRevision(info, nil), nil, nil
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", nil, err
	}
	// The file may have changed between Stat and ReadFile; hash what was read and size it consistently.
	if int64(len(data)) != info.Size() {
		if fresh, serr := os.Stat(full); serr == nil {
			info = fresh
		}
	}
	return fileRevision(info, data), data, nil
}

// classifyFile returns the file kind and MIME type from its extension and leading bytes.
func classifyFile(rel string, sample []byte) (kind, mimeType string) {
	ext := strings.ToLower(filepath.Ext(rel))
	if m, ok := imageMimeTypes[ext]; ok {
		return protocol.FileKindImage, m
	}
	if len(sample) > fileTypeSampleBytes {
		sample = sample[:fileTypeSampleBytes]
	}
	if isLikelyBinary(sample) {
		m := mime.TypeByExtension(ext)
		if m == "" {
			m = "application/octet-stream"
		}
		return protocol.FileKindBinary, m
	}
	m := mime.TypeByExtension(ext)
	if m == "" || !strings.HasPrefix(m, "text/") && m != "application/json" {
		m = "text/plain"
	}
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = m[:i]
	}
	return protocol.FileKindText, m
}

// isLikelyBinary reports NUL bytes or invalid UTF-8 in a sample, tolerating a multi-byte rune cut at the end of the sample.
func isLikelyBinary(sample []byte) bool {
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	if utf8.Valid(sample) {
		return false
	}
	for cut := 1; cut <= utf8.UTFMax-1 && cut < len(sample); cut++ {
		if utf8.Valid(sample[:len(sample)-cut]) {
			return false
		}
	}
	return true
}

func formatModTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// Version reports the current on-disk version of root/rel: ready with revision and kind, missing, or error.
func (s *Service) Version(root, rel string) protocol.FileVersion {
	cwd, _ := filepath.Abs(root)
	out := protocol.FileVersion{Cwd: cwd, Path: filepath.ToSlash(filepath.Clean(rel))}
	full, err := resolveSafe(root, rel)
	if err != nil {
		out.Status = protocol.FileVersionError
		out.Error = err.Error()
		return out
	}
	info, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			out.Status = protocol.FileVersionMissing
			return out
		}
		out.Status = protocol.FileVersionError
		out.Error = err.Error()
		return out
	}
	if !info.Mode().IsRegular() {
		out.Status = protocol.FileVersionError
		out.Error = "requested path is not a file"
		return out
	}
	rev, data, err := readRevision(full, info)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			out.Status = protocol.FileVersionMissing
			return out
		}
		out.Status = protocol.FileVersionError
		out.Error = err.Error()
		return out
	}
	if data == nil {
		data = readSample(full)
	}
	out.Status = protocol.FileVersionReady
	out.Size = info.Size()
	out.ModifiedAt = formatModTime(info.ModTime())
	out.Revision = rev
	out.Kind, out.MimeType = classifyFile(rel, data)
	return out
}

func readSample(full string) []byte {
	f, err := os.Open(full)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, fileTypeSampleBytes)
	n, _ := io.ReadFull(f, buf)
	return buf[:n]
}

// Save writes text content to root/rel only if the file still has expectedRevision (an empty expectedRevision requires the file to be absent). It writes through a temporary file and an atomic rename, preserving the file mode, and re-checks the revision right before the rename. A mismatch returns a conflict carrying the version found on disk instead of overwriting.
func (s *Service) Save(root, rel, content, expectedRevision string) protocol.FileSaveResult {
	if len(content) > MaxEditableFileBytes {
		return protocol.FileSaveResult{Status: protocol.FileSaveError, Error: "file is too large to edit"}
	}
	return s.save(root, rel, []byte(content), expectedRevision, false)
}

// SaveBytes is Save for content that need not be text, such as an Office document.
func (s *Service) SaveBytes(root, rel string, data []byte, expectedRevision string) protocol.FileSaveResult {
	return s.save(root, rel, data, expectedRevision, true)
}

func (s *Service) save(root, rel string, data []byte, expectedRevision string, binary bool) protocol.FileSaveResult {
	defer s.InvalidateGitStatus(root)
	full, err := resolveSafe(root, rel)
	if err != nil {
		return protocol.FileSaveResult{Status: protocol.FileSaveError, Error: err.Error()}
	}
	mode := os.FileMode(0o644)
	current := s.Version(root, rel)
	switch current.Status {
	case protocol.FileVersionError:
		return protocol.FileSaveResult{Status: protocol.FileSaveError, Error: current.Error}
	case protocol.FileVersionMissing:
		if expectedRevision != "" {
			return protocol.FileSaveResult{Status: protocol.FileSaveConflict, Version: current}
		}
	case protocol.FileVersionReady:
		if current.Revision != expectedRevision {
			return protocol.FileSaveResult{Status: protocol.FileSaveConflict, Version: current}
		}
		if current.Kind == protocol.FileKindBinary && !binary {
			return protocol.FileSaveResult{Status: protocol.FileSaveError, Error: "binary files cannot be edited"}
		}
		if info, err := os.Stat(full); err == nil {
			mode = info.Mode().Perm()
		}
	}

	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return protocol.FileSaveResult{Status: protocol.FileSaveError, Error: err.Error()}
	}
	var latest protocol.FileVersion
	err = replaceFile(full, data, mode, func() error {
		if latest = s.Version(root, rel); latest.Status != current.Status || latest.Revision != current.Revision {
			return errChangedMeanwhile
		}
		return nil
	})
	switch {
	case errors.Is(err, errChangedMeanwhile):
		return protocol.FileSaveResult{Status: protocol.FileSaveConflict, Version: latest}
	case err != nil:
		return protocol.FileSaveResult{Status: protocol.FileSaveError, Error: err.Error()}
	}
	return protocol.FileSaveResult{Status: protocol.FileSaveWritten, Version: s.Version(root, rel)}
}

var errChangedMeanwhile = errors.New("the file changed meanwhile")

// replaceFile writes data to the file full, or to the file it leads to when it is a link, through a temporary file and a rename, so the file always holds either its old content or all of the new. check, unless nil, can still call it off right before the rename.
func replaceFile(full string, data []byte, mode os.FileMode, check func() error) error {
	if target, err := filepath.EvalSymlinks(full); err == nil {
		full = target
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp := filepath.Join(filepath.Dir(full), ".kaji-"+uuid.NewString()+".tmp")
	defer os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	_ = os.Chmod(tmp, mode)
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	return os.Rename(tmp, full)
}

// CreateEntry creates an empty file or a directory called name inside parentRel and returns its workspace-relative path. It never overwrites an existing entry.
func (s *Service) CreateEntry(root, parentRel, name, kind string) (string, error) {
	defer s.InvalidateGitStatus(root)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "", errors.New("invalid name")
	}
	if strings.ContainsAny(name, `/\`) {
		return "", errors.New("name cannot contain path separators")
	}
	parent, err := resolveSafe(root, parentRel)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(parent)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("parent path is not a directory")
	}
	target := filepath.Join(parent, name)
	switch kind {
	case "directory":
		err = os.Mkdir(target, 0o755)
	case "file", "":
		var f *os.File
		f, err = os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			err = f.Close()
		}
	default:
		return "", fmt.Errorf("unknown entry kind %q", kind)
	}
	if errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("%q already exists", name)
	}
	if err != nil {
		return "", err
	}
	return relativeTo(root, target), nil
}

// Duplicate copies the file or directory at rel next to itself as "<base> copy<ext>", then "<base> copy 2<ext>" and so on, preserving modes, timestamps and symlinks.
func (s *Service) Duplicate(root, rel string) (string, error) {
	defer s.InvalidateGitStatus(root)
	src, err := resolveSafe(root, rel)
	if err != nil {
		return "", err
	}
	absRoot, _ := filepath.Abs(root)
	if src == absRoot {
		return "", errors.New("cannot duplicate the workspace root")
	}
	info, err := os.Lstat(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", errors.New("file or folder no longer exists")
		}
		return "", err
	}
	name := filepath.Base(src)
	ext := ""
	if !info.IsDir() {
		ext = filepath.Ext(name)
		if ext == name {
			ext = ""
		}
	}
	base := strings.TrimSuffix(name, ext)
	for n := 1; ; n++ {
		suffix := " copy"
		if n > 1 {
			suffix = fmt.Sprintf(" copy %d", n)
		}
		target := filepath.Join(filepath.Dir(src), base+suffix+ext)
		if _, err := os.Lstat(target); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		created, err := copyEntry(src, target)
		if err == nil {
			return relativeTo(root, target), nil
		}
		if !created {
			// Something else claimed this name between the check and the create: try the next one, and never remove an entry this call did not create.
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return "", err
		}
		_ = os.RemoveAll(target)
		return "", err
	}
}

// copyEntry copies src to dst, reporting whether dst itself was created so a failed copy only cleans up what it made.
func copyEntry(src, dst string) (bool, error) {
	info, err := os.Lstat(src)
	if err != nil {
		return false, err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		link, err := os.Readlink(src)
		if err != nil {
			return false, err
		}
		if err := os.Symlink(link, dst); err != nil {
			return false, err
		}
		return true, nil
	case info.IsDir():
		if err := os.Mkdir(dst, info.Mode().Perm()); err != nil {
			return false, err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return true, err
		}
		for _, e := range entries {
			if _, err := copyEntry(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return true, err
			}
		}
	default:
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("%s is not a regular file", src)
		}
		// It can be in the folder that is copied.
		if store.OwnFile(src) {
			return false, store.ErrOwnFile
		}
		in, err := os.Open(src)
		if err != nil {
			return false, err
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if err != nil {
			return false, err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return true, err
		}
		if err := out.Close(); err != nil {
			return true, err
		}
	}
	return true, os.Chtimes(dst, info.ModTime(), info.ModTime())
}

func relativeTo(root, full string) string {
	absRoot, _ := filepath.Abs(root)
	return relativeToAbs(absRoot, full)
}

func relativeToAbs(absRoot, full string) string {
	rel, err := filepath.Rel(absRoot, full)
	if err != nil {
		return filepath.ToSlash(full)
	}
	return filepath.ToSlash(rel)
}
