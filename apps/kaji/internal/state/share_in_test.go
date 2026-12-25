package state

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// postQueue runs the work a root posts when the test drains it, as the UI goroutine would, so writes made off it (the viewed-file index) land in storage.
type postQueue struct {
	mu  sync.Mutex
	fns []func()
}

func (q *postQueue) post(fn func()) {
	q.mu.Lock()
	q.fns = append(q.fns, fn)
	q.mu.Unlock()
}

func (q *postQueue) drain() {
	for {
		q.mu.Lock()
		fns := q.fns
		q.fns = nil
		q.mu.Unlock()
		if len(fns) == 0 {
			return
		}
		for _, fn := range fns {
			fn()
		}
	}
}

// newShareTestState builds the parts of AppState the share sheet, the outbox and the viewed-file cache use, over storage kept in backend and dir as the app's data directory. The viewed-file cache holds 3 files and 40 bytes, and no file over 16 bytes. It has no daemon client, as an app whose host is unreachable.
func newShareTestState(t *testing.T, backend mapBackend, dir string) (*AppState, *postQueue) {
	t.Helper()
	q := &postQueue{}
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(backend), Post: q.post, DataDir: dir})
	s := &AppState{
		Scope:               cx,
		Toasts:              ui.NewToaster(cx),
		Hosts:               core.NewSignalFunc(cx, []HostEntry{{ID: "local", Name: "Local", IsLocal: true}, {ID: "studio", Name: "Studio"}}, nil),
		ActiveHostID:        core.NewSignal(cx, "local"),
		ActiveNav:           core.NewSignal(cx, NavWorkspace),
		ActivePane:          core.NewSignal(cx, PaneChat),
		SelectedSessionID:   core.NewSignal(cx, ""),
		SelectedWorkspaceID: core.NewSignal(cx, "ws-1"),
		ComposerDraft:       core.NewSignal(cx, ""),
		PendingAttachments:  core.NewSignalFunc(cx, []protocol.SessionAttachment(nil), nil),
		ComposerProvider:    core.NewSignal(cx, "demo"),
		ComposerModel:       core.NewSignal(cx, ""),
		ComposerMode:        core.NewSignal(cx, ""),
		ComposerThinking:    core.NewSignal(cx, ""),
		ComposerOptions:     core.NewSignalFunc(cx, map[string]any(nil), nil),
		Profiles:            core.NewSignalFunc(cx, []protocol.SessionProfile(nil), nil),
		SelectedProfileID:   core.NewSignal(cx, ""),
		Sessions: core.NewSignalFunc(cx, []protocol.SessionSnapshot{
			{ID: "se-1", WorkspaceID: "ws-1", Title: "Fix the login flow", Cwd: "/repo"},
			{ID: "se-2", WorkspaceID: "ws-1", Title: "Write release notes", Cwd: "/repo", AttentionRequired: true},
		}, nil),
		Workspaces: core.NewSignalFunc(cx, []protocol.Workspace{{ID: "ws-1", Title: "kaji", Cwd: "/repo"}}, nil),
		Providers:  core.NewSignalFunc(cx, []protocol.ProviderSnapshotEntry(nil), nil),
		tsync:      newTimelineSync(),
	}
	s.ForgeComposer = newForgeComposerState(cx)
	s.Chat = newChatUXState(cx, s)
	addDictationTestState(s)
	s.Outbox = newOutboxState(cx, s)
	s.Shares = newShareInState(cx, s)
	s.ViewedFiles = newFileCacheIn(cx, s, filepath.Join(dir, "viewed-files"), 3, 40, 16)
	return s, q
}

func writeTestFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestShareReceiveCopiesFilesAndEnforcesLimits(t *testing.T) {
	dir := t.TempDir()
	s, _ := newShareTestState(t, mapBackend{}, dir)
	cache := t.TempDir()
	shot := writeTestFile(t, cache, "shot.png", []byte("\x89PNG demo"))
	big := filepath.Join(cache, "capture.mov")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, ShareMaxFileBytes+1); err != nil {
		t.Fatal(err)
	}

	s.Shares.Receive([]core.SharedItem{
		{Text: "Why does the login page crash?", MIME: "text/plain"},
		{Text: "https://example.com/issues/42", MIME: "text/uri-list"},
		{Path: shot, Name: "shot.png", MIME: "image/png"},
		{Path: big, Name: "capture.mov", MIME: "video/quicktime"},
	})
	d := s.Shares.Current()
	if d == nil {
		t.Fatal("the share was not kept")
	}
	if d.Text != "Why does the login page crash?\n\nhttps://example.com/issues/42" {
		t.Fatalf("text = %q", d.Text)
	}
	if len(d.Files) != 1 || d.Files[0].Name != "shot.png" || d.Files[0].MIME != "image/png" {
		t.Fatalf("files = %+v, want the screenshot only (the movie is over the limit)", d.Files)
	}
	// The copy lives in the app's data directory and outlasts the system's cache copy.
	if !strings.HasPrefix(d.Files[0].Path, filepath.Join(dir, "shared")) {
		t.Fatalf("copy at %s, not in the app's data directory", d.Files[0].Path)
	}
	if err := os.Remove(shot); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(d.Files[0].Path); err != nil || string(got) != "\x89PNG demo" {
		t.Fatalf("copy = %q, %v", got, err)
	}

	// Items past the limit are left out.
	var many []core.SharedItem
	for i := range ShareMaxItems + 2 {
		many = append(many, core.SharedItem{Text: "line " + string(rune('a'+i)), MIME: "text/plain"})
	}
	s.Shares.Receive(many)
	pending := core.Untracked(s.Scope, s.Shares.Pending.Get)
	if len(pending) != 2 || strings.Count(pending[1].Text, "line ") != ShareMaxItems {
		t.Fatalf("pending = %+v, want a second share of %d lines", pending, ShareMaxItems)
	}

	// Discarding drops the share and its files.
	s.Shares.Discard(d.ID)
	if _, err := os.Stat(filepath.Dir(d.Files[0].Path)); !os.IsNotExist(err) {
		t.Fatalf("share folder still there: %v", err)
	}
	if cur := s.Shares.Current(); cur == nil || cur.ID == d.ID {
		t.Fatalf("current = %+v, want the second share", cur)
	}
}

func TestShareSendWaitsInTheOutboxOfItsHost(t *testing.T) {
	dir := t.TempDir()
	s, _ := newShareTestState(t, mapBackend{}, dir)
	cache := t.TempDir()
	notes := writeTestFile(t, cache, "notes.pdf", []byte("%PDF demo"))
	shot := writeTestFile(t, cache, "shot.png", []byte("\x89PNG demo"))
	s.Shares.Receive([]core.SharedItem{
		{Text: "https://example.com/spec", MIME: "text/plain"},
		{Path: notes, Name: "notes.pdf", MIME: "application/pdf"},
		{Path: shot, Name: "shot.png", MIME: "image/png"},
	})
	d := s.Shares.Current()

	// The user keeps the PDF, drops the screenshot and sends to an existing session while the host is unreachable.
	s.Shares.Send(d.ID, ShareTarget{HostID: "local", SessionID: "se-1"}, "Compare the spec with the login flow", d.Files[:1])
	if s.Shares.Current() != nil {
		t.Fatal("the share is still waiting in the sheet")
	}
	if _, err := os.Stat(d.Files[1].Path); !os.IsNotExist(err) {
		t.Fatalf("the dropped screenshot was kept: %v", err)
	}
	entries := core.Untracked(s.Scope, s.Outbox.Entries)
	if len(entries) != 1 {
		t.Fatalf("outbox = %v", entries)
	}
	e := entries[0]
	if e.SessionID != "se-1" || e.Text != "Compare the spec with the login flow" || len(e.Files) != 1 || e.Files[0].Name != "notes.pdf" || !strings.HasPrefix(e.ID, "cm-") {
		t.Fatalf("entry = %+v", e)
	}
	if got := s.SelectedSessionID.GetUntracked(); got != "se-1" {
		t.Fatalf("selected session = %q, want the chat the share went to", got)
	}
	if got := core.Untracked(s.Scope, s.Shares.LastHost.Get); got != "local" {
		t.Fatalf("last host = %q", got)
	}
	if got := core.Untracked(s.Scope, s.Outbox.ForComposer); len(got) != 1 {
		t.Fatalf("the session's chat shows %v waiting", got)
	}

	// A new session gets an idempotency key and the provider's remembered setup.
	s.Shares.Receive([]core.SharedItem{{Text: "Triage this report", MIME: "text/plain"}})
	d = s.Shares.Current()
	s.Shares.Send(d.ID, ShareTarget{HostID: "local", WorkspaceID: "ws-1", Provider: "demo"}, d.Text, nil)
	entries = core.Untracked(s.Scope, s.Outbox.Entries)
	if len(entries) != 2 || entries[1].WorkspaceID != "ws-1" || entries[1].Config == nil || entries[1].Config.Provider != "demo" || !strings.HasPrefix(entries[1].ID, string(protocol.CreationKindSession)+"-") {
		t.Fatalf("new session entry = %+v", entries)
	}
	if s.SelectedSessionID.GetUntracked() != "" || s.SelectedWorkspaceID.GetUntracked() != "ws-1" {
		t.Fatal("a share to a new session should open the workspace's new-session draft")
	}
}

