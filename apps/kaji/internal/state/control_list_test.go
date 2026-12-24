package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var controlNow = time.Date(2026, 12, 23, 9, 41, 0, 0, time.UTC)

func minutesAgo(n int) time.Time { return controlNow.Add(-time.Duration(n) * time.Minute) }

func controlAgent(id, ws string, minutes int, change ...func(*protocol.AgentSnapshot)) protocol.AgentSnapshot {
	a := protocol.AgentSnapshot{ID: id, WorkspaceID: ws, Status: protocol.AgentStatusIdle, UpdatedAt: minutesAgo(minutes)}
	for _, c := range change {
		c(&a)
	}
	return a
}

func asksAgo(id string, minutes int) func(*protocol.AgentSnapshot) {
	return func(a *protocol.AgentSnapshot) {
		a.PendingPermissions = append(a.PendingPermissions, protocol.AgentPermissionRequest{ID: id, AgentID: a.ID, Command: "go test ./...", CreatedAt: minutesAgo(minutes)})
	}
}

func unread(reason string, minutes int) func(*protocol.AgentSnapshot) {
	return func(a *protocol.AgentSnapshot) {
		at := minutesAgo(minutes)
		a.AttentionRequired, a.AttentionReason, a.AttentionTimestamp = true, reason, &at
		if reason == protocol.AttentionError {
			a.Status = protocol.AgentStatusError
		}
	}
}

func working(a *protocol.AgentSnapshot) {
	a.Status, a.ActiveTurnID = protocol.AgentStatusRunning, "turn-"+a.ID
}

func childOf(parent string) func(*protocol.AgentSnapshot) {
	return func(a *protocol.AgentSnapshot) { a.ParentAgentID = parent }
}

func controlSpaces(ids ...string) []protocol.Workspace {
	var out []protocol.Workspace
	for _, id := range ids {
		out = append(out, protocol.Workspace{ID: id, Title: id})
	}
	return out
}

func buildControl(in ControlInput) []ControlRow {
	if in.Clock == nil {
		in.Clock = NewTurnClock()
	}
	in.Origin, in.Now = "local", controlNow
	return BuildControlList(in)
}

func controlKeys(rows []ControlRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Key)
	}
	return out
}

func wantKeys(t *testing.T, what string, got []ControlRow, want ...string) {
	t.Helper()
	if keys := controlKeys(got); !slices.Equal(keys, want) {
		t.Fatalf("%s = %v, want %v", what, keys, want)
	}
}

func TestControlClassifies(t *testing.T) {
	limit := func(a *protocol.AgentSnapshot) {
		reset := controlNow.Add(time.Hour)
		a.Status, a.UsageLimit = protocol.AgentStatusError, &protocol.AgentUsageLimit{RunID: "r", AutoResume: true, ResetAt: &reset}
	}
	for _, tt := range []struct {
		name   string
		agent  protocol.AgentSnapshot
		kind   AttentionKind
		filter ControlFilter
	}{
		{"asks for a permission", controlAgent("a", "w", 5, working, asksAgo("p", 5)), AttentionPermission, ControlWaiting},
		{"asks before its request has arrived", controlAgent("a", "w", 5, unread(protocol.AttentionPermission, 5)), AttentionPermission, ControlWaiting},
		{"works", controlAgent("a", "w", 5, working), AttentionWorking, ControlRunning},
		{"finished, unread", controlAgent("a", "w", 5, unread(protocol.AttentionFinished, 5)), AttentionReady, ControlNew},
		{"failed, unread", controlAgent("a", "w", 5, unread(protocol.AttentionError, 5)), AttentionFailed, ControlFailed},
		{"failed, read", controlAgent("a", "w", 5, func(a *protocol.AgentSnapshot) { a.Status = protocol.AgentStatusError }), AttentionIdle, ControlAll},
		{"stopped by a usage limit", controlAgent("a", "w", 5, limit), AttentionUsageLimited, ControlFailed},
		{"read", controlAgent("a", "w", 5), AttentionIdle, ControlAll},
	} {
		rows := buildControl(ControlInput{Workspaces: controlSpaces("w"), Agents: []protocol.AgentSnapshot{tt.agent}})
		if len(rows) != 1 || rows[0].Kind != tt.kind {
			t.Fatalf("%s: rows = %+v, want one of kind %v", tt.name, rows, tt.kind)
		}
		for _, f := range ControlFilters {
			if want := f == ControlAll || f == tt.filter; rows[0].In(f) != want {
				t.Fatalf("%s: under filter %q = %v, want %v", tt.name, f, !want, want)
			}
		}
	}
}

