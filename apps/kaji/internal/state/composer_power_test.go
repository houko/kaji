package state

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// mapBackend keeps storage entries in a map shared by the roots of one test, as an app's storage outlives a launch.
type mapBackend map[string]string

func (m mapBackend) Load() (map[string]string, error) {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out, nil
}

func (m mapBackend) Write(c core.StorageChange) {
	switch c.Op {
	case core.StorageSet:
		m[c.Key] = c.Value
	case core.StorageRemove:
		delete(m, c.Key)
	case core.StorageClear:
		clear(m)
	}
}

// newComposerTestState builds the parts of AppState the composer uses, over storage kept in backend.
func newComposerTestState(backend mapBackend) *AppState {
	// Posted work (toast timers, the draft store's delayed write) is not run: the tests read state right after each call.
	return newComposerTestStateOn(backend, func(func()) {})
}

// newComposerTestStateOn is newComposerTestState with post taking the posted work.
func newComposerTestStateOn(backend mapBackend, post func(func())) *AppState {
	return newComposerTestWindow(core.NewStore(backend), post)
}

// newComposerTestWindow is newComposerTestStateOn as one of several windows that share the app's storage.
func newComposerTestWindow(store *core.Store, post func(func())) *AppState {
	cx := core.NewRoot(core.RootOptions{Storage: store, Post: post})
	s := &AppState{
		Scope:               cx,
		Toasts:              ui.NewToaster(cx),
		Hosts:               core.NewSignalFunc(cx, []HostEntry{{ID: "local", Name: "Local", IsLocal: true}}, nil),
		ActiveHostID:        core.NewSignal(cx, "local"),
		SelectedSessionID:   core.NewSignal(cx, ""),
		SelectedWorkspaceID: core.NewSignal(cx, "ws-1"),
		ComposerDraft:       core.NewSignal(cx, ""),
		PendingAttachments:  core.NewSignalFunc(cx, []protocol.SessionAttachment(nil), nil),
		ComposerProvider:    core.NewSignal(cx, ""),
		ComposerModel:       core.NewSignal(cx, ""),
		ComposerMode:        core.NewSignal(cx, ""),
		ComposerThinking:    core.NewSignal(cx, ""),
		ComposerOptions:     core.NewSignalFunc(cx, map[string]any(nil), nil),
		Profiles:            core.NewSignalFunc(cx, []protocol.SessionProfile(nil), nil),
		SelectedProfileID:   core.NewSignal(cx, ""),
		Sessions:            core.NewSignalFunc(cx, []protocol.SessionSnapshot(nil), nil),
		Workspaces:          core.NewSignalFunc(cx, []protocol.Workspace(nil), nil),
		Providers:           core.NewSignalFunc(cx, []protocol.ProviderSnapshotEntry(nil), nil),
		SplitPane:           core.NewSignal(cx, PaneKind("")),
		SplitSessionID:      core.NewSignal(cx, ""),
		SplitDraft:          core.NewSignal(cx, ""),
		SplitAttachments:    core.NewSignalFunc(cx, []protocol.SessionAttachment(nil), nil),
		HubHosts:            core.NewSignalFunc(cx, []protocol.ConnectedHost(nil), nil),
		ServerInfo:          core.NewSignal(cx, protocol.ServerInfoPayload{}),
		RemoteSessions:      core.NewSignalFunc(cx, map[string]RemoteHost(nil), nil),
	}
	s.remoteSessions = remoteSessionsState{inFlight: map[string]bool{}, tried: map[string]time.Time{}, answers: map[string][]*remoteAnswer{}}
	s.ForgeComposer = newForgeComposerState(cx)
	s.Chat = newChatUXState(cx, s)
	addDictationTestState(s)
	return s
}