func TestShareSessionsPutsAttentionFirstAndSearches(t *testing.T) {
	s, _ := newShareTestState(t, mapBackend{}, t.TempDir())
	got := core.Untracked(s.Scope, func() []protocol.SessionSnapshot { return s.Shares.ShareSessions("") })
	if len(got) != 2 || got[0].ID != "se-2" {
		t.Fatalf("sessions = %+v, want the one needing attention first", got)
	}
	got = core.Untracked(s.Scope, func() []protocol.SessionSnapshot { return s.Shares.ShareSessions("LOGIN") })
	if len(got) != 1 || got[0].ID != "se-1" {
		t.Fatalf("search = %+v", got)
	}
	s.Shares.LastHost.Set("studio")
	hosts := core.Untracked(s.Scope, s.Shares.HostsByRecent)
	if hosts[0].ID != "studio" {
		t.Fatalf("hosts = %+v, want the last used first", hosts)
	}
}

func TestOutboxKeepsOfflineMessagesAcrossRestarts(t *testing.T) {
	backend := mapBackend{}
	dir := t.TempDir()
	s, _ := newShareTestState(t, backend, dir)
	s.SelectedSessionID.Set("se-1")
	s.SendPrompt("First: run the tests")
	s.SendPrompt("Second: fix what fails")
	if got := s.ComposerDraft.GetUntracked(); got != "" {
		t.Fatalf("composer = %q, want it emptied once the message waits in the outbox", got)
	}

	// A new launch finds both messages for the host, oldest first, with the IDs they were written with.
	first := core.Untracked(s.Scope, s.Outbox.Entries)
	again, _ := newShareTestState(t, backend, dir)
	entries := core.Untracked(again.Scope, again.Outbox.Entries)
	if len(entries) != 2 || entries[0].Text != "First: run the tests" || entries[1].Text != "Second: fix what fails" {
		t.Fatalf("entries after restart = %v", entries)
	}
	if entries[0].ID != first[0].ID || entries[1].ID != first[1].ID {
		t.Fatalf("IDs changed across the restart: %v vs %v", entries, first)
	}
	// Another host has its own outbox.
	again.ActiveHostID.Set("studio")
	if got := core.Untracked(again.Scope, again.Outbox.Entries); len(got) != 0 {
		t.Fatalf("studio's outbox = %v", got)
	}
	again.ActiveHostID.Set("local")

	// Cancel takes a message out and puts its text back into the session's composer.
	again.SelectedSessionID.Set("se-1")
	again.Outbox.Cancel(entries[1].ID)
	if got := again.ComposerDraft.GetUntracked(); got != "Second: fix what fails" {
		t.Fatalf("composer after cancel = %q", got)
	}
	if got := core.Untracked(again.Scope, again.Outbox.Entries); len(got) != 1 || got[0].ID != entries[0].ID {
		t.Fatalf("entries after cancel = %v", got)
	}
}

func TestComposerDraftsAreKeptPerHost(t *testing.T) {
	// A draft stored before drafts were kept per host belongs to the first host that shows its session.
	backend := mapBackend{"kaji.composerDrafts": `{"version":0,"value":{"session:se-1":{"text":"Draft from before"}}}`}
	s, _ := newShareTestState(t, backend, t.TempDir())
	s.SelectedSessionID.Set("se-1")
	if got := s.ComposerDraft.GetUntracked(); got != "Draft from before" {
		t.Fatalf("composer = %q, want the earlier draft", got)
	}
	// The same session ID on another host has a draft of its own.
	s.ActiveHostID.Set("studio")
	if got := s.ComposerDraft.GetUntracked(); got != "" {
		t.Fatalf("studio composer = %q, want empty", got)
	}
	s.ComposerDraft.Set("Studio draft")
	s.ActiveHostID.Set("local")
	if got := s.ComposerDraft.GetUntracked(); got != "Draft from before" {
		t.Fatalf("local composer = %q", got)
	}
	if got := s.Chat.Draft(hostDraftKey("studio", "session:se-1")).Text; got != "Studio draft" {
		t.Fatalf("studio draft = %q", got)
	}
	if _, ok := s.Chat.legacy["session:se-1"]; ok {
		t.Fatal("the earlier draft was not claimed")
	}
}