func TestControlRowsAreWorkspaces(t *testing.T) {
	rows := buildControl(ControlInput{
		Workspaces: append(controlSpaces("w1", "w2", "child", "empty"), protocol.Workspace{ID: "old", Archived: true}),
		Agents: []protocol.AgentSnapshot{
			controlAgent("lead", "w1", 9),
			controlAgent("sub", "w1", 1, childOf("lead"), working, asksAgo("p1", 2)),
			controlAgent("far", "child", 1, childOf("sub"), asksAgo("p2", 4)),
			controlAgent("side", "w1", 1, childOf("lead"), func(a *protocol.AgentSnapshot) { a.SideChatOf = "lead" }),
			controlAgent("other", "w2", 3),
			controlAgent("second", "w2", 2, working),
			controlAgent("gone", "w2", 1, asksAgo("p3", 1), func(a *protocol.AgentSnapshot) { a.Archived = true }),
			controlAgent("archived", "old", 1, asksAgo("p4", 1)),
		},
	})
	// An empty workspace has no conversation, and one whose agents all answer to another's is part of that one.
	wantKeys(t, "rows", rows, "workspace:w1", "workspace:w2")
	if r := rows[0]; r.Agent.ID != "lead" || len(r.Requests) != 2 || r.Requests[0].Card.Permission.ID != "p2" || !slices.Equal(r.workspaces, []string{"w1", "child"}) {
		t.Fatalf("the parent should ask for its sub-agents, the oldest first: agent %s, workspaces %v, requests %+v", r.Agent.ID, r.workspaces, r.Requests)
	}
	if r := rows[1]; r.Kind != AttentionWorking || r.Agent.ID != "second" {
		t.Fatalf("the agent that works should carry the row, got %v %s", r.Kind, r.Agent.ID)
	}
}

func controlMission(id, ws, phase string, status protocol.BotItemStatus, minutes int, change ...func(*protocol.BotItem)) protocol.BotItem {
	it := protocol.BotItem{ID: id, BotID: "ken", WorkspaceID: ws, Title: "order " + id, Status: status, CreatedAt: minutesAgo(minutes + 60), UpdatedAt: minutesAgo(minutes), Studio: &protocol.StudioMission{Phase: phase, Lead: "Ken", Room: "engineering"}}
	for _, c := range change {
		c(&it)
	}
	return it
}

func TestControlMissionAbsorbsItsWork(t *testing.T) {
	in := ControlInput{
		Workspaces: append(controlSpaces("main", "task", "seat"), protocol.Workspace{ID: "under", ParentWorkspaceID: "main"}),
		Agents: []protocol.AgentSnapshot{
			controlAgent("lead", "main", 20),
			controlAgent("tester", "task", 6, unread(protocol.AttentionFinished, 6)),
			controlAgent("hire", "seat", 5, working, asksAgo("p1", 5)),
			controlAgent("helper", "under", 4, working),
		},
		Missions: []protocol.BotItem{controlMission("m1", "main", "building", protocol.BotItemInProgress, 12, func(it *protocol.BotItem) {
			it.AgentID, it.Studio.ActiveID = "lead", "lead"
			it.Studio.Hires = []protocol.StudioHire{{AgentID: "hire"}}
			it.Studio.Tasks = []protocol.StudioTask{{WorkspaceID: "task", AgentID: "tester"}}
		})},
		Staff: []protocol.StudioEmployee{{ID: "ken", Name: "Ken", Look: 3}},
	}
	rows := buildControl(in)
	wantKeys(t, "rows", rows, "mission:m1")
	r := rows[0]
	if r.Kind != AttentionPermission || len(r.Requests) != 1 || r.Requests[0].Card.Agent.ID != "hire" || r.Staff.Look != 3 {
		t.Fatalf("the mission should ask for its seats as its lead: %+v", r)
	}

	// Without the request the mission says how it goes, not the seat that finished its part.
	in.Agents[2].PendingPermissions = nil
	if r := buildControl(in)[0]; r.Kind != AttentionWorking || r.Agent.ID != "lead" {
		t.Fatalf("kind %v of %s, want the lead at work", r.Kind, r.Agent.ID)
	}
	for _, tt := range []struct {
		phase  string
		status protocol.BotItemStatus
		kind   AttentionKind
		asks   int
	}{
		{"review", protocol.BotItemNeedsYou, AttentionPermission, 1},
		{"planning", protocol.BotItemNeedsYou, AttentionPermission, 0},
		{"stopped", protocol.BotItemNeedsYou, AttentionFailed, 0},
		{"queued", protocol.BotItemPlanned, AttentionIdle, 0},
	} {
		in.Missions[0].Studio.Phase, in.Missions[0].Status = tt.phase, tt.status
		r := buildControl(in)[0]
		if r.Kind != tt.kind || len(r.Requests) != tt.asks {
			t.Fatalf("%s: kind %v with %d requests, want %v with %d", tt.phase, r.Kind, len(r.Requests), tt.kind, tt.asks)
		}
		if tt.asks == 1 && r.Requests[0].Kind != ControlAccept {
			t.Fatalf("%s: request %+v", tt.phase, r.Requests[0])
		}
	}
}

