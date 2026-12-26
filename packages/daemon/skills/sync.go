//go:build !js

package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
)

// managedManifestName records the files Kaji wrote into an installed skill and their hashes, so a later sync removes only files Kaji owns and the user has not edited.
const managedManifestName = ".kaji-managed-files.json"

// errNotDir is returned when an ancestor of a skill path is a regular file, which means no skill directory can exist below it.
var errNotDir = syscall.ENOTDIR

type managedManifest struct {
	Version int               `json:"version"`
	Files   map[string]string `json:"files"`
}

type dirStamp struct {
	path        string
	modTimeNano int64
}

type fileStamp struct {
	path        string
	rel         string
	size        int64
	modTimeNano int64
}

type cachedInstalledDir struct {
	dirs  []dirStamp
	files []fileStamp
	sums  skillFiles
}

type cachedManifest struct {
	size        int64
	modTimeNano int64
	manifest    *managedManifest
}

var (
	installedCacheMu     sync.RWMutex
	installedDirCache    = make(map[string]*cachedInstalledDir)
	managedManifestCache = make(map[string]cachedManifest)
)

func invalidateInstalledSkillCache(dir string) {
	installedCacheMu.Lock()
	delete(installedDirCache, dir)
	delete(managedManifestCache, filepath.Join(dir, managedManifestName))
	installedCacheMu.Unlock()
}

func (c *cachedInstalledDir) valid() bool {
	for _, d := range c.dirs {
		st := lstatFast(d.path)
		if !st.exists || !st.isDir || st.modNano != d.modTimeNano {
			return false
		}
	}
	for _, f := range c.files {
		st := lstatFast(f.path)
		if !st.exists || !st.isReg || st.size != f.size || st.modNano != f.modTimeNano {
			return false
		}
	}
	return true
}

// hashInstalledSkill hashes every regular file under dir except the managed manifest; it returns nil when dir is not a directory.
func hashInstalledSkill(dir string) (skillFiles, error) {
	installedCacheMu.RLock()
	cached := installedDirCache[dir]
	installedCacheMu.RUnlock()
	if cached != nil && cached.valid() {
		return cached.sums, nil
	}

	if st := statFast(dir); !st.exists || !st.isDir {
		if cached != nil {
			invalidateInstalledSkillCache(dir)
		}
		return nil, nil
	}

	var prevFiles map[string]fileStamp
	if cached != nil {
		prevFiles = make(map[string]fileStamp, len(cached.files))
		for _, f := range cached.files {
			prevFiles[f.path] = f
		}
	}

	files := skillFiles{}
	var dirs []dirStamp
	var stamps []fileStamp
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			fi, ierr := d.Info()
			if ierr != nil {
				return ierr
			}
			dirs = append(dirs, dirStamp{path: p, modTimeNano: fi.ModTime().UnixNano()})
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == managedManifestName {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		sz := fi.Size()
		mt := fi.ModTime().UnixNano()
		if prev, ok := prevFiles[p]; ok && prev.size == sz && prev.modTimeNano == mt {
			if sum, ok := cached.sums[prev.rel]; ok {
				files[rel] = sum
				stamps = append(stamps, fileStamp{path: p, rel: rel, size: sz, modTimeNano: mt})
				return nil
			}
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[rel] = sha256Hex(b)
		stamps = append(stamps, fileStamp{path: p, rel: rel, size: sz, modTimeNano: mt})
		return nil
	})
	if err != nil {
		return files, err
	}
	installedCacheMu.Lock()
	installedDirCache[dir] = &cachedInstalledDir{dirs: dirs, files: stamps, sums: files}
	installedCacheMu.Unlock()
	return files, nil
}

// bundleMatches reports whether every bundled file is present on disk with the same content. Extra files the user added are allowed.
func bundleMatches(bundle, disk skillFiles) bool {
	for rel, sum := range bundle {
		if disk[rel] != sum {
			return false
		}
	}
	return true
}

// hasRetiredFiles reports whether dir still holds an unedited file Kaji installed that the bundle no longer ships, which the next sync deletes.
func hasRetiredFiles(dir string, bundle, disk skillFiles) bool {
	m := readManagedManifest(dir)
	if m == nil {
		return false
	}
	for rel, sum := range m.Files {
		if _, still := bundle[rel]; !still {
			if dsum, ok := disk[rel]; ok && dsum == sum {
				return true
			}
		}
	}
	return false
}

func readManagedManifest(dir string) *managedManifest {
	manifestPath := filepath.Join(dir, managedManifestName)
	st := statFast(manifestPath)
	if !st.exists {
		installedCacheMu.Lock()
		delete(managedManifestCache, manifestPath)
		installedCacheMu.Unlock()
		return nil
	}
	sz := st.size
	mt := st.modNano
	installedCacheMu.RLock()
	cached, ok := managedManifestCache[manifestPath]
	installedCacheMu.RUnlock()
	if ok && cached.size == sz && cached.modTimeNano == mt {
		return cached.manifest
	}
	b, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil
	}
	var m managedManifest
	var parsed *managedManifest
	if json.Unmarshal(b, &m) == nil && m.Version == 1 && m.Files != nil {
		parsed = &m
	}
	installedCacheMu.Lock()
	managedManifestCache[manifestPath] = cachedManifest{size: sz, modTimeNano: mt, manifest: parsed}
	installedCacheMu.Unlock()
	return parsed
}