// addDictationTestState gives a test state what sending needs to end a recording.
func addDictationTestState(s *AppState) {
	s.Speech = newSpeechState(s.Scope)
	s.VoiceRecording = core.NewSignal(s.Scope, false)
	s.VoiceModeEnabled = core.NewSignal(s.Scope, false)
	s.VoiceLiveTranscript = core.NewSignal(s.Scope, "")
	s.VoiceLevel = core.NewSignal(s.Scope, float32(0))
	s.VoiceMuted = core.NewSignal(s.Scope, false)
}

func TestQueueRecoveryDoesNotMergeDraftOrAttachments(t *testing.T) {
	disk := mapBackend{}
	s := newComposerTestState(disk)
	s.SelectedSessionID.Set("session")
	key := s.Chat.SessionDraftKey("session")
	a := protocol.SessionAttachment{Name: "old.md", Path: "old"}
	b := protocol.SessionAttachment{Name: "new.md", Path: "new"}
	s.ComposerDraft.Set("new")
	s.PendingAttachments.Set([]protocol.SessionAttachment{b})
	s.Chat.recoverQueued(key, protocol.QueuedMessage{Text: "old", Attachments: []protocol.SessionAttachment{a}})
	if s.ComposerDraft.GetUntracked() != "new" || len(s.PendingAttachments.GetUntracked()) != 1 || s.PendingAttachments.GetUntracked()[0] != b {
		t.Fatal("recovering a queued item overwrote another draft")
	}
	s = newComposerTestState(disk)
	s.SelectedSessionID.Set("session")
	saved := s.Chat.Recovered(key)
	if len(saved) != 1 || saved[0].Text != "old" || saved[0].Attachments[0] != a {
		t.Fatal("recovery lost its own attachments")
	}
	s.ActiveHostID.Set("other")
	if s.Chat.RestoreQueued(key, 0) {
		t.Fatal("restored on another host")
	}
	s.ActiveHostID.Set("local")
	s.ComposerDraft.Set("")
	s.PendingAttachments.Set(nil)
	if !s.Chat.RestoreQueued(key, 0) || s.ComposerDraft.GetUntracked() != "old" || len(s.Chat.Recovered(key)) != 0 {
		t.Fatal("recovery was not one-shot")
	}
}

func TestPromptStashPersistsAndRestores(t *testing.T) {
	backend := mapBackend{}
	s := newComposerTestState(backend)
	file := protocol.SessionAttachment{Type: "uploaded_file", Name: "spec.md", Path: ".kaji/uploads/spec.md", MimeType: "text/markdown"}
	s.ComposerDraft.Set("Refactor the parser\nthen add tests")
	s.PendingAttachments.Set([]protocol.SessionAttachment{file})
	if !s.Chat.StashComposer() {
		t.Fatal("stash refused a composer with content")
	}
	if s.ComposerDraft.GetUntracked() != "" || len(s.PendingAttachments.GetUntracked()) != 0 {
		t.Fatal("stashing left the composer filled")
	}
	if s.Chat.StashComposer() {
		t.Fatal("an empty composer was stashed")
	}

	// A later launch reads the stash back.
	s = newComposerTestState(backend)
	entries := core.Untracked(s.Scope, s.Chat.StashEntries)
	if len(entries) != 1 || entries[0].Text != "Refactor the parser\nthen add tests" || len(entries[0].Attachments) != 1 || entries[0].Attachments[0].Path != file.Path {
		t.Fatalf("stash after relaunch = %+v", entries)
	}
	if got := PromptStashSnippet(entries[0]); got != "Refactor the parser" {
		t.Fatalf("snippet = %q", got)
	}

	// Restoring over a draft asks first; confirming replaces the draft and takes the entry out of the stash.
	s.ComposerDraft.Set("half-written thought")
	s.Chat.RestoreStash(entries[0].ID)
	if s.Chat.PendingReplacement.GetUntracked() == nil || s.ComposerDraft.GetUntracked() != "half-written thought" {
		t.Fatal("restore replaced a draft without asking")
	}
	s.Chat.ConfirmReplacement()
	if s.ComposerDraft.GetUntracked() != entries[0].Text || len(s.PendingAttachments.GetUntracked()) != 1 {
		t.Fatalf("composer after restore = %q %+v", s.ComposerDraft.GetUntracked(), s.PendingAttachments.GetUntracked())
	}
	if n := len(core.Untracked(s.Scope, s.Chat.StashEntries)); n != 0 {
		t.Fatalf("restored entry still stashed (%d entries)", n)
	}
}

