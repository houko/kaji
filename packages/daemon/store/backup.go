//go:build !js

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// openedVersionKey is the store_meta row holding the program version that last opened the database.
	openedVersionKey = "opened_version"
	// pendingCopyKey is the store_meta row naming the copy made for a version that has not opened the database yet. A start that fails is repeated, and must not push the good copy out with copies of a half migrated database.
	pendingCopyKey = "pending_copy"

	copiesKept = 2
	copySuffix = ".db"
	// copyTimeout leaves the rest of the minute the app gives a daemon to start (control.DefaultStartTimeout).
	copyTimeout = 20 * time.Second
)

// OpenVersion is Open for the daemon of the given program version. When another version used the database last, it keeps a copy of it before migrating, and an error names the newest copy.
func OpenVersion(homeDir, version string) (*Store, error) {
	s, err := open(homeDir, version)
	if err == nil {
		return s, nil
	}
	if copies := databaseCopies(homeDir); len(copies) > 0 {
		return nil, fmt.Errorf("%w (an earlier copy of the database is at %s)", err, copies[len(copies)-1])
	}
	return nil, err
}

func copyDir(homeDir string) string { return filepath.Join(homeDir, "backups") }

// databaseCopies lists the copies, oldest first.
func databaseCopies(homeDir string) []string {
	list, _ := filepath.Glob(filepath.Join(copyDir(homeDir), "kaji-*"+copySuffix))
	// The names begin with the time.
	slices.Sort(list)
	return list
}

// copyBeforeUpgrade keeps a copy of a database that version has not opened yet. It never stops the daemon from starting.
func (s *Store) copyBeforeUpgrade(homeDir, version string) {
	var used bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name = 'projects')`).Scan(&used); err != nil || !used {
		return
	}
	if opened, err := s.meta(openedVersionKey); err == nil && opened == version {
		return
	}
	suffix := "-before-" + copyNamePart(version) + copySuffix
	if name, err := s.meta(pendingCopyKey); err == nil && strings.HasSuffix(name, suffix) {
		if _, err := os.Stat(filepath.Join(copyDir(homeDir), name)); err == nil {
			return
		}
	}
	name := "kaji-" + time.Now().UTC().Format("20060102-150405.000") + suffix
	if err := s.writeCopy(copyDir(homeDir), name); err != nil {
		log.Printf("store: no copy of the database before the upgrade to %s: %v", version, err)
		return
	}
	// The table may not exist in a database from before the search index.
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS store_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err == nil {
		_ = s.setMeta(pendingCopyKey, name)
	}
	copies := databaseCopies(homeDir)
	for _, old := range copies[:max(0, len(copies)-copiesKept)] {
		if err := os.Remove(old); err != nil {
			log.Printf("store: remove an old copy of the database: %v", err)
		}
	}
}

// writeCopy writes the database to dir/name, which appears only once it is complete.
func (s *Store) writeCopy(dir, name string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "copy.tmp")
	// SQLite refuses to write over what a daemon that was killed left behind.
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	defer os.Remove(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), copyTimeout)
	defer cancel()
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, tmp); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

// rememberVersion records that version opened and migrated the database. A copy made for a version that failed is no longer up to date then, so its next attempt makes a new one.
func (s *Store) rememberVersion(version string) error {
	if err := s.setMeta(openedVersionKey, version); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM store_meta WHERE key = ?`, pendingCopyKey)
	return err
}

func (s *Store) meta(key string) (string, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM store_meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func (s *Store) setMeta(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO store_meta(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// copyNamePart keeps the characters of version that are safe in a file name.
func copyNamePart(version string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '.' || r == '-' {
			return r
		}
		return '_'
	}, version)
}
