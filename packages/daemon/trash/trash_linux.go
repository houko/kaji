//go:build linux && !android

package trash

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Supported reports whether Move works on this system.
const Supported = true

// move follows the trash specification of freedesktop.org 1.0: the trash in the user's home, and for another file system the one at its top, since an entry is renamed into the trash and never copied.
func move(abs string) (Item, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return Item{}, err
		}
		data = filepath.Join(home, ".local", "share")
	}
	item, err := moveInto(abs, filepath.Join(data, "Trash"), abs)
	if !errors.Is(err, syscall.EXDEV) {
		return item, err
	}
	top, err := topOf(filepath.Dir(abs))
	if err != nil {
		return Item{}, err
	}
	rel, err := filepath.Rel(top, abs)
	if err != nil {
		return Item{}, err
	}
	uid := strconv.Itoa(os.Getuid())
	// An administrator's shared trash counts only as a real folder with the sticky bit, in which nobody can replace the folder of somebody else.
	shared := filepath.Join(top, ".Trash")
	if st, err := os.Lstat(shared); err == nil && st.IsDir() && st.Mode()&fs.ModeSticky != 0 {
		if item, err := moveInto(abs, filepath.Join(shared, uid), rel); err == nil {
			return item, nil
		}
	}
	return moveInto(abs, filepath.Join(top, ".Trash-"+uid), rel)
}

// topOf returns the top folder of the file system that holds dir.
func topOf(dir string) (string, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	device := func(p string) (uint64, error) {
		st, err := os.Stat(p)
		if err != nil {
			return 0, err
		}
		return uint64(st.Sys().(*syscall.Stat_t).Dev), nil
	}
	own, err := device(dir)
	if err != nil {
		return "", err
	}
	for {
		up := filepath.Dir(dir)
		if up == dir {
			return dir, nil
		}
		if d, err := device(up); err != nil || d != own {
			return dir, err
		}
		dir = up
	}
}

// moveInto moves the entry into the trash folder dir and describes it there as recorded, its path for the desktop to put it back.
func moveInto(abs, dir, recorded string) (Item, error) {
	files, infos := filepath.Join(dir, "files"), filepath.Join(dir, "info")
	for _, d := range []string{files, infos} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return Item{}, err
		}
	}
	base := filepath.Base(abs)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem, ext = base, ""
	}
	body := "[Trash Info]\nPath=" + (&url.URL{Path: recorded}).EscapedPath() + "\nDeletionDate=" + time.Now().Format("2006-01-02T15:04:05") + "\n"
	for n := 1; ; n++ {
		name := base
		if n > 1 {
			name = stem + "." + strconv.Itoa(n) + ext
		}
		// The description is created first and only where none is, which reserves the name.
		info := filepath.Join(infos, name+".trashinfo")
		f, err := os.OpenFile(info, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return Item{}, err
		}
		_, err = f.WriteString(body)
		err = errors.Join(err, f.Close())
		to := filepath.Join(files, name)
		if err == nil {
			if _, taken := os.Lstat(to); taken == nil {
				_ = os.Remove(info)
				continue
			}
			err = os.Rename(abs, to)
		}
		if err != nil {
			_ = os.Remove(info)
			return Item{}, err
		}
		return Item{From: abs, Path: to, info: info}, nil
	}
}