func TestOfferDraftAsksBeforeDroppingAttachments(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	file := protocol.SessionAttachment{Type: "uploaded_file", Name: "log.txt", Path: ".kaji/uploads/log.txt", MimeType: "text/plain"}
	s.ComposerDraft.Set("Also check CI")
	s.PendingAttachments.Set([]protocol.SessionAttachment{file})
	// The same text without the draft's attachment would drop it, so the user is asked.
	s.Chat.OfferDraft(s.Chat.ActiveDraftKey(), ComposerDraftEntry{Text: "Also check CI"}, "")
	if s.Chat.PendingReplacement.GetUntracked() == nil || len(s.PendingAttachments.GetUntracked()) != 1 {
		t.Fatal("an offered draft dropped the composer's attachment without asking")
	}
	s.Chat.PendingReplacement.Set(nil)
	s.PendingAttachments.Set(nil)
	// The same text alone replaces nothing worth asking about.
	s.Chat.OfferDraft(s.Chat.ActiveDraftKey(), ComposerDraftEntry{Text: "Also check CI"}, "")
	if s.Chat.PendingReplacement.GetUntracked() != nil {
		t.Fatal("asked before replacing a draft with the same text")
	}
}

func TestPromptStashRefusesWhenFull(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	full := make([]PromptStashEntry, PromptStashMax)
	for i := range full {
		full[i] = PromptStashEntry{ID: "e" + strconv.Itoa(i), Text: "old"}
	}
	if err := s.Chat.Stash.Set(full); err != nil {
		t.Fatal(err)
	}
	s.ComposerDraft.Set("one more")
	if s.Chat.StashComposer() {
		t.Fatal("a full stash took another prompt")
	}
	if s.ComposerDraft.GetUntracked() != "one more" || len(core.Untracked(s.Scope, s.Chat.StashEntries)) != PromptStashMax {
		t.Fatal("a refused stash changed the composer or the stash")
	}
	s.Chat.DeleteStash(full[3].ID)
	if !s.Chat.StashComposer() {
		t.Fatal("stash refused after a delete made room")
	}
}

func TestLargePasteIsSuppressedAndSessionMentionsAttach(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "se-1", Title: "Login fix", WorkspaceID: "ws-1"},
		{ID: "se-2", Title: "Old", WorkspaceID: "ws-1", Archived: true},
	})
	s.ComposerDraft.Set("see ")
	big := strings.Repeat("log line\n", LargePasteBytes/8)
	s.Chat.suppressedPaste = big
	s.UpdateComposerDraft("see " + big)
	if got := s.ComposerDraft.GetUntracked(); got != "see " {
		t.Fatalf("a large paste reached the draft (%d bytes)", len(got))
	}

	s.UpdateComposerDraft("compare with @session:se-1 and @session:se-missing ")
	atts := s.PendingAttachments.GetUntracked()
	if len(atts) != 1 || atts[0].Type != protocol.AttachmentSessionRef || atts[0].Path != "se-1" || atts[0].Name != "Login fix" {
		t.Fatalf("attachments = %+v, want a reference to the known session only", atts)
	}
	s.RemovePendingAttachment(atts[0])
	s.UpdateComposerDraft("compare with @session:se-1 and more")
	if n := len(s.PendingAttachments.GetUntracked()); n != 0 {
		t.Fatal("a detached reference came back while its mention stayed")
	}
	if got := s.SessionRefCandidates("login"); len(got) != 1 || got[0].Ref != "se-1" {
		t.Fatalf("candidates = %+v", got)
	}
}

