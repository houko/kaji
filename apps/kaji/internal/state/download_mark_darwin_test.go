package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"golang.org/x/sys/unix"
)

func TestDownloadIsMarked(t *testing.T) {
	dir := t.TempDir()
	s, app := startLinks(t, "local", nsgotest.UserDirs(map[core.StandardDir]string{core.DownloadsDir: dir}))
	mark := func(path string) string {
		buf := make([]byte, 256)
		n, err := unix.Lgetxattr(path, quarantineAttr, buf)
		if err != nil {
			t.Fatal(err)
		}
		return string(buf[:n])
	}
	path := filepath.Join(dir, "tool")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	finish := func() {
		app.Post(func() {
			s.Browser.NoteDownload("tab", core.WebDownload{ID: "1", Path: path, State: core.WebDownloadFinished})
		})
		app.Settle()
	}
	finish()
	first := mark(path)
	if !strings.HasPrefix(first, "0081;") || !strings.Contains(first, ";Kaji;") {
		t.Fatalf("the mark is %q", first)
	}
	finish()
	if got := mark(path); got != first {
		t.Fatalf("the mark changed to %q", got)
	}
}
