//go:build !js

package store

import (
	"errors"
	"testing"
)

func TestDatabaseOfAKajiWithAgentsIsRefusedUnchanged(t *testing.T) {
	home := t.TempDir()
	old, err := openDatabase(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.Exec(`CREATE TABLE agents (id TEXT PRIMARY KEY); INSERT INTO agents(id) VALUES ('ag-1')`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err := OpenVersion(home, "2.0.0"); !errors.Is(err, ErrAgentDatabase) {
		if err == nil {
			_ = s.Close()
		}
		t.Fatalf("err = %v, want ErrAgentDatabase", err)
	}
	if err := CheckReadable(home); !errors.Is(err, ErrAgentDatabase) {
		t.Fatalf("check = %v, want ErrAgentDatabase", err)
	}
	if err := CheckReadable(t.TempDir()); err != nil {
		t.Fatalf("check of a home without a database = %v", err)
	}
	after, err := openDatabase(home)
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	var tables, rows int
	if err := after.db.QueryRow(`SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'), (SELECT COUNT(*) FROM agents)`).Scan(&tables, &rows); err != nil {
		t.Fatal(err)
	}
	if tables != 1 || rows != 1 {
		t.Fatalf("the refused database has %d tables and %d agents, want it unchanged", tables, rows)
	}
}
