//go:build !js

package server_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Reading kaji.db for a diff, a search or a sync would drop the daemon's locks on it, and the next process that opens and closes it would then delete the write-ahead log with what was saved last.
func TestReadsAroundTheHomeKeepTheDatabase(t *testing.T) {
	const homeEnv = "KAJI_TEST_OPEN_HOME"
	if home := os.Getenv(homeEnv); home != "" {
		st, err := store.OpenSecrets(home)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		return
	}
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	lifecycleGit(t, home, "init", "-q", "-b", "main")
	// The user's own ignore file can cover databases.
	lifecycleGit(t, home, "config", "core.excludesFile", filepath.Join(t.TempDir(), "none"))
	log := filepath.Join(home, "kaji.db-wal")
	before, err := os.Stat(log)
	if err != nil {
		t.Fatal(err)
	}
	diff, err := cl.CheckoutDiff(t.Context(), protocol.CheckoutDiffRequest{Cwd: home, Mode: protocol.DiffModeWorkingTree})
	if err != nil || !slices.ContainsFunc(diff.Files, func(f protocol.CheckoutDiffFile) bool { return f.Path == "kaji.db" }) {
		t.Fatalf("diff = %+v, %v", diff, err)
	}
	if _, err := cl.CheckoutStatus(t.Context(), home, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SearchFileContents(t.Context(), protocol.FileContentSearchRequest{Cwd: home, Query: "zzqq"}); err != nil {
		t.Fatal(err)
	}
	if man, err := cl.DirSyncManifest(t.Context(), protocol.DirSyncManifestRequest{Dir: home}); err != nil || !slices.Contains(man.LeftOut, "kaji.db") {
		t.Fatalf("manifest = %+v, %v", man, err)
	}
	if _, err := cl.DownloadFile(t.Context(), home, "kaji.db"); err == nil {
		t.Fatal("the database was sent")
	}
	other := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	other.Env = append(os.Environ(), homeEnv+"="+home)
	if out, err := other.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if after, err := os.Stat(log); err != nil || !os.SameFile(before, after) {
		t.Fatalf("the write-ahead log in use was replaced: %v", err)
	}
}