func TestAttachResponseQuoteClipsAndDedupes(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.SelectedSessionID.Set("se-1")
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-1", Title: "Refactor"}})
	s.AttachResponseQuote("se-1", "msg-1", strings.Repeat("é", protocol.ResponseQuoteMaxChars+10))
	s.AttachResponseQuote("se-1", "msg-1", strings.Repeat("é", protocol.ResponseQuoteMaxChars+10))
	atts := s.PendingAttachments.GetUntracked()
	if len(atts) != 1 || atts[0].Type != protocol.AttachmentResponseQuote || atts[0].Path != "msg-1" || len([]rune(atts[0].Data)) != protocol.ResponseQuoteMaxChars {
		t.Fatalf("quotes = %d %+v", len(atts), atts)
	}
	s.AttachResponseQuote("se-1", "msg-1", "another part")
	if n := len(s.PendingAttachments.GetUntracked()); n != 2 {
		t.Fatalf("a second excerpt of the same message was not attached (%d)", n)
	}
}

func TestParsePromptLink(t *testing.T) {
	cases := []struct {
		raw  string
		want *PromptLink
		err  error
	}{
		{"kaji://new?prompt=Fix%20the%20build&repo=acme/rocket&provider=codex&model=gpt-5.5", &PromptLink{Prompt: "Fix the build", Repo: "acme/rocket", Provider: "codex", Model: "gpt-5.5"}, nil},
		{"kaji://new?prompt=Hi&repo=https://github.com/acme/rocket/pull/3", &PromptLink{Prompt: "Hi", Repo: "acme/rocket"}, nil},
		{"kaji://new?prompt=Hi&repo=git@gitlab.com:acme/rocket.git", &PromptLink{Prompt: "Hi", Repo: "acme/rocket"}, nil},
		{"kaji://new?repo=acme/rocket", &PromptLink{Repo: "acme/rocket"}, nil},
		{"kaji://new?prompt=a%E2%80%8Bb%F3%A0%81%81c%E2%80%AEd", &PromptLink{Prompt: "abcd", Hidden: 3}, nil},
		{"kaji://new?prompt=%F0%9F%91%A8%E2%80%8D%F0%9F%92%BB%20ok%E2%80%8Dx", &PromptLink{Prompt: "👨‍💻 okx", Hidden: 1}, nil},
		{"kaji://new?prompt=line%0D%0Anext", &PromptLink{Prompt: "line\nnext"}, nil},
		{"kaji://h/srv-1/session/se-9?prompt=Also%20check%20CI", &PromptLink{Prompt: "Also check CI", ServerID: "srv-1", SessionID: "se-9"}, nil},
		{"kaji://new?prompt=" + strings.Repeat("x", PromptLinkMaxChars+1), nil, ErrPromptLinkTooLong},
		{"kaji://new?prompt=%E2%80%8B%E2%80%8B", nil, ErrPromptLinkOnlyHidden},
		{"kaji://new?prompt=Hi&repo=not%20a%20repo", nil, ErrPromptLinkRepo},
		{"kaji://new?prompt=Hi&repo=a/b/c", nil, ErrPromptLinkRepo},
		{"kaji://h/srv-1/session/se-9", nil, nil},
		{"kaji://pair?offer=x", nil, nil},
		{"https://example.com/new?prompt=x", nil, nil},
		{"paseo://new?prompt=x", nil, nil},
	}
	for _, c := range cases {
		got, err := ParsePromptLink(c.raw)
		if !errors.Is(err, c.err) || (c.err != nil && got != nil) {
			t.Errorf("ParsePromptLink(%.60q) error = %v, want %v", c.raw, err, c.err)
			continue
		}
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("ParsePromptLink(%.60q) = %+v, want %+v", c.raw, got, c.want)
		}
	}
}

