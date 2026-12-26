//go:build !js

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var copyFileBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 256*1024)
		return &b
	},
}

func parseCopyTime(s string) (time.Time, bool) {
	// Format: "20060102-150405.000" (19 bytes)
	if len(s) != 19 || s[8] != '-' || s[15] != '.' {
		return time.Time{}, false
	}
	year, ok := parse4Digits(s, 0)
	if !ok {
		return time.Time{}, false
	}
	month, ok := parse2Digits(s, 4)
	if !ok || month < 1 || month > 12 {
		return time.Time{}, false
	}
	day, ok := parse2Digits(s, 6)
	if !ok || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour, ok := parse2Digits(s, 9)
	if !ok || hour > 23 {
		return time.Time{}, false
	}
	min, ok := parse2Digits(s, 11)
	if !ok || min > 59 {
		return time.Time{}, false
	}
	sec, ok := parse2Digits(s, 13)
	if !ok || sec > 59 {
		return time.Time{}, false
	}
	d0, d1, d2 := s[16]-'0', s[17]-'0', s[18]-'0'
	if d0 > 9 || d1 > 9 || d2 > 9 {
		return time.Time{}, false
	}
	ms := int(d0)*100 + int(d1)*10 + int(d2)
	t := time.Date(year, time.Month(month), day, hour, min, sec, ms*1_000_000, time.UTC)
	if t.Month() != time.Month(month) || t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}

func parseCopyName(name string) (at time.Time, reason string, ok bool) {
	if len(name) < len("kaji-")+len(copyTime)+len(copySuffix) || !strings.HasPrefix(name, "kaji-") || !strings.HasSuffix(name, copySuffix) {
		return time.Time{}, "", false
	}
	rest := name[len("kaji-"):]
	at, ok = parseCopyTime(rest[:len(copyTime)])
	if !ok {
		return time.Time{}, "", false
	}
	rawReason := rest[len(copyTime) : len(rest)-len(copySuffix)]
	for len(rawReason) > 0 && rawReason[0] == '-' {
		rawReason = rawReason[1:]
	}
	for len(rawReason) > 0 && rawReason[len(rawReason)-1] == '-' {
		rawReason = rawReason[:len(rawReason)-1]
	}
	switch rawReason {
	case "daily", "manual", "":
		return at, rawReason, true
	}
	if strings.HasPrefix(rawReason, "before-") {
		return at, "before " + rawReason[len("before-"):], true
	}
	return at, strings.Replace(rawReason, "before-", "before ", 1), true
}

// Copy is a copy of the database in the home directory's backups folder.
type Copy struct {
	Name string    `json:"name"`
	Path string    `json:"path"`
	At   time.Time `json:"at"`
	Size int64     `json:"size"`
	// Reason is why it was made: "daily", "manual", or "before" and the version or restore that followed.
	Reason string `json:"reason"`
}

// Copies lists the copies of the database, oldest first.
func Copies(homeDir string) []Copy {
	dir := copyDir(homeDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]Copy, 0, len(entries))
	prefix := dir
	if len(prefix) > 0 && !os.IsPathSeparator(prefix[len(prefix)-1]) {
		prefix += string(filepath.Separator)
	}
	for _, e := range entries {
		name := e.Name()
		at, reason, ok := parseCopyName(name)
		if !ok {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Copy{Name: name, Path: prefix + name, At: at, Size: info.Size(), Reason: reason})
	}
	return out
}

func databasePath(homeDir string) string { return filepath.Join(homeDir, "kaji.db") }

// databaseUse is the size of the database with its log, and when it was last written to.
func databaseUse(homeDir string) (size int64, written time.Time) {
	for _, suffix := range []string{"", "-wal"} {
		if info, err := os.Stat(databasePath(homeDir) + suffix); err == nil {
			size += info.Size()
			if info.ModTime().After(written) {
				written = info.ModTime()
			}
		}
	}
	return size, written
}