func TestControlMissionsThatShareAWorkspace(t *testing.T) {
	in := ControlInput{
		Workspaces: controlSpaces("w"),
		Agents:     []protocol.AgentSnapshot{controlAgent("a", "w", 12)},
		Missions: []protocol.BotItem{
			controlMission("done", "w", "review", protocol.BotItemClosed, 300),
			controlMission("failed", "w", "stopped", protocol.BotItemNeedsYou, 200),
			controlMission("again", "w", "building", protocol.BotItemInProgress, 10, func(it *protocol.BotItem) { it.Studio.Previous = "failed" }),
			controlMission("dropped", "", "cancelled", protocol.BotItemClosed, 5),
			controlMission("queued", "", "queued", protocol.BotItemPlanned, 3),
		},
	}
	// The retry stands for the attempt it replaces, and work that goes on for what was accepted before it.
	wantKeys(t, "rows", buildControl(in), "mission:queued", "mission:again")

	in.Missions = in.Missions[:1]
	rows := buildControl(in)
	wantKeys(t, "after its last order the conversation keeps its person", rows, "mission:done")
	if r := rows[0]; r.Kind != AttentionIdle || r.Staff.Name != "Ken" || r.Staff.Look != protocol.DefaultStudioLeadLook("engineering", "Ken") {
		t.Fatalf("row = %+v", r)
	}
	// What was unread when the order was accepted went with it. What its agent does later counts.
	at := minutesAgo(400)
	in.Agents[0].AttentionRequired, in.Agents[0].AttentionReason, in.Agents[0].AttentionTimestamp, in.Agents[0].UpdatedAt = true, protocol.AttentionFinished, &at, at
	if r := buildControl(in)[0]; r.Kind != AttentionIdle {
		t.Fatalf("kind = %v, want idle", r.Kind)
	}
	at = minutesAgo(1)
	if r := buildControl(in)[0]; r.Kind != AttentionReady {
		t.Fatalf("kind = %v, want a new result", r.Kind)
	}
	in.Completed = map[string]bool{"w": true}
	wantKeys(t, "rows after Done", buildControl(in))
}

func TestControlBotAbsorbsItsHomeAgent(t *testing.T) {
	rows := buildControl(ControlInput{
		Workspaces: controlSpaces("home", "worktree"),
		Agents: []protocol.AgentSnapshot{
			controlAgent("bot-agent", "home", 5, unread(protocol.AttentionFinished, 5)),
			controlAgent("worker", "worktree", 2, childOf("bot-agent"), working),
		},
		Bots:  []protocol.Bot{{ID: "b1", Name: "Luna", HomeAgentID: "bot-agent"}, {ID: "b2", HomeAgentID: "never-started"}},
		Staff: []protocol.StudioEmployee{{ID: "b1", Name: "Luna", Look: 2}},
	})
	wantKeys(t, "rows", rows, "bot:b1")
	if r := rows[0]; r.Bot.Name != "Luna" || r.Staff.Look != 2 || r.Kind != AttentionReady {
		t.Fatalf("row = %+v", r)
	}
}

