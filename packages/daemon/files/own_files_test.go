//go:build !js

package files

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestOwnDatabaseIsLeftAlone has the daemon's Kaji home inside the workspace.
func TestOwnDatabaseIsLeftAlone(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".kaji")
	writeFile(t, filepath.Join(home, "config.yaml"), "a: needle\n")
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	svc := NewService()
	defer svc.Close()
	const database = ".kaji/kaji.db"
	before, err := os.Stat(filepath.Join(home, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}

	for what, use := range map[string]func() error{
		"read":     func() error { _, err := svc.Read(root, database); return err },
		"download": func() error { _, err := svc.ReadBytes(root, database); return err },
		"write":    func() error { return svc.Write(root, database, "") },
		"delete":   func() error { return svc.Delete(root, database) },
		"rename":   func() error { return svc.Rename(root, database, "moved.db") },
		"copy":     func() error { _, err := svc.Duplicate(root, database); return err },
		// The database is found on the way.
		"copy of the folder": func() error { _, err := svc.Duplicate(root, ".kaji"); return err },
	} {
		if err := use(); !errors.Is(err, store.ErrOwnFile) {
			t.Errorf("%s = %v, want it refused", what, err)
		}
	}
	if v := svc.Version(root, database); v.Status != protocol.FileVersionError || v.Error != store.ErrOwnFile.Error() {
		t.Errorf("version = %+v", v)
	}
	if res := svc.Save(root, database, "", ""); res.Status != protocol.FileSaveError {
		t.Errorf("save = %+v", res)
	}
	if after, err := os.Stat(filepath.Join(home, "kaji.db")); err != nil || !os.SameFile(before, after) || after.Size() != before.Size() {
		t.Fatalf("the database was changed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".kaji copy")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("half a copy was left behind: %v", err)
	}

	// The other files of the home are the user's to read.
	if res := contentSearch(t, root, protocol.FileContentSearchRequest{Query: "needle"}); len(res.Matches) != 1 || res.Matches[0].Path != ".kaji/config.yaml" {
		t.Errorf("search = %+v", res.Matches)
	}
	v, unsubscribe, err := svc.Observer().Subscribe(root, ".kaji/config.yaml", func(protocol.FileVersion) {})
	if err != nil || v.Status != protocol.FileVersionReady {
		t.Fatalf("observed %+v, %v", v, err)
	}
	defer unsubscribe()
	o := svc.Observer()
	o.mu.Lock()
	defer o.mu.Unlock()
	if runtime.GOOS == "darwin" && len(o.dirs) != 0 {
		t.Errorf("watching %v opens the database", o.dirs)
	}
}
