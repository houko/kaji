//go:build !js

package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func saveTestProject(t *testing.T, st *Store, id string) {
	t.Helper()
	if _, err := st.SaveProject(protocol.Project{ID: id, Name: id, Path: "/work/" + id}); err != nil {
		t.Fatal(err)
	}
}

func hasProject(t *testing.T, st *Store, id string) bool {
	t.Helper()
	_, ok, err := st.GetProject(id)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// ageCopies moves the copies d into the past.
func ageCopies(t *testing.T, home string, d time.Duration) {
	t.Helper()
	for _, c := range Copies(home) {
		name := "kaji-" + c.At.Add(-d).Format(copyTime) + strings.TrimPrefix(c.Name, "kaji-"+c.At.Format(copyTime))
		if err := os.Rename(c.Path, filepath.Join(filepath.Dir(c.Path), name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDailyCopies(t *testing.T) {
	home := t.TempDir()
	st := openVersion(t, home, "1.0")
	defer st.Close()
	saveTestProject(t, st, "p0")
	room := func(int64) bool { return true }
	copyDaily := func(want bool) {
		t.Helper()
		if made, err := CopyDaily(home, room); err != nil || made != want {
			t.Fatalf("made = %v, %v, want %v", made, err, want)
		}
	}
	// The daemon has the database open all along.
	copyDaily(true)
	saveTestProject(t, st, "p1")
	copyDaily(false)
	for i := range 4 {
		ageCopies(t, home, 25*time.Hour)
		saveTestProject(t, st, "later"+string(rune('a'+i)))
		copyDaily(true)
	}
	if got := Copies(home); len(got) != dailyCopiesKept || got[0].Reason != "daily" || time.Since(got[2].At) > time.Minute {
		t.Fatalf("copies = %+v, want the newest %d", got, dailyCopiesKept)
	}
	// Copies of other kinds are not counted, and an upgrade leaves the daily ones alone.
	if _, err := CopyNow(home); err != nil {
		t.Fatal(err)
	}
	st.Close()
	openVersion(t, home, "1.1").Close()
	reasons := map[string]int{}
	for _, c := range Copies(home) {
		reasons[c.Reason]++
	}
	if reasons["daily"] != dailyCopiesKept || reasons["manual"] != 1 || reasons["before 1.1"] != 1 {
		t.Fatalf("copies = %v", reasons)
	}
	// Nothing written since the last copy, or no room: no copy.
	ageCopies(t, home, 25*time.Hour)
	for _, name := range []string{"kaji.db", "kaji.db-wal"} {
		old := time.Now().Add(-48 * time.Hour)
		if err := os.Chtimes(filepath.Join(home, name), old, old); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	copyDaily(false)
	now := time.Now()
	if err := os.Chtimes(filepath.Join(home, "kaji.db"), now, now); err != nil {
		t.Fatal(err)
	}
	if made, err := CopyDaily(home, func(int64) bool { return false }); made || err == nil {
		t.Fatalf("a full disk: made %v, %v", made, err)
	}
}

func TestRestore(t *testing.T) {
	home := t.TempDir()
	st := openVersion(t, home, "1.0")
	saveTestProject(t, st, "old")
	c, err := CopyNow(home)
	if err != nil {
		t.Fatal(err)
	}
	saveTestProject(t, st, "new")
	st.Close()
	replaced, err := Restore(home, c.Name)
	if err != nil || replaced.Reason != "before restore" {
		t.Fatalf("replaced = %+v, %v", replaced, err)
	}
	st = openVersion(t, home, "1.0")
	if !hasProject(t, st, "old") || hasProject(t, st, "new") {
		t.Fatal("the restored database is not the copy")
	}
	st.Close()
	// Restoring the replaced database undoes it.
	if _, err := Restore(home, replaced.Name); err != nil {
		t.Fatal(err)
	}
	st = openVersion(t, home, "1.0")
	if !hasProject(t, st, "new") {
		t.Fatal("the replaced database lost its last project")
	}
	st.Close()

	for _, name := range []string{"kaji-missing.db", "../kaji.db", ""} {
		if _, err := Restore(home, name); err == nil {
			t.Errorf("restored %q", name)
		}
	}
	// A damaged copy is refused and the database left alone; a damaged database can be replaced.
	bad := filepath.Join(home, "backups", copyName(manualSuffix))
	if err := os.WriteFile(bad, []byte(strings.Repeat("not a database", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(home, filepath.Base(bad)); err == nil {
		t.Fatal("restored a damaged copy")
	}
	if err := os.WriteFile(filepath.Join(home, "kaji.db"), []byte(strings.Repeat("damaged", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if replaced, err = Restore(home, c.Name); err != nil || replaced.Size != 7000 {
		t.Fatalf("over a damaged database: %+v, %v", replaced, err)
	}
	st = openVersion(t, home, "1.0")
	defer st.Close()
	if !hasProject(t, st, "old") {
		t.Fatal("the database was not restored")
	}
}
