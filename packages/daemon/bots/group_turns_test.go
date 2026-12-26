//go:build !js

package bots

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// groupProvider answers each turn with what reply returns for its prompt and reports the prompt on started before that.
type groupProvider struct {
	started chan string
	reply   func(ctx context.Context, prompt string) string
}

func (p *groupProvider) ID() string { return "grouptest" }

func (p *groupProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "grouptest", Status: protocol.ProviderStatusReady, Enabled: true}
}

func (p *groupProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}

func (p *groupProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (p *groupProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.started <- req.Prompt
	if text := p.reply(ctx, req.Prompt); text != "" {
		sink.OnAssistantDelta(text)
	}
	return providers.TurnResult{}, ctx.Err()
}

type groupFixture struct {
	svc      *Service
	deps     Deps
	store    *store.Store
	sessions *session.Manager
	provider *groupProvider
	messages chan protocol.BotGroupMessage
	settled  chan session.TurnSettled
}

// newGroupFixture runs groups on a real session manager. The replies of the bots arrive on messages, and each turn end on settled.
func newGroupFixture(t *testing.T, reply func(ctx context.Context, prompt string) string) *groupFixture {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	f := &groupFixture{
		store:    st,
		provider: &groupProvider{started: make(chan string, 64), reply: reply},
		messages: make(chan protocol.BotGroupMessage, 64),
		settled:  make(chan session.TurnSettled, 64),
	}
	reg.Register(f.provider)
	if f.sessions, err = session.NewManager(st, reg); err != nil {
		t.Fatal(err)
	}
	f.deps = Deps{
		HomeDir:  t.TempDir(),
		Store:    st,
		Sessions: f.sessions,
		Config:   func() protocol.DaemonConfig { return protocol.DaemonConfig{DefaultProvider: "grouptest"} },
		OnGroupMessage: func(m protocol.BotGroupMessage) {
			if m.SenderType != "owner" {
				f.messages <- m
			}
		},
	}
	f.svc = NewService(f.deps)
	f.sessions.Subscribe("group-fixture", session.Listener{OnTurnSettled: func(ev session.TurnSettled) { f.settled <- ev }})
	return f
}

func (f *groupFixture) group(t *testing.T, names ...string) (protocol.BotGroup, []protocol.Bot) {
	t.Helper()
	var ids []string
	var bots []protocol.Bot
	for _, name := range names {
		b, err := f.svc.CreateBot(protocol.BotCreateRequest{Name: name, Provider: "grouptest"})
		if err != nil {
			t.Fatal(err)
		}
		bots, ids = append(bots, b), append(ids, b.ID)
	}
	g, err := f.svc.UpsertGroup(protocol.BotGroup{Name: "Desk", MemberBotIDs: ids, RoutingMode: protocol.BotGroupRoutingAll})
	if err != nil {
		t.Fatal(err)
	}
	return g, bots
}

func (f *groupFixture) send(t *testing.T, groupID, content string) protocol.BotGroupSendResponse {
	t.Helper()
	res, err := f.svc.SendGroupMessage(t.Context(), protocol.BotGroupSendRequest{GroupID: groupID, Content: content})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(20 * time.Second):
		t.Fatalf("no %s", what)
		panic("unreachable")
	}
}

// echoTrigger answers with the one of words that stands last in the prompt, which is the message the bot was woken for.
func echoTrigger(words ...string) func(context.Context, string) string {
	return func(_ context.Context, prompt string) string {
		best, at := "", -1
		for _, w := range words {
			if i := strings.LastIndex(prompt, w); i > at {
				best, at = w, i
			}
		}
		return "reply to " + best
	}
}

func TestGroupReplyOfASessionWithALongHistory(t *testing.T) {
	f := newGroupFixture(t, echoTrigger("first-question", "second-question"))
	g, _ := f.group(t, "Ann")
	sent := f.send(t, g.ID, "first-question")
	if m := receive(t, f.messages, "first reply"); m.Content != "reply to first-question" {
		t.Fatalf("first reply = %q", m.Content)
	}
	for range 250 {
		if _, err := f.store.AppendTimelineRow(sent.SessionIDs[0], 1, protocol.TimelineItem{Type: protocol.TimelineNotification, Text: "work"}); err != nil {
			t.Fatal(err)
		}
	}
	second := f.send(t, g.ID, "second-question")
	if m := receive(t, f.messages, "reply after a long history"); m.Content != "reply to second-question" || m.ReplyToID != second.Message.ID {
		t.Fatalf("second reply = %+v", m)
	}
}