// assertInsideSkill rejects managed paths that escape the skill directory or traverse a symbolic link inside it.
func assertInsideSkill(root string, rels []string) error {
	for _, rel := range rels {
		clean := path.Clean(rel)
		if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("managed path %q escapes the skill directory", rel)
		}
		current := root
		for _, seg := range strings.Split(clean, "/") {
			current = filepath.Join(current, seg)
			info, err := os.Lstat(current)
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			if err != nil {
				return err
			}
			if info.Mode()&fs.ModeSymlink != 0 {
				return fmt.Errorf("refusing to write through symbolic link %s", current)
			}
		}
	}
	return nil
}

// syncSkill makes dst match the bundled skill: it writes changed files, deletes files the previous manifest recorded that are gone from the bundle and still unedited, and rewrites the manifest. With modes the files can be run just when those of the bundle can; the bundle inside the program does not record that.
func syncSkill(bundle fs.FS, name, dst string, modes bool) error {
	want, err := hashBundleSkill(bundle, name)
	if err != nil {
		return err
	}
	prev := readManagedManifest(dst)
	rels := []string{managedManifestName}
	for rel := range want {
		rels = append(rels, rel)
	}
	if prev != nil {
		for rel := range prev.Files {
			rels = append(rels, rel)
		}
	}
	if err := assertInsideSkill(dst, rels); err != nil {
		return err
	}
	// What is gone goes first: a file whose name changed in case only is the same one on most disks.
	if prev != nil {
		var removed []string
		for rel, sum := range prev.Files {
			if _, still := want[rel]; still {
				continue
			}
			target := filepath.Join(dst, filepath.FromSlash(rel))
			b, err := os.ReadFile(target)
			if err != nil || sha256Hex(b) != sum {
				continue
			}
			if err := os.Remove(target); err != nil {
				return err
			}
			removed = append(removed, rel)
		}
		pruneEmptyParents(dst, removed)
	}
	for rel := range want {
		src, err := fs.ReadFile(bundle, path.Join(name, rel))
		if err != nil {
			return err
		}
		info, err := fs.Stat(bundle, path.Join(name, rel))
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if cur, err := os.ReadFile(target); err == nil && bytes.Equal(cur, src) {
			if err := setExecutable(target, info.Mode(), modes); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, src, 0o644); err != nil {
			return err
		}
		if err := setExecutable(target, info.Mode(), modes); err != nil {
			return err
		}
	}
	manifest, err := json.MarshalIndent(managedManifest{Version: 1, Files: want}, "", "  ")
	if err != nil {
		return err
	}
	manifest = append(manifest, '\n')
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	defer invalidateInstalledSkillCache(dst)
	return os.WriteFile(filepath.Join(dst, managedManifestName), manifest, 0o644)
}

// setExecutable makes the installed file at target one that can be run, or no longer one, as mode of its bundle says. Nothing happens unless modes is set.
func setExecutable(target string, mode fs.FileMode, modes bool) error {
	if !modes {
		return nil
	}
	info, err := os.Stat(target)
	if err != nil || (info.Mode()&0o111 != 0) == (mode&0o111 != 0) {
		return err
	}
	if mode&0o111 != 0 {
		return os.Chmod(target, 0o755)
	}
	return os.Chmod(target, 0o644)
}

func pruneEmptyParents(root string, rels []string) {
	dirs := map[string]bool{}
	for _, rel := range rels {
		for d := path.Dir(rel); d != "." && d != "/"; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	ordered := make([]string, 0, len(dirs))
	for d := range dirs {
		ordered = append(ordered, d)
	}
	sort.Slice(ordered, func(i, j int) bool { return strings.Count(ordered[i], "/") > strings.Count(ordered[j], "/") })
	for _, d := range ordered {
		// Remove only succeeds on empty directories, which is exactly the pruning wanted.
		_ = os.Remove(filepath.Join(root, filepath.FromSlash(d)))
	}
}

// removeSkill deletes the skill directory from every install root, attempting all roots before reporting the first error.
func removeSkill(name string, roots []string) error {
	var first error
	for _, root := range roots {
		target := filepath.Join(root, name)
		invalidateInstalledSkillCache(target)
		err := os.RemoveAll(target)
		var pe *fs.PathError
		if errors.As(err, &pe) && errors.Is(pe.Err, errNotDir) {
			continue
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

// copyTree copies a directory tree, preserving regular files and symbolic links.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(target, b, info.Mode().Perm())
		default:
			return nil
		}
	})
}