// CopyDaily makes a copy when the last daily one is a day old and the database was written to since, and keeps the newest few. room reports whether the disk has space for that many bytes. It uses a connection of its own, so the daemon goes on reading and writing meanwhile.
func CopyDaily(homeDir string, room func(bytes int64) bool) (made bool, err error) {
	size, written := databaseUse(homeDir)
	if entries, err := os.ReadDir(copyDir(homeDir)); err == nil {
		for _, e := range entries {
			at, reason, ok := parseCopyName(e.Name())
			if ok && reason == "daily" && (time.Since(at) < dailyCopyEvery || !written.After(at)) {
				return false, nil
			}
		}
	}
	if size == 0 {
		return false, nil
	}
	if !room(size) {
		return false, errors.New("the disk is too full for a copy of the database")
	}
	removeUnfinishedCopies(homeDir)
	if _, err := newCopy(homeDir, dailySuffix); err != nil {
		return false, err
	}
	dropOldCopies(homeDir, func(name string) bool { return strings.HasSuffix(name, dailySuffix) }, dailyCopiesKept)
	return true, nil
}

// removeUnfinishedCopies removes what a process that was killed left behind.
func removeUnfinishedCopies(homeDir string) {
	dir := copyDir(homeDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > dailyCopyEvery {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// CopyNow makes a copy, which stays until someone deletes it. The daemon may be running.
func CopyNow(homeDir string) (Copy, error) { return newCopy(homeDir, manualSuffix) }

func newCopy(homeDir, suffix string) (Copy, error) {
	db, err := openFile(databasePath(homeDir))
	if err != nil {
		return Copy{}, err
	}
	defer db.Close()
	name := copyName(suffix)
	if err := writeCopy(db, copyDir(homeDir), name, slowCopyTimeout); err != nil {
		return Copy{}, err
	}
	return findCopy(homeDir, name)
}

func findCopy(homeDir, name string) (Copy, error) {
	if name != "" && filepath.Base(name) == name && !strings.ContainsAny(name, `/\`) {
		if at, reason, ok := parseCopyName(name); ok {
			path := filepath.Join(copyDir(homeDir), name)
			if info, err := os.Stat(path); err == nil {
				return Copy{Name: name, Path: path, At: at, Size: info.Size(), Reason: reason}, nil
			}
		}
	}
	return Copy{}, fmt.Errorf("there is no copy named %q", name)
}

// openFile opens an existing database file for reading.
func openFile(path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	u := url.URL{Scheme: "file", Path: slashed, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// checkFile reports a database file that is damaged or not a database of Kaji.
func checkFile(path string) error {
	db, err := openFile(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(context.Background(), `PRAGMA quick_check(1)`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New(result)
	}
	var kaji bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name = 'projects')`).Scan(&kaji); err != nil {
		return err
	}
	if !kaji {
		return errors.New("it is not a database of Kaji")
	}
	return nil
}

// Restore puts the copy called name in place of the database and keeps the replaced one as another copy. The caller holds the home directory's instance lock, so no daemon has the database open.
func Restore(homeDir, name string) (replaced Copy, err error) {
	c, err := findCopy(homeDir, name)
	if err != nil {
		return Copy{}, err
	}
	if err := checkFile(c.Path); err != nil {
		return Copy{}, fmt.Errorf("the copy %s cannot be used: %w", name, err)
	}
	target := databasePath(homeDir)
	fresh := target + ".restore"
	defer os.Remove(fresh)
	if err := copyFile(c.Path, fresh); err != nil {
		return Copy{}, err
	}
	if replaced, err = setAside(homeDir); err != nil {
		return Copy{}, fmt.Errorf("keep the current database: %w", err)
	}
	// The log belongs to the replaced database, and SQLite would apply it to the restored one.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(target + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return replaced, err
		}
	}
	return replaced, os.Rename(fresh, target)
}

// setAside keeps the current database as a copy; there is none to keep in a new home directory. A damaged one cannot be read into a copy, so its files are kept as they are.
func setAside(homeDir string) (Copy, error) {
	target := databasePath(homeDir)
	if _, err := os.Stat(target); errors.Is(err, os.ErrNotExist) {
		return Copy{}, nil
	}
	kept, err := newCopy(homeDir, restoreSuffix)
	if err == nil {
		return kept, nil
	}
	name := copyName(restoreSuffix)
	if err := os.MkdirAll(copyDir(homeDir), 0o700); err != nil {
		return Copy{}, err
	}
	for _, suffix := range []string{"-wal", ""} {
		if err := copyFile(target+suffix, filepath.Join(copyDir(homeDir), name+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return Copy{}, err
		}
	}
	return findCopy(homeDir, name)
}

func copyFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	bp := copyFileBufPool.Get().(*[]byte)
	_, err = io.CopyBuffer(dst, src, *bp)
	copyFileBufPool.Put(bp)
	return errors.Join(err, dst.Sync(), dst.Close())
}
