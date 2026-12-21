package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func newAgentRefTestState() *AppState {
	s := newComposerTestState(mapBackend{})
	s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "kaji-here"})
	s.HubHosts.Set([]protocol.ConnectedHost{{ID: "h-1", Name: "Studio", ServerID: "kaji-far", Status: "online"}})
	now := time.Now()
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Auth"}})
	s.Agents.Set([]protocol.AgentSnapshot{
		{ID: "ag-old", Title: "Login spike", WorkspaceID: "ws-1", Archived: true, UpdatedAt: now.Add(-time.Hour)},
		{ID: "ag-1", Title: "Login fix", WorkspaceID: "ws-1", UpdatedAt: now.Add(-2 * time.Hour)},
		{ID: "ag-2", Title: "Login tests", WorkspaceID: "ws-1", UpdatedAt: now},
	})
	// A fresh fetch of the connected host's agents, so suggestions do not start another.
	s.Chat.remoteRefs = remoteAgentRefs{fetched: now, hosts: map[string]remoteAgentList{"h-1": {serverID: "kaji-far", name: "Studio", agents: []protocol.AgentSnapshot{{ID: "ag-far", Title: "Login on Linux", Archived: true}}}}}
	return s
}

func TestAgentRefCandidatesOrderActiveArchivedRemote(t *testing.T) {
	s := newAgentRefTestState()
	got := s.AgentRefCandidates("login")
	var refs []string
	for _, c := range got {
		refs = append(refs, c.Ref)
	}
	want := []string{"ag-2", "ag-1", "ag-old", "kaji-far/ag-far"}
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
	// One character lists this host only; the agent on screen is left out.
	s.SelectedAgentID.Set("ag-2")
	if got := s.AgentRefCandidates("l"); len(got) != 2 || got[0].Ref != "ag-1" || got[1].Ref != "ag-old" {
		t.Fatalf("one-character candidates = %+v", got)
	}
}

func TestAgentMentionsAttachArchivedAndRemoteAgents(t *testing.T) {
	s := newAgentRefTestState()
	s.UpdateComposerDraft("compare @agent:ag-old with @agent:kaji-far/ag-far and @agent:kaji-here/ag-1 and @agent:kaji-gone/ag-x ")
	atts := s.PendingAttachments.GetUntracked()
	byPath := map[string]string{}
	for _, a := range atts {
		byPath[a.Path] = a.Name
	}
	if len(atts) != 3 || byPath["ag-old"] != "Login spike" || byPath["kaji-far/ag-far"] != "Login on Linux" || byPath["ag-1"] != "Login fix" {
		t.Fatalf("attachments = %+v, want the archived, remote and own-host agents (not the unknown host)", atts)
	}
}

func TestAgentLinksInDraftBecomeMentions(t *testing.T) {
	s := newAgentRefTestState()
	local := BuildAgentDeepLink("kaji-here", "ag-1")
	remote := BuildAgentDeepLink("kaji-far", "ag-far")
	// A pasted link is rewritten at once, wherever it lands.
	s.UpdateComposerDraft("see " + local)
	if got := s.ComposerDraft.GetUntracked(); got != "see @agent:ag-1" {
		t.Fatalf("draft = %q", got)
	}
	s.UpdateComposerDraft("see @agent:ag-1 and " + remote + " too")
	if got := s.ComposerDraft.GetUntracked(); got != "see @agent:ag-1 and @agent:kaji-far/ag-far too" {
		t.Fatalf("draft = %q", got)
	}
	if n := len(s.PendingAttachments.GetUntracked()); n != 2 {
		t.Fatalf("attachments = %d, want both agents", n)
	}
	// A link typed character by character waits for the space after it.
	s.ComposerDraft.Set("x " + local[:len(local)-1])
	s.UpdateComposerDraft("x " + local)
	if got := s.ComposerDraft.GetUntracked(); got != "x "+local {
		t.Fatalf("a link still being typed was rewritten: %q", got)
	}
	s.UpdateComposerDraft("x " + local + " ")
	if got := s.ComposerDraft.GetUntracked(); got != "x @agent:ag-1 " {
		t.Fatalf("draft = %q", got)
	}
	// Prompt links and links to hosts that are not connected stay as written.
	for _, keep := range []string{local + "?prompt=hi", BuildAgentDeepLink("kaji-gone", "ag-x"), local + "/extra"} {
		s.ComposerDraft.Set("")
		s.UpdateComposerDraft(keep)
		if got := s.ComposerDraft.GetUntracked(); got != keep {
			t.Fatalf("draft = %q, want %q kept", got, keep)
		}
	}
}

func TestWorkspaceAgentAndMention(t *testing.T) {
	s := newAgentRefTestState()
	if got := s.WorkspaceAgentID("ws-1"); got != "ag-2" {
		t.Fatalf("workspace agent = %q", got)
	}
	s.ComposerDraft.Set("look at")
	s.MentionAgent("ag-1")
	if got := s.ComposerDraft.GetUntracked(); got != "look at @agent:ag-1 " {
		t.Fatalf("draft = %q", got)
	}
	if atts := s.PendingAttachments.GetUntracked(); len(atts) != 1 || atts[0].Path != "ag-1" {
		t.Fatalf("attachments = %+v", atts)
	}
	if l := s.AgentRefChipLink("kaji-far/ag-far"); l.ServerID != "kaji-far" || l.AgentID != "ag-far" {
		t.Fatalf("chip link = %+v", l)
	}
	if l := s.AgentRefChipLink("ag-1"); l.ServerID != "kaji-here" {
		t.Fatalf("chip link = %+v", l)
	}
}
