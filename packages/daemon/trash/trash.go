//go:build !js

// Package trash moves files and folders to the trash of the computer it runs on, and back. It never deletes: what cannot go to the trash stays where it is.
package trash

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrUnsupported means that Kaji knows no trash on this system.
var ErrUnsupported = errors.New("Kaji cannot use the trash of this system")

// Item is an entry that Move put in the trash.
type Item struct {
	// From is where the entry was, and Path where it is now.
	From, Path string
	// info is the file that describes the entry to the desktop, on systems that keep one.
	info string
}

// Move puts the file, folder or link at path in the trash. A link goes there itself, not what it leads to.
func Move(path string) (Item, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Item{}, err
	}
	if _, err := os.Lstat(abs); err != nil {
		return Item{}, err
	}
	return move(abs)
}

// Restore puts the entry back where it was. It never takes the place of something that is there by now.
func (i Item) Restore() error {
	if _, err := os.Lstat(i.From); err == nil {
		return fmt.Errorf("%q already exists", filepath.Base(i.From))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(i.Path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%q is no longer in the trash", filepath.Base(i.From))
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(i.From), 0o755); err != nil {
		return err
	}
	if err := os.Rename(i.Path, i.From); err != nil {
		return err
	}
	if i.info != "" {
		_ = os.Remove(i.info)
	}
	return nil
}