func TestControlSnoozeAndDone(t *testing.T) {
	later, past := controlNow.Add(time.Hour), minutesAgo(1)
	spaces := controlSpaces("snoozed", "woken", "done", "pinned")
	spaces[0].SnoozedUntil, spaces[1].SnoozedUntil, spaces[3].Pinned = &later, &past, true
	rows := buildControl(ControlInput{
		Workspaces: spaces, Completed: map[string]bool{"done": true},
		Agents: []protocol.AgentSnapshot{
			controlAgent("a", "snoozed", 1, asksAgo("p1", 1)),
			controlAgent("b", "woken", 2, asksAgo("p2", 2)),
			controlAgent("c", "done", 3),
			controlAgent("d", "pinned", 90),
		},
	})
	wantKeys(t, "rows", rows, "workspace:snoozed", "workspace:woken", "workspace:pinned")
	counts := CountControl(rows)
	if counts[ControlAll] != 2 || counts[ControlWaiting] != 1 || counts[ControlSnoozed] != 1 {
		t.Fatalf("counts = %v", counts)
	}
	// Its request stays, for the conversation, and has no card in the deck.
	if deck := ControlDeck(rows); len(deck) != 1 || deck[0].Card.Permission.ID != "p2" || len(rows[0].Requests) != 1 {
		t.Fatalf("deck = %+v with a snoozed row that asks %+v", deck, rows[0].Requests)
	}
	deck := ControlDeck(rows)
	if len(deck) != 1 || deck[0].Row != "workspace:woken" {
		t.Fatalf("a snoozed row asks nothing: %+v", deck)
	}
	wantKeys(t, "snoozed", ControlThreads(rows, ControlSnoozed, deck), "workspace:snoozed")
}

func TestControlHosts(t *testing.T) {
	remote := func(id string, status RemoteHostStatus, minutes int) RemoteHost {
		return RemoteHost{ID: id, ServerID: "srv-" + id, Status: status, Workspaces: controlSpaces("w"), Agents: []protocol.AgentSnapshot{controlAgent("a", "w", minutes, asksAgo("p", minutes))}}
	}
	rows := buildControl(ControlInput{
		Workspaces: controlSpaces("w"), Agents: []protocol.AgentSnapshot{controlAgent("a", "w", 3, asksAgo("p", 3))},
		Remote:    []RemoteHost{remote("online", RemoteOnline, 8), remote("away", RemoteOffline, 9)},
		Missions:  []protocol.BotItem{controlMission("m", "w", "building", protocol.BotItemInProgress, 1)},
		Completed: map[string]bool{"w": true},
	})
	// Two hosts can list the same IDs, and the active host's orders and marks say nothing about another's.
	wantKeys(t, "rows", rows, "mission:m", "workspace:online:w", "workspace:away:w")
	deck := ControlDeck(rows)
	if len(deck) != 2 || deck[0].Card.HostID != "online" || deck[0].Card.ServerID != "srv-online" || deck[0].Card.Origin != "local" || deck[0].Key == deck[1].Key {
		t.Fatalf("deck = %+v, want the online host's and then the active one's", deck)
	}
	if n := CountControl(rows)[ControlWaiting]; n != 3 {
		t.Fatalf("waiting = %d, want what a lost host asked to count too", n)
	}
	wantKeys(t, "rows below the deck", ControlThreads(rows, ControlAll, deck), "workspace:away:w")
}

func TestControlDeckAndThreads(t *testing.T) {
	spaces := controlSpaces("two", "one", "look", "run", "pin")
	spaces[4].Pinned = true
	rows := buildControl(ControlInput{Workspaces: spaces, Agents: []protocol.AgentSnapshot{
		controlAgent("a", "two", 1, asksAgo("a-new", 2), asksAgo("a-old", 30)),
		controlAgent("b", "one", 1, asksAgo("b", 10)),
		controlAgent("c", "look", 1, unread(protocol.AttentionPermission, 40)),
		controlAgent("d", "run", 1, working),
		controlAgent("e", "pin", 500),
	}})
	deck := ControlDeck(rows)
	if len(deck) != 2 || deck[0].Card.Permission.ID != "a-old" || deck[1].Card.Permission.ID != "b" {
		t.Fatalf("deck = %+v, want one request a row, the oldest first", deck)
	}
	wantKeys(t, "below the deck", ControlThreads(rows, ControlAll, deck), "workspace:look", "workspace:pin", "workspace:run")
	// Without a deck, as when the host is away, what waits comes first, the longest waiting first.
	wantKeys(t, "without a deck", ControlThreads(rows, ControlAll, nil), "workspace:look", "workspace:one", "workspace:two", "workspace:pin", "workspace:run")
	if n := CountControl(rows)[ControlWaiting]; n != 3 {
		t.Fatalf("waiting = %d, want 3", n)
	}

	// An answered request keeps its card while its outcome shows, and the row's next one waits behind it.
	held := map[string]HeldAnswer{deck[0].Key: {Request: deck[0], Outcome: "Allowed once"}}
	rows[slices.IndexFunc(rows, func(r ControlRow) bool { return r.Key == "workspace:two" })].Requests = nil
	if got := holdDeck(ControlDeck(rows), held); len(got) != 2 || got[0].Key != deck[0].Key {
		t.Fatalf("held deck = %+v", got)
	}
}