func TestGroupTurnWithoutTextDoesNotRepeatTheLastReply(t *testing.T) {
	f := newGroupFixture(t, func(ctx context.Context, prompt string) string {
		word := strings.TrimPrefix(echoTrigger("first-question", "stay-quiet", "speak-again")(ctx, prompt), "reply to ")
		if word == "stay-quiet" {
			return ""
		}
		return "reply to " + word
	})
	g, _ := f.group(t, "Ann")
	f.send(t, g.ID, "first-question")
	receive(t, f.messages, "first reply")
	receive(t, f.settled, "first turn end")
	f.send(t, g.ID, "stay-quiet")
	receive(t, f.settled, "quiet turn end")
	f.send(t, g.ID, "speak-again")
	if m := receive(t, f.messages, "next message of the bot"); m.Content != "reply to speak-again" {
		t.Fatalf("the group got %q after a turn without text", m.Content)
	}
}

func TestGroupMessageDuringAReplyKeepsBothReplies(t *testing.T) {
	gate := make(chan struct{})
	f := newGroupFixture(t, func(ctx context.Context, prompt string) string {
		<-gate
		return echoTrigger("first-question", "second-question")(ctx, prompt)
	})
	g, _ := f.group(t, "Ann")
	first := f.send(t, g.ID, "first-question")
	receive(t, f.provider.started, "first turn")
	second := f.send(t, g.ID, "second-question")
	close(gate)
	got := map[string]string{}
	for range 2 {
		m := receive(t, f.messages, "reply")
		got[m.ReplyToID] = m.Content
	}
	if got[first.Message.ID] != "reply to first-question" || got[second.Message.ID] != "reply to second-question" {
		t.Fatalf("replies = %v, want one for %s and one for %s", got, first.Message.ID, second.Message.ID)
	}
}

func TestGroupReplyOutlivesTheService(t *testing.T) {
	gate := make(chan struct{})
	f := newGroupFixture(t, func(context.Context, string) string {
		<-gate
		return "done after the restart"
	})
	g, _ := f.group(t, "Ann")
	sent := f.send(t, g.ID, "long-job")
	receive(t, f.provider.started, "turn")
	// The daemon that asked is gone; its successor hears the end of the turn.
	f.svc.unsubSessions()
	NewService(f.deps)
	close(gate)
	if m := receive(t, f.messages, "reply of a turn from before the restart"); m.Content != "done after the restart" || m.ReplyToID != sent.Message.ID || m.Hop != 1 {
		t.Fatalf("reply = %+v", m)
	}
}

func TestWakingAGroupKeepsEditsMadeMeanwhile(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	g, bots := f.group(t, "Ann")
	var once sync.Once
	f.sessions.Subscribe("edit", session.Listener{OnSessionUpdate: func(a protocol.SessionSnapshot) {
		if a.Labels["kaji.bot_role"] == "group" {
			once.Do(func() {
				edited := g
				edited.Name = "Renamed"
				if _, err := f.svc.UpsertGroup(edited); err != nil {
					t.Error(err)
				}
			})
		}
	}})
	sent := f.send(t, g.ID, "hello")
	got, _, err := f.store.GetBotGroup(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Renamed" || got.MemberSessions[bots[0].ID] != sent.SessionIDs[0] {
		t.Fatalf("group after a rename during the wake = %q with sessions %v, want Renamed with %v", got.Name, got.MemberSessions, sent.SessionIDs)
	}
}

