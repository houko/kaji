package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPetStatus(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	running := func(id, ws string) protocol.AgentSnapshot {
		return protocol.AgentSnapshot{ID: id, WorkspaceID: ws, Title: id, Status: protocol.AgentStatusRunning, UpdatedAt: now}
	}
	unread := func(id, ws, reason string, since time.Duration) protocol.AgentSnapshot {
		return protocol.AgentSnapshot{ID: id, WorkspaceID: ws, Title: id, Status: protocol.AgentStatusIdle, AttentionRequired: true, AttentionReason: reason, AttentionTimestamp: ago(since), UpdatedAt: *ago(since)}
	}
	asking := func(id, ws string) protocol.AgentSnapshot {
		a := running(id, ws)
		a.PendingPermissions = []protocol.AgentPermissionRequest{{ID: "p"}}
		return a
	}
	child := asking("child", "a")
	child.ParentAgentID = "boss"
	limited := protocol.AgentSnapshot{ID: "limited", WorkspaceID: "a", Status: protocol.AgentStatusError, UsageLimit: &protocol.AgentUsageLimit{ResetAt: ago(-time.Hour), AutoResume: true}, UpdatedAt: now}
	archived := asking("gone", "a")
	archived.Archived = true
	later := now.Add(time.Hour)

	for _, c := range []struct {
		name   string
		spaces []protocol.Workspace
		agents []protocol.AgentSnapshot
		remote []RemoteHost
		mood   PetMood
		target string
		host   string
		until  bool
	}{
		{name: "nothing at all", mood: PetIdle},
		{name: "idle points at the last active workspace", spaces: []protocol.Workspace{{ID: "a", UpdatedAt: *ago(time.Hour)}, {ID: "b", UpdatedAt: *ago(time.Minute)}, {ID: "old", Archived: true, UpdatedAt: now}}, mood: PetIdle, target: "b/"},
		{name: "working", spaces: []protocol.Workspace{{ID: "a"}}, agents: []protocol.AgentSnapshot{running("one", "a")}, mood: PetWorking, target: "a/one"},
		{name: "a question outranks a fresh finish", spaces: []protocol.Workspace{{ID: "a"}, {ID: "b"}}, agents: []protocol.AgentSnapshot{unread("done", "a", protocol.AttentionFinished, time.Second), asking("ask", "b")}, mood: PetWaiting, target: "b/ask"},
		{name: "a child waits through its top-level agent", spaces: []protocol.Workspace{{ID: "a"}}, agents: []protocol.AgentSnapshot{running("boss", "a"), child}, mood: PetWaiting, target: "a/boss"},
		{name: "a fresh finish covers what still runs", spaces: []protocol.Workspace{{ID: "a"}, {ID: "b"}}, agents: []protocol.AgentSnapshot{unread("done", "a", protocol.AttentionFinished, time.Minute), running("run", "b")}, mood: PetDone, target: "a/done", until: true},
		{name: "an old finish does not", spaces: []protocol.Workspace{{ID: "a"}, {ID: "b"}}, agents: []protocol.AgentSnapshot{unread("done", "a", protocol.AttentionFinished, petFresh), running("run", "b")}, mood: PetWorking, target: "b/run"},
		{name: "an old error in the workspace that works on does not either", spaces: []protocol.Workspace{{ID: "a"}}, agents: []protocol.AgentSnapshot{unread("bad", "a", protocol.AttentionError, time.Hour), running("run", "a")}, mood: PetWorking, target: "a/run"},
		{name: "a fresh finish shows over an old error", spaces: []protocol.Workspace{{ID: "a"}, {ID: "b"}, {ID: "c"}}, agents: []protocol.AgentSnapshot{unread("bad", "a", protocol.AttentionError, time.Hour), unread("done", "b", protocol.AttentionFinished, time.Second), running("run", "c")}, mood: PetDone, target: "b/done", until: true},
		{name: "an old error stays while nothing runs", spaces: []protocol.Workspace{{ID: "a"}}, agents: []protocol.AgentSnapshot{unread("bad", "a", protocol.AttentionError, time.Hour)}, mood: PetFailed, target: "a/bad"},
		{name: "a usage limit failed the turn", spaces: []protocol.Workspace{{ID: "a"}}, agents: []protocol.AgentSnapshot{limited}, mood: PetFailed, target: "a/limited"},
		{name: "snoozed and archived ask nothing", spaces: []protocol.Workspace{{ID: "a"}, {ID: "b", SnoozedUntil: &later}}, agents: []protocol.AgentSnapshot{archived, asking("ask", "b")}, mood: PetIdle, target: "a/"},
		{name: "a remote host's agent", spaces: []protocol.Workspace{{ID: "a"}}, agents: []protocol.AgentSnapshot{running("run", "a")}, remote: []RemoteHost{{ID: "studio", Workspaces: []protocol.Workspace{{ID: "a"}}, Agents: []protocol.AgentSnapshot{asking("ask", "a")}}}, mood: PetWaiting, target: "a/ask", host: "studio"},
	} {
		t.Run(c.name, func(t *testing.T) {
			busy := petAgents(c.spaces, c.agents, c.remote, now)
			got := petStatus(RankAllWorkspaces(true, c.spaces, c.agents, c.remote, now), busy, now)
			target := ""
			if got.Target.WorkspaceID != "" {
				target = got.Target.WorkspaceID + "/" + got.Target.AgentID
			}
			if got.Mood != c.mood || target != c.target || got.Target.HostID != c.host || got.Until.IsZero() == c.until {
				t.Errorf("got mood %d, target %q on %q, until %v; want %d, %q on %q, ends by itself %v", got.Mood, target, got.Target.HostID, got.Until, c.mood, c.target, c.host, c.until)
			}
		})
	}

	busy := petAgents([]protocol.Workspace{{ID: "a", Title: "Space"}, {ID: "b"}}, []protocol.AgentSnapshot{running("run", "a"), child, running("boss", "a"), asking("ask", "b"), unread("done", "b", protocol.AttentionFinished, time.Second)}, nil, now)
	var ids []string
	for _, a := range busy {
		ids = append(ids, a.AgentID)
	}
	if want := []string{"boss", "ask", "run"}; len(ids) != 3 || ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] {
		t.Errorf("busy agents %v, want %v", ids, want)
	}
}