func TestControlOrderFollowsTurnEvents(t *testing.T) {
	in := ControlInput{Workspaces: controlSpaces("a", "b", "c"), Clock: NewTurnClock(), Agents: []protocol.AgentSnapshot{
		controlAgent("a", "a", 10, working), controlAgent("b", "b", 20, working), controlAgent("c", "c", 30, unread(protocol.AttentionFinished, 30)),
	}}
	wantKeys(t, "at first", buildControl(in), "workspace:a", "workspace:b", "workspace:c")

	// Output moves the snapshot's time, not the row.
	in.Agents[1].UpdatedAt = minutesAgo(2)
	wantKeys(t, "while b writes", buildControl(in), "workspace:a", "workspace:b", "workspace:c")

	// Reading a result forgets when it came, and does not move the row either.
	in.Agents[2].AttentionRequired, in.Agents[2].AttentionTimestamp, in.Agents[2].UpdatedAt = false, nil, minutesAgo(1)
	rows := buildControl(in)
	wantKeys(t, "after reading c", rows, "workspace:a", "workspace:b", "workspace:c")
	if !rows[2].At.Equal(minutesAgo(30)) {
		t.Fatalf("c's time = %v, want when it finished", rows[2].At)
	}

	// Asking, finishing and the user's own message do.
	asksAgo("p", 1)(&in.Agents[1])
	wantKeys(t, "after b asks", buildControl(in), "workspace:b", "workspace:a", "workspace:c")
	in.Agents[2].LastUserText, in.Agents[2].UpdatedAt = "and the tests", controlNow
	wantKeys(t, "after the user writes to c", buildControl(in), "workspace:c", "workspace:b", "workspace:a")
	// Answering is not an event.
	in.Agents[1].PendingPermissions, in.Agents[1].UpdatedAt = nil, controlNow.Add(time.Minute)
	wantKeys(t, "after b is answered", buildControl(in), "workspace:c", "workspace:b", "workspace:a")

	held := HoldControl(buildControl(in), []ControlRow{{Key: "workspace:new"}, {Key: "workspace:a"}, {Key: "workspace:c"}})
	wantKeys(t, "held", held, "workspace:c", "workspace:a", "workspace:new")
}

