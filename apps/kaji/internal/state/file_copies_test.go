//go:build !js

package state

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDroppedPath(t *testing.T) {
	for _, c := range []struct {
		uri     string
		windows bool
		want    string
	}{
		{"file:///Users/me/My%20Files/a%23b.txt", false, "/Users/me/My Files/a#b.txt"},
		{"file://localhost/tmp/docs/", false, "/tmp/docs/"},
		{"file:///C:/Users/me/a%20b.txt", true, `C:\Users\me\a b.txt`},
		{"file://server/share/a.txt", true, `\\server\share\a.txt`},
		{"blob:https://kaji.example/1#a.txt", false, ""},
	} {
		if got, err := droppedPath(c.uri, c.windows); err != nil || got != c.want {
			t.Errorf("%s is %q, not %q: %v", c.uri, got, c.want, err)
		}
	}
	for _, uri := range []string{"file://server/share/a.txt", "file:a.txt"} {
		if got, err := droppedPath(uri, false); err == nil {
			t.Errorf("%s is %q", uri, got)
		}
	}
}

func fileURL(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

func putFile(t *testing.T, root, rel, text string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFileCopies(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file that cannot be read")
	}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })

	q := &postQueue{}
	s := newComposerTestStateOn(mapBackend{}, q.post)
	s.FileCopies = core.NewSignalFunc(s.Scope, []FileCopy(nil), nil)
	s.fileCopyTurn, s.stopFileCopy = make(semaphore, 1), map[uint64]context.CancelFunc{}
	s.client, s.clientHostID = cl, "local"
	work, mine := t.TempDir(), t.TempDir()
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: work}, {ID: "ws-2", Cwd: t.TempDir()}})
	putFile(t, work, "docs/notes.txt", "theirs")
	notes := putFile(t, mine, "notes.txt", "mine")
	putFile(t, mine, "site/index.html", "page")
	secret := putFile(t, mine, "site/img/secret.png", "png")
	putFile(t, mine, "site/.DS_Store", "finder")
	if err := os.MkdirAll(filepath.Join(mine, "site", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(notes, filepath.Join(mine, "site", "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}

	s.DropFiles("docs", []string{fileURL(notes), fileURL(filepath.Join(mine, "site"))}, func([]string) { t.Error("shown in another workspace") })
	if list := s.FileCopies.GetUntracked(); len(list) != 1 || list[0].Ended {
		t.Fatalf("on its way: %+v", list)
	}
	// The user goes on elsewhere meanwhile.
	s.SelectedWorkspaceID.Set("ws-2")
	ended := func() bool {
		list := s.FileCopies.GetUntracked()
		return len(list) == 0 || list[0].Ended
	}
	q.drainUntil(t, "the copy", ended)
	list := s.FileCopies.GetUntracked()
	if len(list) != 1 || list[0].Done != 2 || len(list[0].Failed) != 1 || list[0].Failed[0].Name != "site/img/secret.png" || strings.Contains(list[0].Failed[0].Reason, mine) || !list[0].CanRetry() {
		t.Fatalf("ended as %+v", list)
	}
	has := func(rel, want string) {
		t.Helper()
		if data, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(rel))); err != nil || string(data) != want {
			t.Fatalf("%s holds %q: %v", rel, data, err)
		}
	}
	has("docs/notes.txt", "theirs")
	has("docs/notes (2).txt", "mine")
	has("docs/site/index.html", "page")
	entries, err := os.ReadDir(filepath.Join(work, "docs", "site"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"empty", "index.html"}) {
		t.Fatalf("the folder has %q", names)
	}

	if err := os.Chmod(secret, 0o600); err != nil {
		t.Fatal(err)
	}
	s.RetryFileCopy(list[0].ID)
	q.drainUntil(t, "the second try", ended)
	if n := len(s.FileCopies.GetUntracked()); n != 0 {
		t.Fatalf("%d copies stay", n)
	}
	has("docs/site/img/secret.png", "png")
}

func TestFileCopyLimits(t *testing.T) {
	root := t.TempDir()
	big := filepath.Join(root, "big.bin")
	if err := os.WriteFile(big, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, protocol.MaxFileAddBytes+1); err != nil {
		t.Fatal(err)
	}
	r := &copyReader{}
	r.local(big)
	r.local(filepath.Join(root, "gone.txt"))
	if len(r.entries) != 0 || len(r.failed) != 2 || r.failed[0].Name != "big.bin" || r.failed[1].Name != "gone.txt" {
		t.Fatalf("read %+v, failed %+v", r.entries, r.failed)
	}
	many := t.TempDir()
	for i := range maxCopiedFiles + 1 {
		putFile(t, many, filepath.Join("d", string(rune('a'+i%26))+strings.Repeat("x", i/26)), "")
	}
	r = &copyReader{}
	if r.local(many); r.files <= maxCopiedFiles {
		t.Fatalf("read %d files", r.files)
	}
}
