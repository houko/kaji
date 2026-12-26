//go:build !js

package files

import (
	"path/filepath"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetExtraDirs installs what names the further folders of the workspace at root (see protocol.Workspace.ExtraDirs). Entries in them are named by their absolute paths.
func (s *Service) SetExtraDirs(fn func(root string) []string) { s.extras.Store(&fn) }

func (s *Service) extraDirs(root string) []string {
	if fn := s.extras.Load(); fn != nil {
		return (*fn)(root)
	}
	return nil
}

// resolve finds the entry rel names in the workspace at root or, by its absolute path, in one of its further folders. base is the folder of the two that holds it, and full the entry.
func (s *Service) resolve(root, rel string) (base, full string, err error) {
	if dir := s.extraDirOf(root, rel); dir != "" {
		return resolveSafeWithRoot(dir, rel)
	}
	return resolveSafeWithRoot(root, rel)
}

// extraDirOf is the further folder of the workspace at root that holds rel, "" for a path in the workspace's own folder.
func (s *Service) extraDirOf(root, rel string) string {
	rel = filepath.Clean(rel)
	if !filepath.IsAbs(rel) {
		return ""
	}
	for _, dir := range s.extraDirs(root) {
		if _, err := locate(dir, rel); err == nil {
			return dir
		}
	}
	return ""
}

// nameOf is how the workspace at root names the entry full, which lies in base: relative to root in slashes, or absolute in a further folder.
func nameOf(root, base, full string) string {
	if absRoot, _ := filepath.Abs(root); base != absRoot {
		return filepath.ToSlash(full)
	}
	return relativeToAbs(base, full)
}

// changed makes the next listing read Git again where the entries rels of the workspace at root lie.
func (s *Service) changed(root string, rels ...string) {
	s.InvalidateGitStatus(root)
	for _, rel := range rels {
		if dir := s.extraDirOf(root, rel); dir != "" {
			s.InvalidateGitStatus(dir)
		}
	}
}

// extraEntries are the further folders of the workspace at root as entries of its tree. One whose name another entry has already is shown with the folder it lies in.
func (s *Service) extraEntries(root string, own []protocol.FileEntry) []protocol.FileEntry {
	dirs := s.extraDirs(root)
	taken := func(at int, name string) bool {
		if slices.ContainsFunc(own, func(e protocol.FileEntry) bool { return e.Name == name }) {
			return true
		}
		for i, dir := range dirs {
			if i != at && filepath.Base(dir) == name {
				return true
			}
		}
		return false
	}
	var out []protocol.FileEntry
	for i, dir := range dirs {
		name := filepath.Base(dir)
		if taken(i, name) {
			name += " (" + filepath.Base(filepath.Dir(dir)) + ")"
		}
		e := protocol.FileEntry{Name: name, Path: filepath.ToSlash(dir), IsDir: true, Extra: true}
		if meta := fastLstat(dir); meta.exists {
			e.ModTime = time.Unix(0, meta.modNano).UTC()
		}
		out = append(out, e)
	}
	return out
}

// searchDirs are the folders a search of the workspace at root goes through. Kaji's own data is left out.
func (s *Service) searchDirs(root string) []string {
	var out []string
	for _, dir := range s.extraDirs(root) {
		if full, err := resolveSafe(dir, "."); err == nil {
			out = append(out, full)
		}
	}
	return out
}
