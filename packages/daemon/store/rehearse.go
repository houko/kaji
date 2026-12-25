//go:build !js

package store

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

const rehearsalPrefix = ".rehearsal-"

// Rehearse migrates and reads a copy of the database in homeDir, which another daemon may have open, and leaves the database itself alone. Its error means that this version could not work with it. A copy that cannot be made, for example on a full disk, proves nothing about the version and is only logged.
func Rehearse(homeDir string) error {
	if _, err := os.Stat(filepath.Join(homeDir, "kaji.db")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	// Left by a daemon that was killed; only one rehearses at a time.
	stale, _ := filepath.Glob(filepath.Join(homeDir, rehearsalPrefix+"*"))
	for _, dir := range stale {
		_ = os.RemoveAll(dir)
	}
	dir, err := os.MkdirTemp(homeDir, rehearsalPrefix)
	if err == nil {
		defer os.RemoveAll(dir)
		err = copyDatabase(homeDir, dir)
	}
	if err != nil {
		log.Printf("store: the upgrade is not rehearsed, because the database could not be copied: %v", err)
		return nil
	}
	s, err := Open(dir)
	if err != nil {
		return fmt.Errorf("migrate a copy of the database: %w", err)
	}
	defer s.Close()
	_, _, projects := s.ScanProjects()
	_, _, workspaces := s.ScanWorkspaces(true)
	_, _, sessions := s.ScanSessions("", true)
	if err := errors.Join(projects, workspaces, sessions); err != nil {
		return fmt.Errorf("read a copy of the database: %w", err)
	}
	return nil
}

func copyDatabase(from, to string) error {
	s, err := openDatabase(from)
	if err != nil {
		return err
	}
	defer s.Close()
	return writeCopy(s.db, to, "kaji.db", copyTimeout)
}
