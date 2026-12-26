//go:build unix

package files

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func linkTo(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func readBack(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSaveKeepsALinkAndWritesItsTarget edits CLAUDE.md where it links to AGENTS.md, as many repositories have it.
func TestSaveKeepsALinkAndWritesItsTarget(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	defer svc.Close()
	target := filepath.Join(root, "docs", "AGENTS.md")
	writeFile(t, target, "old\n")
	if err := os.Chmod(target, 0o600); err != nil {
		t.Fatal(err)
	}
	linkTo(t, "docs/AGENTS.md", filepath.Join(root, "CLAUDE.md"))

	res := svc.Save(root, "CLAUDE.md", "new\n", svc.Version(root, "CLAUDE.md").Revision)
	if res.Status != protocol.FileSaveWritten {
		t.Fatalf("save = %+v", res)
	}
	if got := readBack(t, target); got != "new\n" {
		t.Errorf("the linked file still says %q", got)
	}
	if link, err := os.Readlink(filepath.Join(root, "CLAUDE.md")); err != nil || link != "docs/AGENTS.md" {
		t.Errorf("CLAUDE.md is no longer the link it was: %q, %v", link, err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode of the linked file = %v, %v", info.Mode(), err)
	}
	for _, dir := range []string{root, filepath.Dir(target)} {
		if left, _ := filepath.Glob(filepath.Join(dir, ".kaji-*")); len(left) > 0 {
			t.Errorf("left behind: %v", left)
		}
	}
}

// TestAPipeIsNoFile opens a named pipe, which would wait for somebody to write into it.
func TestAPipeIsNoFile(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	defer svc.Close()
	pipe := filepath.Join(root, "dir", "pipe")
	writeFile(t, filepath.Join(root, "dir", "a.txt"), "a\n")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, open := range map[string]func() error{
		"Read":      func() error { _, err := svc.Read(root, "dir/pipe"); return err },
		"ReadBytes": func() error { _, err := svc.ReadBytes(root, "dir/pipe"); return err },
		"Duplicate": func() error { _, err := svc.Duplicate(root, "dir"); return err },
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() { done <- open() }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("no error")
				}
			case <-time.After(5 * time.Second):
				t.Error("waits for a writer")
				// Let the blocked call go.
				if f, err := os.OpenFile(pipe, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					_ = f.Close()
				}
				<-done
			}
		})
	}
}