func TestBuildPromptLinkRoundTrips(t *testing.T) {
	for _, l := range []PromptLink{
		{Prompt: "Fix it & ship\nplease", Repo: "acme/rocket", Provider: "claude", Model: "opus"},
		{Prompt: "Look again", ServerID: "srv 1", SessionID: "se-9"},
	} {
		raw := BuildPromptLink(l)
		got, err := ParsePromptLink(raw)
		if err != nil || got == nil || *got != l {
			t.Errorf("%s parsed back to %+v, %v; want %+v", raw, got, err, l)
		}
	}
}

func TestPickPromptLinkWorkspace(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	projects := []protocol.Project{
		{ID: "p1", Path: "/src/rocket", RemoteURL: "git@github.com:acme/rocket.git", UpdatedAt: t0},
		{ID: "p2", Path: "/src/rocket-fork", RemoteURL: "https://github.com/acme/rocket", UpdatedAt: t0.Add(time.Hour)},
		{ID: "p3", Path: "/src/blog", RemoteURL: "https://github.com/acme/blog"},
	}
	workspaces := []protocol.Workspace{
		{ID: "w1", ProjectID: "p1", Cwd: "/src/rocket", UpdatedAt: t0.Add(3 * time.Hour)},
		{ID: "w2", ProjectID: "p2", Cwd: "/src/rocket-fork", UpdatedAt: t0.Add(2 * time.Hour)},
		{ID: "w3", Cwd: "/src/rocket", UpdatedAt: t0.Add(5 * time.Hour), Archived: true},
		{ID: "w4", ProjectID: "p3", Cwd: "/src/blog", UpdatedAt: t0.Add(time.Hour)},
	}
	if ws, _ := pickPromptLinkWorkspace("ACME/rocket", "w4", projects, workspaces); ws == nil || ws.ID != "w1" {
		t.Fatalf("repo link opened %+v, want the most recent live workspace of a matching project", ws)
	}
	if ws, _ := pickPromptLinkWorkspace("", "w4", projects, workspaces); ws == nil || ws.ID != "w4" {
		t.Fatalf("repo-less link opened %+v, want the selected workspace", ws)
	}
	if ws, _ := pickPromptLinkWorkspace("", "", projects, workspaces); ws == nil || ws.ID != "w1" {
		t.Fatalf("repo-less link without a selection opened %+v, want the most recent workspace", ws)
	}
	if ws, p := pickPromptLinkWorkspace("acme/rocket", "", projects, workspaces[2:3]); ws != nil || p == nil || p.ID != "p2" {
		t.Fatalf("project without a workspace = %+v, %+v; want the most recent project", ws, p)
	}
	if ws, p := pickPromptLinkWorkspace("acme/unknown", "", projects, workspaces); ws != nil || p != nil {
		t.Fatalf("unknown repo = %+v, %+v", ws, p)
	}
}

func TestQueueMoveUsesStableIDs(t *testing.T) {
	rows := []protocol.QueuedMessage{{ID: "a", Text: "same"}, {ID: "b", Text: "same"}, {ID: "c"}}
	for _, tc := range []struct{ from, to, want string }{{"a", "c", "bca"}, {"c", "a", "cab"}, {"b", "c", "acb"}, {"b", "b", ""}, {"gone", "b", ""}, {"b", "gone", ""}} {
		req, ok := queueMove("session", rows, tc.from, tc.to)
		if ok != (tc.want != "") || strings.Join(req.MessageIDs, "") != tc.want {
			t.Fatalf("%s to %s: %+v", tc.from, tc.to, req)
		}
		if ok && (strings.Join(req.ExpectedIDs, "") != "abc" || req.SessionID != "session") {
			t.Fatalf("lost original order: %+v", req)
		}
	}
	if rows[0].ID != "a" || rows[1].ID != "b" || rows[2].ID != "c" {
		t.Fatal("changed the live snapshot")
	}
}
