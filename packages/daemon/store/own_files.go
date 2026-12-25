package store

import (
	"errors"
	"os"
	"sync"
)

// openStores has the path of the database of every store this process has open, by *Store.
var openStores sync.Map

// ErrOwnFile is the refusal to touch a file of Kaji's own database.
var ErrOwnFile = errors.New("the file belongs to Kaji itself, which is using it")

// OwnFile reports whether path is, or leads to, a file of a database this process has open. Closing any such file drops the locks SQLite has on it, so after a read of kaji.db the next other process to close it, such as the CLI, deletes the write-ahead log still in use, and with it what was saved.
func OwnFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	own := false
	openStores.Range(func(_, database any) bool {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			// Not a comparison of names, which can differ in case or by a link.
			if file, err := os.Stat(database.(string) + suffix); err == nil && os.SameFile(info, file) {
				own = true
			}
		}
		return !own
	})
	return own
}

// ReadFile is os.ReadFile for a file the user names, or one below a folder the user names. It leaves the files of Kaji's own database alone.
func ReadFile(path string) ([]byte, error) {
	if OwnFile(path) {
		return nil, ErrOwnFile
	}
	return os.ReadFile(path)
}
