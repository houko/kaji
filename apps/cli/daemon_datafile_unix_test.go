//go:build unix && !js

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/datafile"
	"github.com/yldm-ai/kaji/packages/daemon/store"
)

// While the import asks, everything of the other computer lies unpacked in the home directory, its keys too.
func TestCLIImportStoppedAtTheQuestion(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	dir, home := t.TempDir(), t.TempDir()
	from, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := from.SetConfigValue("turn_max_minutes", 7); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(from.HomeDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if _, err := datafile.Export(t.Context(), &data, from, "", "a long password"); err != nil {
		t.Fatal(err)
	}
	file, password := filepath.Join(dir, "kaji.age"), filepath.Join(dir, "password")
	for name, content := range map[string][]byte{file: data.Bytes(), password: []byte("a long password")} {
		if err := os.WriteFile(name, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	in, typed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = in
	defer func() {
		_ = typed.Close()
		os.Stdin = old
	}()
	unpacked := func() []string {
		found, _ := filepath.Glob(filepath.Join(home, ".import-*", "kaji.db"))
		return found
	}
	pressed := make(chan bool, 1)
	go func() {
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if len(unpacked()) > 0 {
				_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
				pressed <- true
				return
			}
		}
		pressed <- false
		_ = typed.Close()
	}()
	out, err := runCLI(t, "--home", home, "daemon", "import", file, "--password-file", password)
	if !<-pressed {
		t.Fatalf("nothing was unpacked: %v\n%s", err, out)
	}
	if err == nil || !strings.Contains(err.Error(), "cancel") {
		t.Fatalf("import after Ctrl+C: %v\n%s", err, out)
	}
	if left, _ := filepath.Glob(filepath.Join(home, ".import-*")); len(left) > 0 {
		t.Fatalf("left behind: %v", left)
	}
}
