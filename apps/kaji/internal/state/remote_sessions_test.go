package state

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// crossHostFixture is the active host with a waiting question and a running session, and two remote hosts: studio, whose permission waits longest, and build, offline, whose workspace shares an ID with one of studio's.
func crossHostFixture(now time.Time) (local []protocol.Workspace, localSessions []protocol.SessionSnapshot, remote []RemoteHost) {
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	local = []protocol.Workspace{{ID: "ask"}, {ID: "run"}}
	localSessions = []protocol.SessionSnapshot{
		{ID: "a-ask", WorkspaceID: "ask", Status: protocol.SessionStatusRunning, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q", SessionID: "a-ask", Kind: "question"}}, AttentionRequired: true, AttentionTimestamp: new(at(-5)), UpdatedAt: at(-5)},
		{ID: "a-run", WorkspaceID: "run", Status: protocol.SessionStatusRunning, UpdatedAt: at(-1)},
	}
	remote = []RemoteHost{
		{ID: "studio", Name: "studio", Hub: true, Status: RemoteOnline, Workspaces: []protocol.Workspace{{ID: "deploy"}, {ID: "shared"}}, Sessions: []protocol.SessionSnapshot{
			{ID: "s-perm", WorkspaceID: "deploy", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p", SessionID: "s-perm", Command: "go test ./..."}}, AttentionRequired: true, AttentionTimestamp: new(at(-9)), UpdatedAt: at(-9)},
			{ID: "s-done", WorkspaceID: "shared", Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, AttentionTimestamp: new(at(-2)), UpdatedAt: at(-2)},
		}},
		{ID: "build", Name: "build", Status: RemoteOffline, Workspaces: []protocol.Workspace{{ID: "shared"}}, Sessions: []protocol.SessionSnapshot{
			{ID: "b-fail", WorkspaceID: "shared", Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError, UpdatedAt: at(-3)},
		}},
	}
	return local, localSessions, remote
}

func rankedKeys(ranked []RankedWorkspace) []string {
	var out []string
	for _, r := range ranked {
		key := r.Workspace.ID
		if r.HostID != "" {
			key = RemoteHostKey(r.HostID, key)
		}
		out = append(out, key)
	}
	return out
}

func TestRankAllWorkspacesMergesHosts(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	local, sessions, remote := crossHostFixture(now)
	got := rankedKeys(RankAllWorkspaces(true, local, sessions, remote, now))
	want := []string{"studio:deploy", "ask", "build:shared", "studio:shared", "run"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("one ranking across hosts, a remote permission before a local question and each workspace against its own host's sessions: got %v, want %v", got, want)
	}
	if got := rankedKeys(RankAllWorkspaces(false, local, sessions, remote[:1], now)); !reflect.DeepEqual(got, []string{"studio:deploy", "studio:shared"}) {
		t.Fatalf("a ranking without the active host keeps only the remote host's: %v", got)
	}
	if got := RankAllWorkspaces(true, local, sessions, nil, now); !reflect.DeepEqual(got, RankWorkspaces(local, sessions, now)) {
		t.Fatalf("without remote hosts the ranking is the active host's: %+v", got)
	}
}

func TestScopeHosts(t *testing.T) {
	remote := []RemoteHost{{ID: "studio"}, {ID: "build"}}
	for _, c := range []struct {
		filter    string
		wantLocal bool
		wantHosts []string
	}{
		{"", true, []string{"studio", "build"}},
		{"local", true, nil},
		{"build", false, []string{"build"}},
		{"gone", true, []string{"studio", "build"}},
	} {
		local, hosts := ScopeHosts(c.filter, "local", remote)
		var ids []string
		for _, h := range hosts {
			ids = append(ids, h.ID)
		}
		if local != c.wantLocal || !reflect.DeepEqual(ids, c.wantHosts) {
			t.Errorf("filter %q: local %v hosts %v, want %v %v", c.filter, local, ids, c.wantLocal, c.wantHosts)
		}
	}
}

func TestHomeViewRemoteRows(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	local, sessions, remote := crossHostFixture(now)
	ranking := RankAllWorkspaces(true, local, sessions, remote, now)
	byID := map[string]RemoteHost{}
	for _, h := range remote {
		byID[h.ID] = h
	}
	view := HomeView(HomeSections(ranking), ranking, sessions, byID, nil)
	rows := map[string]HomeRow{}
	for _, sec := range view {
		for _, r := range sec.Rows {
			rows[r.Key] = r
		}
	}
	deploy := rows["studio:deploy"]
	if deploy.HostID != "studio" || deploy.Workspace.ID != "deploy" || !deploy.HasCard || deploy.Card.Permission.ID != "p" || deploy.Offline || !deploy.Answers() {
		t.Fatalf("a remote row carries its host, its own workspace ID and its host's card: %+v", deploy)
	}
	failed := rows["build:shared"]
	if failed.HostID != "build" || !failed.Offline || failed.Answers() || failed.Kind != AttentionFailed {
		t.Fatalf("an offline host's row is marked and answers nothing: %+v", failed)
	}
	if r := rows["ask"]; r.HostID != "" || !r.HasCard || r.Card.Question.ID != "q" {
		t.Fatalf("the active host's row stays its own: %+v", r)
	}
	if _, ok := rows["studio:shared"]; !ok {
		t.Fatalf("two hosts' workspaces of the same ID both show: %v", rows)
	}
	if deploy.RepliesTo() != true || rows["studio:shared"].RepliesTo() {
		t.Fatal("a remote row takes a reply only to deny its permission")
	}
}

func TestHomeViewShowMore(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	var workspaces []protocol.Workspace
	var sessions []protocol.SessionSnapshot
	for i := range HomeSectionRows + 7 {
		id := "ws-" + string(rune('A'+i/26)) + string(rune('a'+i%26))
		workspaces = append(workspaces, protocol.Workspace{ID: id})
		sessions = append(sessions, protocol.SessionSnapshot{ID: "a-" + id, WorkspaceID: id, Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, UpdatedAt: now})
	}
	ranking := RankWorkspaces(workspaces, sessions, now)
	sections := HomeSections(ranking)
	ready := func(view []HomeSectionView) HomeSectionView {
		for _, v := range view {
			if v.Key == HomeReady {
				return v
			}
		}
		t.Fatal("no Ready section")
		return HomeSectionView{}
	}
	v := ready(HomeView(sections, ranking, sessions, nil, nil))
	if len(v.Rows) != HomeSectionRows || v.More != 7 || v.Count != HomeSectionRows+7 {
		t.Fatalf("a section shows its first %d rows and counts the rest: %d rows, %d more, %d in all", HomeSectionRows, len(v.Rows), v.More, v.Count)
	}
	v = ready(HomeView(sections, ranking, sessions, nil, []string{HomeMoreKey(HomeReady)}))
	if len(v.Rows) != HomeSectionRows+7 || v.More != 0 {
		t.Fatalf("Show more shows them all: %d rows, %d more", len(v.Rows), v.More)
	}
}

func TestSyncHubHostsDegradesOneHost(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	cur := map[string]RemoteHost{
		"studio": {ID: "studio", Name: "studio", ServerID: "srv-studio", Hub: true, Status: RemoteOnline, Fetched: now, Sessions: []protocol.SessionSnapshot{{ID: "s-1"}}},
		"build":  {ID: "build", Name: "build", ServerID: "srv-build", Hub: true, Status: RemoteOnline, Fetched: now},
		"laptop": {ID: "laptop", Name: "Laptop", ServerID: "srv-laptop", Status: RemoteOnline},
	}
	hubs := []protocol.ConnectedHost{
		{ID: "studio", Name: "studio", ServerID: "srv-studio", Status: "offline"},
		{ID: "build", Name: "build box", ServerID: "srv-build", Status: "online"},
		{ID: "fresh", Name: "fresh", ServerID: "srv-fresh", Status: "online"},
		{ID: "off", Name: "off", ServerID: "srv-off", Status: "online", Disabled: true},
		{ID: "me", Name: "me", ServerID: "srv-me", Status: "online"},
	}
	next, due := syncHubHosts(cur, hubs, "srv-me")
	if s := next["studio"]; s.Status != RemoteOffline || len(s.Sessions) != 1 {
		t.Fatalf("a host whose link went down turns offline and keeps its last lists: %+v", s)
	}
	if b := next["build"]; b.Status != RemoteOnline || b.Name != "build box" {
		t.Fatalf("the other hosts stay as they were, renamed as the daemon names them: %+v", b)
	}
	if _, ok := next["laptop"]; !ok {
		t.Fatal("a saved host's own entry stays")
	}
	if _, ok := next["off"]; ok {
		t.Fatal("a disabled link is left out")
	}
	if _, ok := next["me"]; ok {
		t.Fatal("the active daemon itself is left out")
	}
	if !reflect.DeepEqual(due, []string{"fresh"}) {
		t.Fatalf("only the host never listed is due: %v", due)
	}

	// Once studio's link is back it is listed again at once.
	_, due = syncHubHosts(next, []protocol.ConnectedHost{{ID: "studio", Name: "studio", ServerID: "srv-studio", Status: "online"}}, "srv-me")
	if !reflect.DeepEqual(due, []string{"studio"}) {
		t.Fatalf("a host back online is due: %v", due)
	}
}

func TestRemoteHostStatus(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		online, failed bool
		age            time.Duration
		want           RemoteHostStatus
	}{
		{true, false, time.Second, RemoteOnline},
		{true, false, remoteSessionsStaleAfter + time.Second, RemoteStale},
		{true, true, time.Second, RemoteOffline},
		{false, false, time.Second, RemoteOffline},
	} {
		if got := remoteHostStatus(c.online, c.failed, now.Add(-c.age), now); got != c.want {
			t.Errorf("online %v failed %v age %v: %v, want %v", c.online, c.failed, c.age, got, c.want)
		}
	}
}

func TestVisibleRemoteHostsPrefersSessions(t *testing.T) {
	hosts := map[string]RemoteHost{
		"hub-studio": {ID: "hub-studio", Name: "studio", ServerID: "srv-studio", Hub: true},
		"studio":     {ID: "studio", Name: "Studio", ServerID: "srv-studio"},
		"hub-build":  {ID: "hub-build", Name: "build", ServerID: "srv-build", Hub: true},
		"self":       {ID: "self", Name: "Local", ServerID: "srv-me"},
	}
	var ids []string
	for _, h := range visibleRemoteHosts(hosts, "srv-me") {
		ids = append(ids, h.ID)
	}
	if !reflect.DeepEqual(ids, []string{"hub-build", "studio"}) {
		t.Fatalf("a host reached both ways shows once, through the app's session, and the active daemon not at all: %v", ids)
	}
	studio := hosts["studio"]
	studio.Status = RemoteOffline
	hosts["studio"] = studio
	if shown := visibleRemoteHosts(hosts, "srv-me"); len(shown) != 2 || shown[1].ID != "hub-studio" {
		t.Fatalf("a host only the link reaches shows through it: %+v", shown)
	}
	link := hosts["hub-studio"]
	link.Status = RemoteOffline
	hosts["hub-studio"] = link
	if shown := visibleRemoteHosts(hosts, "srv-me"); len(shown) != 2 || shown[1].ID != "studio" {
		t.Fatalf("a host that is out of reach shows once: %+v", shown)
	}
}

func TestRouteHost(t *testing.T) {
	local := []protocol.SessionSnapshot{{ID: "a-local"}}
	remote := []RemoteHost{{ID: "studio", Sessions: []protocol.SessionSnapshot{{ID: "a-studio"}}}, {ID: "build", Sessions: []protocol.SessionSnapshot{{ID: "a-build"}, {ID: "a-local"}}}}
	for _, c := range []struct {
		session, host string
		remote        bool
	}{
		{"a-local", "", false},
		{"a-studio", "studio", true},
		{"a-build", "build", true},
		{"a-gone", "", false},
	} {
		host, isRemote := routeHost(c.session, local, remote)
		if host != c.host || isRemote != c.remote {
			t.Errorf("session %s goes to %q (remote %v), want %q (%v)", c.session, host, isRemote, c.host, c.remote)
		}
	}
}

func TestResolvePermissionRoutesRemoteSession(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.RemoteSessions.Set(map[string]RemoteHost{
		"studio": {ID: "studio", Name: "studio", Hub: true, Status: RemoteOnline, Sessions: []protocol.SessionSnapshot{
			{ID: "s-perm", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p-1"}, {ID: "p-2"}}},
		}},
	})
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a-local", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p-1"}}}})
	s.ResolvePermission("s-perm", "p-1", protocol.PermissionAllowOnce)
	if got := s.RemoteSessions.GetUntracked()["studio"].Sessions[0].PendingPermissions; len(got) != 1 || got[0].ID != "p-2" {
		t.Fatalf("the remote session's answered permission clears at once: %+v", got)
	}
	if got := s.Sessions.GetUntracked()[0].PendingPermissions; len(got) != 1 {
		t.Fatalf("the active host's sessions are left alone: %+v", got)
	}
}