func TestViewedFileCacheEvictsLeastRecentAndReadsOffline(t *testing.T) {
	backend := mapBackend{}
	dir := t.TempDir()
	s, q := newShareTestState(t, backend, dir)
	c := s.ViewedFiles
	at := time.Date(2026, 12, 3, 10, 42, 0, 0, time.UTC)
	read := func(path, content string) protocol.FileReadResponse {
		return protocol.FileReadResponse{Path: path, Content: content, Language: "go", Size: int64(len(content)), Kind: "text", Revision: "r1"}
	}
	store := func(path, content string) {
		c.store(viewedText, "local", "/repo", path, int64(len(content)), read(path, content), []byte(content), at)
	}
	// The cache holds 3 files and 40 bytes, and no file over 16 bytes.
	store("a.go", "package a")
	store("b.go", "package b")
	store("c.go", "package c//")
	store("big.go", "0123456789abcdefg")
	if _, _, _, ok := c.Offline("local", "/repo", "big.go"); ok {
		t.Fatal("a file over the size limit was cached")
	}
	// Opening a.go makes b.go the least recently opened, so a fourth file evicts it.
	if res, _, fetched, ok := c.Offline("local", "/repo", "a.go"); !ok || res.Content != "package a" || res.Language != "go" || !fetched.Equal(at) {
		t.Fatalf("a.go = %+v %v %v", res, fetched, ok)
	}
	store("d.go", "package d")
	if _, _, _, ok := c.Offline("local", "/repo", "b.go"); ok {
		t.Fatal("b.go survived as the least recently opened file")
	}
	// e.go and f.go push out c.go and a.go by count; then the three left take 41 bytes, so d.go goes by size.
	store("e.go", "package eeeeeeee")
	store("f.go", "package ffffffff")
	for _, p := range []string{"a.go", "c.go", "d.go"} {
		if _, _, _, ok := c.Offline("local", "/repo", p); ok {
			t.Fatalf("%s survived eviction", p)
		}
	}
	if _, _, _, ok := c.Offline("local", "/repo", "e.go"); !ok {
		t.Fatal("e.go was evicted")
	}
	// Another host's same path is a different file.
	if _, _, _, ok := c.Offline("studio", "/repo", "d.go"); ok {
		t.Fatal("the cache answered for another host")
	}
	q.drain()

	// The index and the copies outlast a restart.
	again, _ := newShareTestState(t, backend, dir)
	if res, _, _, ok := again.ViewedFiles.Offline("local", "/repo", "f.go"); !ok || res.Content != "package ffffffff" {
		t.Fatalf("f.go after restart = %+v %v", res, ok)
	}
	// A copy that no longer matches its hash is dropped rather than shown.
	v, _ := again.ViewedFiles.lru.Peek(viewedFileKey(viewedText, "local", "/repo", "e.go"))
	if err := os.WriteFile(filepath.Join(dir, "viewed-files", v.Blob), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := again.ViewedFiles.Offline("local", "/repo", "e.go"); ok {
		t.Fatal("a corrupted copy was shown")
	}
	// Images keep their bytes beside the read.
	again.ViewedFiles.store(viewedText, "local", "/repo", "logo.png", 0, protocol.FileReadResponse{Path: "logo.png", Kind: protocol.FileKindImage, Binary: true}, nil, at)
	again.ViewedFiles.store(viewedImage, "local", "/repo", "logo.png", 4, protocol.FileReadResponse{}, []byte("\x89PNG"), at)
	if res, img, _, ok := again.ViewedFiles.Offline("local", "/repo", "logo.png"); !ok || res.Kind != protocol.FileKindImage || string(img) != "\x89PNG" {
		t.Fatalf("logo.png = %+v %q %v", res, img, ok)
	}
}
