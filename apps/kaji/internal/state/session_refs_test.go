package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func newSessionRefTestState() *AppState {
	s := newComposerTestState(mapBackend{})
	s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "kaji-here"})
	s.HubHosts.Set([]protocol.ConnectedHost{{ID: "h-1", Name: "Studio", ServerID: "kaji-far", Status: "online"}})
	now := time.Now()
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Auth"}})
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "se-old", Title: "Login spike", WorkspaceID: "ws-1", Archived: true, UpdatedAt: now.Add(-time.Hour)},
		{ID: "se-1", Title: "Login fix", WorkspaceID: "ws-1", UpdatedAt: now.Add(-2 * time.Hour)},
		{ID: "se-2", Title: "Login tests", WorkspaceID: "ws-1", UpdatedAt: now},
	})
	// A fresh fetch of the connected host's sessions, so suggestions do not start another.
	s.Chat.remoteRefs = remoteSessionRefs{fetched: now, hosts: map[string]remoteSessionList{"h-1": {serverID: "kaji-far", name: "Studio", sessions: []protocol.SessionSnapshot{{ID: "se-far", Title: "Login on Linux", Archived: true}}}}}
	return s
}

func TestSessionRefCandidatesOrderActiveArchivedRemote(t *testing.T) {
	s := newSessionRefTestState()
	got := s.SessionRefCandidates("login")
	var refs []string
	for _, c := range got {
		refs = append(refs, c.Ref)
	}
	want := []string{"se-2", "se-1", "se-old", "kaji-far/se-far"}
	if len(refs) != len(want) {
		t.Fatalf("candidates = %v, want %v", refs, want)
	}
	for i := range want {
		if refs[i] != want[i] {
			t.Fatalf("candidates = %v, want %v", refs, want)
		}
	}
	if !got[2].Archived || !got[3].Remote || !got[3].Archived || got[3].Detail != "Studio" || got[0].Detail != "Auth" {
		t.Fatalf("candidate details = %+v", got)
	}
	// One character lists this host only; the session on screen is left out.
	s.SelectedSessionID.Set("se-2")
	if got := s.SessionRefCandidates("l"); len(got) != 2 || got[0].Ref != "se-1" || got[1].Ref != "se-old" {
		t.Fatalf("one-character candidates = %+v", got)
	}
}

func TestSessionMentionsAttachArchivedAndRemoteSessions(t *testing.T) {
	s := newSessionRefTestState()
	s.UpdateComposerDraft("compare @session:se-old with @session:kaji-far/se-far and @session:kaji-here/se-1 and @session:kaji-gone/se-x ")
	atts := s.PendingAttachments.GetUntracked()
	byPath := map[string]string{}
	for _, a := range atts {
		byPath[a.Path] = a.Name
	}
	if len(atts) != 3 || byPath["se-old"] != "Login spike" || byPath["kaji-far/se-far"] != "Login on Linux" || byPath["se-1"] != "Login fix" {
		t.Fatalf("attachments = %+v, want the archived, remote and own-host sessions (not the unknown host)", atts)
	}
}

func TestSessionLinksInDraftBecomeMentions(t *testing.T) {
	s := newSessionRefTestState()
	local := BuildSessionDeepLink("kaji-here", "se-1")
	remote := BuildSessionDeepLink("kaji-far", "se-far")
	// A pasted link is rewritten at once, wherever it lands.
	s.UpdateComposerDraft("see " + local)
	if got := s.ComposerDraft.GetUntracked(); got != "see @session:se-1" {
		t.Fatalf("draft = %q", got)
	}
	s.UpdateComposerDraft("see @session:se-1 and " + remote + " too")
	if got := s.ComposerDraft.GetUntracked(); got != "see @session:se-1 and @session:kaji-far/se-far too" {
		t.Fatalf("draft = %q", got)
	}
	if n := len(s.PendingAttachments.GetUntracked()); n != 2 {
		t.Fatalf("attachments = %d, want both sessions", n)
	}
	// A link typed character by character waits for the space after it.
	s.ComposerDraft.Set("x " + local[:len(local)-1])
	s.UpdateComposerDraft("x " + local)
	if got := s.ComposerDraft.GetUntracked(); got != "x "+local {
		t.Fatalf("a link still being typed was rewritten: %q", got)
	}
	s.UpdateComposerDraft("x " + local + " ")
	if got := s.ComposerDraft.GetUntracked(); got != "x @session:se-1 " {
		t.Fatalf("draft = %q", got)
	}
	// Prompt links and links to hosts that are not connected stay as written.
	for _, keep := range []string{local + "?prompt=hi", BuildSessionDeepLink("kaji-gone", "se-x"), local + "/extra"} {
		s.ComposerDraft.Set("")
		s.UpdateComposerDraft(keep)
		if got := s.ComposerDraft.GetUntracked(); got != keep {
			t.Fatalf("draft = %q, want %q kept", got, keep)
		}
	}
}

func TestWorkspaceSessionAndMention(t *testing.T) {
	s := newSessionRefTestState()
	if got := s.WorkspaceSessionID("ws-1"); got != "se-2" {
		t.Fatalf("workspace session = %q", got)
	}
	s.ComposerDraft.Set("look at")
	s.MentionSession("se-1")
	if got := s.ComposerDraft.GetUntracked(); got != "look at @session:se-1 " {
		t.Fatalf("draft = %q", got)
	}
	if atts := s.PendingAttachments.GetUntracked(); len(atts) != 1 || atts[0].Path != "se-1" {
		t.Fatalf("attachments = %+v", atts)
	}
	if l := s.SessionRefChipLink("kaji-far/se-far"); l.ServerID != "kaji-far" || l.SessionID != "se-far" {
		t.Fatalf("chip link = %+v", l)
	}
	if l := s.SessionRefChipLink("se-1"); l.ServerID != "kaji-here" {
		t.Fatalf("chip link = %+v", l)
	}
}
