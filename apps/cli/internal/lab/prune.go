package lab

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
)

func (l *Lab) prune(apply bool) ([]string, error) {
	lock, err := l.PublicationLock()
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	retired := []string{}
	latest, err := l.latest()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return retired, nil
		}
		return nil, err
	}
	keep := map[string]bool{latest: true, l.Active: true, l.Previous: true}
	for _, g := range l.Groups {
		keep[g.Owner] = true
		if rel, err := filepath.Rel(filepath.Join(l.Root, "versions"), g.Cwd); err == nil && filepath.IsLocal(rel) {
			id, _, _ := strings.Cut(rel, string(os.PathSeparator))
			keep[id] = true
		}
		if m := g.Move; m != nil {
			keep[m.From] = true
			keep[m.To] = true
		}
	}
	for pid, id := range l.Desktops {
		if control.ProcessAlive(pid) {
			keep[id] = true
		}
	}
	dir := filepath.Join(l.Root, "versions")
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("expected a local versions directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	running, err := os.Stat(self)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || keep[id] {
			continue
		}
		path := l.Release(id)
		files, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		if len(files) != 3 {
			continue
		}
		manifest := filepath.Join(path, "release.json")
		if st, err := os.Lstat(manifest); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if _, err := l.Verify(id); err != nil {
			continue
		}
		cli := devrelease.Binary(path, "kaji-cli")
		st, err := os.Stat(cli)
		if err != nil || os.SameFile(st, running) {
			continue
		}
		if apply {
			// Never recursively remove a release directory. Unexpected additions must survive.
			for _, file := range []string{manifest, cli, devrelease.Binary(path, "kaji"), path} {
				if err = os.Remove(file); err != nil {
					return retired, err
				}
			}
		}
		retired = append(retired, id)
	}
	return retired, nil
}
