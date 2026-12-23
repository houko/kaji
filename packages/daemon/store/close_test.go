package store

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// The daemon's home can be deleted or taken over once Close returns, so no statement may still be writing then.
func TestCloseWaitsForARunningTransaction(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kaji.db")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`CREATE TABLE late (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	var ending atomic.Bool
	committed := make(chan error, 1)
	go func() {
		time.Sleep(200 * time.Millisecond)
		ending.Store(true)
		committed <- tx.Commit()
	}()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if !ending.Load() {
		t.Fatal("Close returned while a transaction was running")
	}
	if err := <-committed; err != nil {
		t.Fatal("the running transaction was lost: ", err)
	}
	if _, err := os.Stat(path + "-wal"); !os.IsNotExist(err) {
		t.Fatal("the database is still open: ", err)
	}
}
