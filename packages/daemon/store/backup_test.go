//go:build !js

package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func openVersion(t *testing.T, home, version string) *Store {
	t.Helper()
	st, err := OpenVersion(home, version)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func copies(t *testing.T, home string) []string {
	t.Helper()
	list, err := filepath.Glob(filepath.Join(home, "backups", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestNewVersionKeepsACopyOfTheDatabase(t *testing.T) {
	home := t.TempDir()
	st := openVersion(t, home, "1.0")
	if _, err := st.SaveProject(protocol.Project{ID: "first", Name: "first", Path: "/work/first"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "session", Title: "Fix the parser"}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if got := copies(t, home); len(got) != 0 {
		t.Fatalf("a first install made copies: %v", got)
	}
	openVersion(t, home, "1.0").Close()
	if got := copies(t, home); len(got) != 0 {
		t.Fatalf("the same version made copies: %v", got)
	}

	st = openVersion(t, home, "1.1")
	if _, err := st.SaveProject(protocol.Project{ID: "second", Name: "second", Path: "/work/second"}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	got := copies(t, home)
	if len(got) != 1 || !strings.HasSuffix(got[0], "-before-1.1.db") {
		t.Fatalf("copies = %v", got)
	}
	if info, err := os.Stat(got[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the copy's mode: %v, %v", info, err)
	}
	openVersion(t, home, "1.1").Close()
	if again := copies(t, home); len(again) != 1 {
		t.Fatalf("a second start made another copy: %v", again)
	}

	// The copy works in place of the database and holds what was there before the new version.
	restored := t.TempDir()
	data, err := os.ReadFile(got[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restored, "kaji.db"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	old := openVersion(t, restored, "1.0")
	defer old.Close()
	if list, err := old.ListProjects(); err != nil || len(list) != 1 || list[0].ID != "first" {
		t.Fatalf("projects of the copy = %+v, %v", list, err)
	}
	if old.searchFTS {
		var id string
		if err := old.db.QueryRow(`SELECT t.session_id FROM session_search_fts f JOIN session_search_text t ON t.rowid = f.rowid WHERE session_search_fts MATCH 'parser'`).Scan(&id); err != nil || id != "session" {
			t.Fatalf("the copy's search index finds %q, %v", id, err)
		}
	}
	if len(copies(t, restored)) != 0 {
		t.Fatal("the copy does not know which version it belongs to")
	}

	openVersion(t, home, "1.2").Close()
	openVersion(t, home, "1.1").Close()
	if got = copies(t, home); len(got) != 2 || !strings.HasSuffix(got[0], "-before-1.2.db") || !strings.HasSuffix(got[1], "-before-1.1.db") {
		t.Fatalf("copies after two more changes = %v", got)
	}
}

// A database from before versions were recorded is copied as well.
func TestDatabaseWithoutAVersionIsCopied(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	openVersion(t, home, "1.0").Close()
	if got := copies(t, home); len(got) != 1 {
		t.Fatalf("copies = %v", got)
	}
}

func TestStartsWithoutTheCopyWhenItCannotBeWritten(t *testing.T) {
	home := t.TempDir()
	openVersion(t, home, "1.0").Close()
	if err := os.WriteFile(filepath.Join(home, "backups"), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	openVersion(t, home, "1.1").Close()
}

// A start that fails repeats, and must neither replace the good copy with ones of a half migrated database nor keep silent about where it is.
func TestFailedUpgradeKeepsAndNamesTheCopy(t *testing.T) {
	home := t.TempDir()
	st := openVersion(t, home, "1.0")
	// A table of this name keeps the migration from creating its index.
	if _, err := st.db.Exec(`DROP TABLE session_files; CREATE TABLE session_files (unrelated TEXT)`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	var first []string
	for range 3 {
		st, err := OpenVersion(home, "1.1")
		if err == nil {
			st.Close()
			t.Fatal("the broken database opened")
		}
		got := copies(t, home)
		if first == nil {
			first = got
		}
		if len(got) != 1 || got[0] != first[0] || !strings.Contains(err.Error(), got[0]) {
			t.Fatalf("copies = %v, error = %v", got, err)
		}
	}
	// Once the older version worked with the database again, the next attempt copies it anew.
	broken, err := openDatabase(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := broken.db.Exec(`DROP TABLE session_files`); err != nil {
		t.Fatal(err)
	}
	broken.Close()
	openVersion(t, home, "1.0").Close()
	openVersion(t, home, "1.1").Close()
	got := copies(t, home)
	if len(got) != 2 || got[0] != first[0] {
		t.Fatalf("copies = %v", got)
	}

	// A file that is no database at all still names the newest copy.
	if err := os.WriteFile(filepath.Join(home, "kaji.db"), []byte(strings.Repeat("no database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenVersion(home, "1.1"); err == nil || !strings.Contains(err.Error(), got[1]) {
		t.Fatalf("error = %v", err)
	}
}
