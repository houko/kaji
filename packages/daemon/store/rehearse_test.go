//go:build !js

package store

import (
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRehearseLeavesTheOpenDatabaseAlone(t *testing.T) {
	home := t.TempDir()
	if err := Rehearse(home); err != nil {
		t.Fatalf("a home without a database: %v", err)
	}
	st := openVersion(t, home, "1.0")
	defer st.Close()
	if _, err := st.SaveProject(protocol.Project{ID: "p", Name: "p", Path: "/work/p"}); err != nil {
		t.Fatal(err)
	}
	if err := Rehearse(home); err != nil {
		t.Fatal(err)
	}
	// What an incompatible schema looks like to this version.
	if _, err := st.db.Exec(`DROP TABLE projects; CREATE TABLE projects (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if err := Rehearse(home); err == nil {
		t.Fatal("a database this version cannot read passed")
	}
	if version, err := st.meta(openedVersionKey); err != nil || version != "1.0" {
		t.Fatalf("opened by %q, %v", version, err)
	}
	if left, _ := filepath.Glob(filepath.Join(home, rehearsalPrefix+"*")); len(left) != 0 {
		t.Fatalf("copies stay behind: %v", left)
	}
}