func TestControlAnswerIsHeldAndOffersTheNext(t *testing.T) {
	clock := core.NewManualClock(controlNow)
	cx := core.NewRoot(core.RootOptions{Post: func(fn func()) { fn() }, Clock: clock})
	s := &AppState{Scope: cx}
	s.CompactLayout = core.NewSignal(cx, true)
	s.ActiveHostID, s.SelectedWorkspaceID, s.ConnStatus = core.NewSignal(cx, "local"), core.NewSignal(cx, "one"), core.NewSignal(cx, "connected")
	s.Workspaces = core.NewSignalFunc(cx, controlSpaces("one", "two"), nil)
	first, second := controlAgent("a", "one", 5, asksAgo("p1", 5)), controlAgent("b", "two", 3, asksAgo("p2", 3))
	s.Agents = core.NewSignalFunc(cx, []protocol.AgentSnapshot{first, second}, nil)
	s.RemoteAgents = core.NewSignalFunc(cx, map[string]RemoteHost{}, nil)
	s.ServerInfo = core.NewSignalFunc(cx, protocol.ServerInfoPayload{}, nil)
	s.Bots = &BotsState{app: s, Bots: core.NewSignalFunc(cx, []protocol.Bot(nil), nil)}
	s.Shell = &ShellUIState{app: s, Studio: core.NewSignal[*StudioState](cx, nil), completions: core.NewPersisted(cx, "test.completed", map[string]string{}, core.PersistOptions{})}
	c := newControlState(cx, s)

	if c.Waiting() != 2 || c.WaitingElsewhere() != 1 {
		t.Fatalf("waiting %d, elsewhere %d", c.Waiting(), c.WaitingElsewhere())
	}
	// A snoozed conversation still answers what it was asked before.
	later := controlNow.Add(time.Hour)
	snoozed := controlSpaces("one", "two")
	snoozed[0].SnoozedUntil = &later
	s.Workspaces.Set(snoozed)
	if len(c.Requests()) != 1 || c.Waiting() != 1 || len(c.Deck.Get()) != 1 {
		t.Fatalf("snoozed: %d requests, %d waiting, %d cards, want one each", len(c.Requests()), c.Waiting(), len(c.Deck.Get()))
	}
	s.Workspaces.Set(controlSpaces("one", "two"))
	req := c.Deck.Get()[0]
	sent := 0
	answer := func() bool { sent++; return true }
	if !c.Answer(req, "Allowed once", answer) || c.Answer(req, "Denied", answer) || sent != 1 {
		t.Fatalf("a request takes one answer, sent %d", sent)
	}
	first.PendingPermissions = nil
	s.Agents.Set([]protocol.AgentSnapshot{first, second})
	if h, ok := c.Held(req.Key); !ok || h.Outcome != "Allowed once" || c.Deck.Get()[0].Key != req.Key || len(c.Requests()) != 1 {
		t.Fatal("the answered card should show its outcome although the host has taken the answer")
	}
	clock.Advance(AnswerHold - time.Millisecond)
	if _, ok := c.Held(req.Key); !ok {
		t.Fatal("the outcome went too early")
	}
	clock.Advance(time.Millisecond)
	if _, ok := c.Held(req.Key); ok || len(c.Deck.Get()) != 1 {
		t.Fatal("the outcome should have gone")
	}
	if next, ok := c.Next("workspace:one"); !ok || next.Key != "workspace:two" {
		t.Fatalf("next = %q, %v", next.Key, ok)
	}
	if _, ok := c.Next("workspace:two"); ok {
		t.Fatal("only the conversation that was answered offers the next")
	}
	clock.Advance(nextOffer)
	if _, ok := c.Next("workspace:one"); ok {
		t.Fatal("the offer should have ended")
	}

	// An answer the host never takes gives the card back.
	req = c.Deck.Get()[0]
	c.Answer(req, "Denied", answer)
	clock.Advance(answerWait + AnswerHold)
	if _, ok := c.Held(req.Key); ok {
		t.Fatal("the card should ask again")
	}
	// Nothing is sent while the host is away, and its requests are rows then.
	s.ConnStatus.Set("disconnected")
	if c.Answer(req, "Denied", answer) || len(c.Deck.Get()) != 0 {
		t.Fatal("a lost host takes no answer")
	}
	wantKeys(t, "rows while the host is away", c.Threads(), "workspace:two", "workspace:one")
}

func TestMissionOfAgent(t *testing.T) {
	now := time.Now()
	staff := []protocol.StudioEmployee{{ID: "lead", Name: "Nao"}, {ID: "eng", Name: "Mina"}, {ID: "qa", Name: "Rin"}}
	missions := []protocol.BotItem{
		{ID: "old", BotID: "lead", AgentID: "a-lead", UpdatedAt: now.Add(-time.Hour), Studio: &protocol.StudioMission{
			Hires: []protocol.StudioHire{{EmployeeID: "eng", AgentID: "a-eng"}, {EmployeeID: "gone", AgentID: "a-gone"}},
		}},
		{ID: "new", BotID: "boss", AgentID: "a-boss", UpdatedAt: now, Studio: &protocol.StudioMission{Lead: "Ken", Room: "product",
			Tasks: []protocol.StudioTask{{EmployeeID: "qa", AgentID: "a-qa"}, {EmployeeID: "lead", AgentID: "a-lead"}, {EmployeeID: "qa"}},
		}},
		{ID: "chore", AgentID: "a-chore", UpdatedAt: now},
	}
	for agent, want := range map[string][2]string{
		"a-eng": {"old", "Mina"}, "a-qa": {"new", "Rin"}, "a-lead": {"new", "Nao"}, "a-boss": {"new", "Ken"}, "a-gone": {}, "a-chore": {}, "a-none": {}, "": {},
	} {
		it, who, ok := MissionOfAgent(missions, agent, staff)
		if ok != (want[0] != "") || ok && (it.ID != want[0] || who.Name != want[1]) {
			t.Errorf("MissionOfAgent(%q) = %q %q %v, want %v", agent, it.ID, who.Name, ok, want)
		}
	}
}