func TestWakingADeletedGroupDoesNotBringItBack(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	g, _ := f.group(t, "Ann")
	var once sync.Once
	var sessionID string
	f.sessions.Subscribe("delete", session.Listener{OnSessionUpdate: func(a protocol.SessionSnapshot) {
		if a.Labels["kaji.bot_role"] == "group" {
			once.Do(func() {
				sessionID = a.ID
				if err := f.svc.DeleteGroup(g.ID); err != nil {
					t.Error(err)
				}
			})
		}
	}})
	// Whether the message is reported as sent is not the point: the group must stay deleted.
	_, _ = f.svc.SendGroupMessage(t.Context(), protocol.BotGroupSendRequest{GroupID: g.ID, Content: "hello"})
	if _, ok, err := f.store.GetBotGroup(g.ID); ok || err != nil {
		t.Fatalf("the deleted group is back: %v, err=%v", ok, err)
	}
	if snap, ok := f.sessions.Get(sessionID); !ok || !snap.Archived {
		t.Fatalf("the session of a deleted group stays open: %+v", snap)
	}
}

func TestConcurrentGroupMessagesKeepEverySession(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	names := []string{"Ann", "Bob", "Cid", "Dee", "Eve", "Fay", "Gus", "Hal"}
	g, _ := f.group(t, names...)
	var wg sync.WaitGroup
	for _, name := range append(names, names...) {
		wg.Go(func() {
			if _, err := f.svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{GroupID: g.ID, Content: fmt.Sprintf("@%s hello", strings.ToLower(name))}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, _, err := f.store.GetBotGroup(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	open := 0
	for _, a := range f.sessions.List("", false) {
		if a.Labels["kaji.bot_role"] == "group" {
			open++
		}
	}
	if len(got.MemberSessions) != len(names) || open != len(names) {
		t.Fatalf("%d sessions recorded and %d started for %d bots", len(got.MemberSessions), open, len(names))
	}
}

func TestRemovingAGroupMemberArchivesItsSession(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	g, bots := f.group(t, "Ann", "Bob")
	f.send(t, g.ID, "hello")
	receive(t, f.messages, "reply")
	receive(t, f.messages, "reply")
	// The app sends back the whole group it shows, sessions included.
	shown, _, err := f.store.GetBotGroup(g.ID)
	if err != nil || len(shown.MemberSessions) != 2 {
		t.Fatalf("sessions = %v, err=%v", shown.MemberSessions, err)
	}
	left := shown.MemberSessions[bots[1].ID]
	shown.MemberBotIDs = []string{bots[0].ID}
	saved, err := f.svc.UpsertGroup(shown)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.MemberSessions) != 1 || saved.MemberSessions[bots[0].ID] == "" {
		t.Fatalf("sessions after Bob left = %v", saved.MemberSessions)
	}
	if snap, ok := f.sessions.Get(left); !ok || !snap.Archived {
		t.Fatalf("Bob's session stays open: %+v", snap)
	}
}

func TestConcurrentGroupMemoryNotesAreAllKept(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "" })
	g, _ := f.group(t, "Ann")
	appendNote := func(note string) (protocol.BotGroupMemorySnapshot, error) {
		return f.svc.SetGroupMemory(protocol.BotGroupMemoryUpdateRequest{GroupID: g.ID, Content: note, Mode: "append"})
	}
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			if _, err := appendNote(fmt.Sprintf("fact number %02d", i)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	snap, err := f.svc.GetGroupMemory(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 24 {
		if want := fmt.Sprintf("fact number %02d", i); !strings.Contains(snap.SharedMemory, want) {
			t.Errorf("lost %q", want)
		}
	}
	// A note that is part of a longer one says something else.
	if _, err := appendNote("Never deploy on Friday"); err != nil {
		t.Fatal(err)
	}
	snap, err = appendNote("deploy on Friday")
	if err != nil || strings.Count(snap.SharedMemory, "deploy on Friday") != 2 {
		t.Fatalf("the shorter note was dropped: %q, err=%v", snap.SharedMemory, err)
	}
	if again, err := appendNote("deploy on Friday"); err != nil || again.SharedMemory != snap.SharedMemory {
		t.Fatalf("a repeated note was added again: %q, err=%v", again.SharedMemory, err)
	}
}

// A turn that the session compacts itself after is reported twice: when it ends, and once more when the compaction was the last of the work.
func TestGroupTurnReportedTwiceIsAnsweredOnce(t *testing.T) {
	for _, tc := range []struct {
		name          string
		byTool, quiet bool
		failed        bool // the second report says that the work failed
		want          string
	}{
		{name: "posted", want: "reply to first-question"},
		{name: "posted by the bot itself", byTool: true, want: "posted by the tool"},
		{name: "posted before the failure", failed: true, want: "reply to first-question"},
		{name: "silent until the failure", quiet: true, failed: true, want: "failed to reply: compacting failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *groupFixture
			var g protocol.BotGroup
			var bots []protocol.Bot
			f = newGroupFixture(t, func(ctx context.Context, prompt string) string {
				reply := echoTrigger("first-question", "second-question")(ctx, prompt)
				if reply != "reply to first-question" {
					return reply
				}
				if tc.byTool {
					if _, err := f.svc.SendGroupMessage(ctx, protocol.BotGroupSendRequest{GroupID: g.ID, SenderType: "bot", SenderID: bots[0].ID, Content: "posted by the tool"}); err != nil {
						t.Error(err)
					}
				}
				if tc.quiet {
					return ""
				}
				return reply
			})
			g, bots = f.group(t, "Ann")
			// The test passes the turn ends on by itself.
			f.svc.unsubSessions()

			f.send(t, g.ID, "first-question")
			end := receive(t, f.settled, "first turn end")
			end.Continues = true
			f.svc.handleGroupTurnSettled(end)
			end.Continues, end.Failed = false, tc.failed
			if tc.failed {
				end.Session.LastError = "compacting failed"
			}
			f.svc.handleGroupTurnSettled(end)
			if m := receive(t, f.messages, "answer to the first question"); !strings.HasSuffix(m.Content, tc.want) {
				t.Fatalf("the group got %q, want %q", m.Content, tc.want)
			}

			f.send(t, g.ID, "second-question")
			f.svc.handleGroupTurnSettled(receive(t, f.settled, "second turn end"))
			if m := receive(t, f.messages, "answer to the second question"); m.Content != "reply to second-question" {
				t.Fatalf("the group got %q after the first question was answered", m.Content)
			}
			f.svc.groupMu.Lock()
			defer f.svc.groupMu.Unlock()
			if len(f.svc.groupTurns) != 0 {
				t.Fatalf("turns still expected: %v", f.svc.groupTurns)
			}
		})
	}
}

func TestGroupTurnThatFollowsAnotherIsAnsweredToo(t *testing.T) {
	f := newGroupFixture(t, echoTrigger("first-question"))
	g, _ := f.group(t, "Ann")
	f.svc.unsubSessions()
	sent := f.send(t, g.ID, "first-question")
	end := receive(t, f.settled, "turn end")
	end.Continues = true
	f.svc.handleGroupTurnSettled(end)
	receive(t, f.messages, "first reply")
	if _, err := f.store.AppendTimelineRow(end.Session.ID, 1, protocol.TimelineItem{TurnID: "goal-turn", Type: protocol.TimelineAssistantMessage, Text: "the goal is reached"}); err != nil {
		t.Fatal(err)
	}
	end.TurnID, end.Continues = "goal-turn", false
	f.svc.handleGroupTurnSettled(end)
	if m := receive(t, f.messages, "reply of the goal's turn"); m.Content != "the goal is reached" || m.ReplyToID != sent.Message.ID {
		t.Fatalf("reply = %+v", m)
	}
}

func TestSilentPartsStayOutOfTheGroup(t *testing.T) {
	f := newGroupFixture(t, func(ctx context.Context, prompt string) string {
		if echoTrigger("first-question", "second-question")(ctx, prompt) == "reply to first-question" {
			return "[PASS][PASS][PASS]"
		}
		return "[PASS]The build is green.[PASS]"
	})
	g, _ := f.group(t, "Ann")
	f.send(t, g.ID, "first-question")
	receive(t, f.settled, "end of the silent turn")
	f.send(t, g.ID, "second-question")
	if m := receive(t, f.messages, "answer to the second question"); m.Content != "The build is green." {
		t.Fatalf("the group got %q", m.Content)
	}
}
