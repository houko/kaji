//go:build !js

package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/metadata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeReader answers read_session rounds with canned JSON replies through metadata.Generate, recording each prompt.
type fakeReader struct {
	mu      sync.Mutex
	replies []string
	prompts []string
	models  []string
}

func (f *fakeReader) generator() SessionReadGenerator {
	caller := func(_ context.Context, prompt string) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.prompts = append(f.prompts, prompt)
		if len(f.replies) == 0 {
			return "", errors.New("no reply left")
		}
		r := f.replies[0]
		f.replies = f.replies[1:]
		return r, nil
	}
	return func(ctx context.Context, req SessionReadModelRequest) (SessionReadReply, error) {
		f.mu.Lock()
		f.models = append(f.models, req.Provider+"/"+req.Model)
		f.mu.Unlock()
		return metadata.Generate(ctx, caller, req.Prompt, SessionReadSchema, ValidateSessionReadReply, 0)
	}
}

// seedConversation gives a session n assistant entries ("reply i"), with the given texts at chosen positions, and returns the sequence of each entry.
func seedConversation(t *testing.T, mgr *Manager, n int, at map[int]protocol.TimelineItem) (protocol.SessionSnapshot, []int64) {
	t.Helper()
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Database choice"}})
	if err != nil {
		t.Fatal(err)
	}
	seqs := make([]int64, n)
	for i := range n {
		item, ok := at[i]
		if !ok {
			item = protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "reply " + strconv.Itoa(i)}
		}
		item.ID = "r" + strconv.Itoa(i)
		row, err := mgr.store.AppendTimelineRow(ag.ID, ag.Epoch, item)
		if err != nil {
			t.Fatal(err)
		}
		seqs[i] = row.Sequence
	}
	return ag, seqs
}

func readReply(answer string, citations []int64, superseded []protocol.SessionReadSuperseded, ranges [][]int64) string {
	b, _ := json.Marshal(map[string]any{"answer": answer, "citations": citations, "superseded": superseded, "needRanges": ranges})
	return string(b)
}

func TestSearchTermsAndSessionRefs(t *testing.T) {
	got := searchTerms("Why did we drop Postgres for SQLite in db/store.go? 为什么 is ok")
	want := []string{"why", "did", "drop", "postgres", "for", "sqlite", "db/store.go", "为什么"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("terms = %q, want %q", got, want)
	}
	for _, tc := range []struct {
		ref, server, session string
		ok                   bool
	}{
		{"se-1", "", "se-1", true},
		{"kaji-1234/se-1", "kaji-1234", "se-1", true},
		{"a/b/c", "", "", false},
		{"ag 1", "", "", false},
		{"", "", "", false},
	} {
		s, a, ok := protocol.ParseSessionRef(tc.ref)
		if s != tc.server || a != tc.session || ok != tc.ok {
			t.Errorf("ParseSessionRef(%q) = %q %q %v", tc.ref, s, a, ok)
		}
	}
	if got := protocol.SessionRefTokenPattern.FindAllStringSubmatch("see @session:se-1, @session:kaji-9/se-2 and @session:x/y/z", -1); len(got) != 3 || got[0][1] != "se-1" || got[1][1] != "kaji-9/se-2" || got[2][1] != "x/y" {
		t.Fatalf("tokens = %q", got)
	}
}

func TestReadSessionWindowsRoundsAndCitations(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	ag, seqs := seedConversation(t, mgr, 300, map[int]protocol.TimelineItem{
		20:  {Type: protocol.TimelineAssistantMessage, Text: "Decision: store sessions in Postgres."},
		120: {Type: protocol.TimelineCompaction, Text: "Summary of the earlier conversation."},
		200: {Type: protocol.TimelineUserMessage, Text: "Revert that: Postgres is overkill, use SQLite."},
	})
	archived, err := mgr.Archive(ag.ID, true)
	if err != nil || !archived.Archived {
		t.Fatalf("archive: %v", err)
	}
	f := &fakeReader{replies: []string{
		readReply("Need the start.", nil, nil, [][]int64{{seqs[2], seqs[4]}}),
		readReply("Sessions are stored in SQLite; Postgres was dropped.", []int64{seqs[200], 999999}, []protocol.SessionReadSuperseded{{Seq: seqs[20], BySeq: seqs[200], Note: "reverted"}}, nil),
		readReply("Sessions are stored in SQLite; Postgres was dropped.", []int64{seqs[200], seqs[20]}, []protocol.SessionReadSuperseded{{Seq: seqs[20], BySeq: seqs[200], Note: "reverted"}}, nil),
	}}
	mgr.SetSessionReader(f.generator())

	res, err := mgr.ReadSession(context.Background(), protocol.SessionReadRequest{SessionID: ag.ID, Question: "Which database stores sessions, Postgres?", Provider: "claude", Model: "opus"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.prompts) != 3 {
		t.Fatalf("model calls = %d, want two rounds and one citation retry", len(f.prompts))
	}
	first := f.prompts[0]
	for _, want := range []string{fmt.Sprintf("#%d Decision: store sessions in Postgres.", seqs[20]), fmt.Sprintf("#%d [Compaction] Summary", seqs[120]), fmt.Sprintf("#%d reply 128", seqs[128]), fmt.Sprintf("#%d [User] Revert that", seqs[200]), fmt.Sprintf("#%d reply 299", seqs[299]), fmt.Sprintf("#%d reply 17", seqs[17])} {
		if !strings.Contains(first, want) {
			t.Errorf("first round lacks %q", want)
		}
	}
	if strings.Contains(first, fmt.Sprintf("#%d reply 3\n", seqs[3])) || strings.Contains(first, fmt.Sprintf("#%d reply 60\n", seqs[60])) {
		t.Error("first round showed entries outside its windows")
	}
	if !strings.Contains(f.prompts[1], fmt.Sprintf("#%d reply 3", seqs[3])) {
		t.Error("the range the model asked for was not shown in the next round")
	}
	if !strings.Contains(f.prompts[2], "#999999") {
		t.Error("the retry does not name the invalid citation")
	}
	if res.Rounds != 2 || res.Answer != "Sessions are stored in SQLite; Postgres was dropped." || res.Title != "Database choice" || len(res.Warnings) != 0 {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Citations) != 2 || res.Citations[0].Seq != seqs[20] || res.Citations[1].Seq != seqs[200] || !strings.Contains(res.Citations[1].Excerpt, "use SQLite") {
		t.Fatalf("citations = %+v", res.Citations)
	}
	if len(res.Superseded) != 1 || res.Superseded[0].Seq != seqs[20] || res.Superseded[0].BySeq != seqs[200] {
		t.Fatalf("superseded = %+v", res.Superseded)
	}
	if f.models[0] != "claude/opus" {
		t.Fatalf("model preference = %q", f.models[0])
	}
}

func TestReadSessionDropsCitationsThatStayInvalid(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	ag, seqs := seedConversation(t, mgr, 10, nil)
	bad := readReply("It works.", []int64{seqs[5], 424242}, []protocol.SessionReadSuperseded{{Seq: seqs[6], BySeq: seqs[2]}}, nil)
	f := &fakeReader{replies: []string{bad, bad}}
	mgr.SetSessionReader(f.generator())
	res, err := mgr.ReadSession(context.Background(), protocol.SessionReadRequest{SessionID: ag.ID, Question: "Does it work?"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Citations) != 1 || res.Citations[0].Seq != seqs[5] || len(res.Superseded) != 0 {
		t.Fatalf("result kept invalid references: %+v", res)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "#424242") {
		t.Fatalf("warnings = %q", res.Warnings)
	}
}

func TestReadSessionRespectsMaxChars(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	at := map[int]protocol.TimelineItem{}
	for i := range 60 {
		at[i] = protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("entry %d %s", i, strings.Repeat("x", 500))}
	}
	ag, seqs := seedConversation(t, mgr, 60, at)
	f := &fakeReader{replies: []string{readReply("Nothing relevant.", nil, nil, nil)}}
	mgr.SetSessionReader(f.generator())
	res, err := mgr.ReadSession(context.Background(), protocol.SessionReadRequest{SessionID: ag.ID, Question: "anything", MaxChars: 4000}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated {
		t.Fatal("a conversation larger than maxChars was not reported as truncated")
	}
	p := f.prompts[0]
	conv := p[strings.Index(p, "<conversation>"):strings.Index(p, "</conversation>")]
	if n := len([]rune(conv)); n > 4300 {
		t.Fatalf("conversation excerpt is %d chars for maxChars 4000", n)
	}
	if !strings.Contains(conv, fmt.Sprintf("#%d entry 59", seqs[59])) || strings.Contains(conv, fmt.Sprintf("#%d entry 30 ", seqs[30])) {
		t.Fatal("the budget did not keep the newest entries first")
	}
}

// TestReadSessionCitesOnlyTheAnsweringRound checks that an entry only an earlier round showed cannot be cited: the range the model asks for pushes it out of the last round's budget.
func TestReadSessionCitesOnlyTheAnsweringRound(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	at := map[int]protocol.TimelineItem{}
	for i := range 60 {
		at[i] = protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("entry %d %s", i, strings.Repeat("x", 500))}
	}
	ag, seqs := seedConversation(t, mgr, 60, at)
	cite := readReply("Entry 2 holds it.", []int64{seqs[2], seqs[57]}, nil, nil)
	f := &fakeReader{replies: []string{readReply("Need the start.", nil, nil, [][]int64{{seqs[0], seqs[5]}}), cite, cite}}
	mgr.SetSessionReader(f.generator())
	res, err := mgr.ReadSession(context.Background(), protocol.SessionReadRequest{SessionID: ag.ID, Question: "anything", MaxChars: 4000}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.prompts[0], fmt.Sprintf("#%d entry 57 ", seqs[57])) || strings.Contains(f.prompts[1], fmt.Sprintf("#%d entry 57 ", seqs[57])) {
		t.Fatal("entry 57 should be in the first round only")
	}
	if len(f.prompts) != 3 || !strings.Contains(f.prompts[2], fmt.Sprintf("#%d", seqs[57])) {
		t.Fatalf("model calls = %d, want two rounds and a retry naming the stale citation", len(f.prompts))
	}
	if len(res.Citations) != 1 || res.Citations[0].Seq != seqs[2] || len(res.Warnings) != 1 {
		t.Fatalf("result = %+v", res)
	}
}

// fakeHosts is a connected host serving session calls with canned replies.
type fakeHosts struct {
	local string
	calls []string
	reply func(msgType string, req any, out any) error
	// readDeadline is when the last forwarded read had to finish.
	readDeadline time.Time
}

func (h *fakeHosts) IsLocal(serverID string) bool { return serverID == "" || serverID == h.local }
func (h *fakeHosts) Call(ctx context.Context, serverID, msgType string, req, out any) error {
	h.calls = append(h.calls, serverID+" "+msgType)
	if msgType == protocol.MsgSessionReadReq {
		h.readDeadline, _ = ctx.Deadline()
	}
	return h.reply(msgType, req, out)
}

func TestReadSessionRemoteForwardingAndScope(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	local, seqs := seedConversation(t, mgr, 5, nil)
	hosts := &fakeHosts{local: "kaji-self", reply: func(msgType string, req, out any) error {
		switch msgType {
		case protocol.MsgSessionReadReq:
			if r := req.(protocol.SessionReadRequest); r.SessionID != "se-far" {
				return fmt.Errorf("forwarded session %q", r.SessionID)
			}
			*out.(*protocol.SessionReadResult) = protocol.SessionReadResult{SessionID: "se-far", Answer: "remote answer", Rounds: 1}
		case protocol.MsgSessionActivityReq:
			*out.(*SessionActivity) = SessionActivity{SessionID: "se-far", Content: "#3 remote"}
		case protocol.MsgFetchSessionReq:
			*out.(*protocol.SessionSnapshot) = protocol.SessionSnapshot{ID: "se-far", Title: "Far session"}
		}
		return nil
	}}
	mgr.SetRemoteSessions(hosts)
	f := &fakeReader{replies: []string{readReply("local", []int64{seqs[1]}, nil, nil)}}
	mgr.SetSessionReader(f.generator())

	if _, err := mgr.ReadSession(context.Background(), protocol.SessionReadRequest{SessionID: "kaji-far/se-far", Question: "What happened?"}, false); !errors.Is(err, ErrRemoteRefDenied) {
		t.Fatalf("a scoped caller reached another host: %v", err)
	}
	res, err := mgr.ReadSession(context.Background(), protocol.SessionReadRequest{SessionID: "kaji-far/se-far", Question: "What happened?"}, true)
	if err != nil || res.Answer != "remote answer" || res.SessionID != "kaji-far/se-far" {
		t.Fatalf("remote read = %+v, %v", res, err)
	}
	// The host link's client would otherwise cut the forwarded read off after its one-minute default.
	if time.Until(hosts.readDeadline) < protocol.SessionReadTimeout-time.Minute {
		t.Fatalf("forwarded read deadline = %v, want the read timeout", hosts.readDeadline)
	}
	act, err := mgr.ReadActivity(context.Background(), protocol.SessionActivityRequest{SessionID: "kaji-far/se-far", Query: "x"}, true)
	if err != nil || act.Content != "#3 remote" || act.SessionID != "kaji-far/se-far" {
		t.Fatalf("remote activity = %+v, %v", act, err)
	}
	// A reference naming this host's own server ID reads locally.
	if res, err := mgr.ReadSession(context.Background(), protocol.SessionReadRequest{SessionID: "kaji-self/" + local.ID, Question: "What happened?"}, false); err != nil || res.Answer != "local" {
		t.Fatalf("self-host read = %+v, %v", res, err)
	}

	self, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted", Title: "Recipient"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Archive(local.ID, true); err != nil {
		t.Fatal(err)
	}
	got := mgr.resolveContextAttachments(self.ID, []protocol.SessionAttachment{
		{Type: protocol.AttachmentSessionRef, Path: "kaji-far/se-far", Name: "stale"},
		{Type: protocol.AttachmentSessionRef, Path: local.ID},
		{Type: protocol.AttachmentSessionRef, Path: "kaji-self/" + local.ID},
	})
	if len(got) != 3 || got[0].Name != "Far session" || got[0].Path != "kaji-far/se-far" || got[1].Name != "Database choice" || got[2].Path != local.ID {
		t.Fatalf("references = %+v", got)
	}
	want := []string{"kaji-far " + protocol.MsgSessionReadReq, "kaji-far " + protocol.MsgSessionActivityReq, "kaji-far " + protocol.MsgFetchSessionReq}
	if strings.Join(hosts.calls, ",") != strings.Join(want, ",") {
		t.Fatalf("host calls = %q", hosts.calls)
	}
}

func TestActivitySearchReturnsMatchesWithContext(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	ag, seqs := seedConversation(t, mgr, 50, map[int]protocol.TimelineItem{
		10: {Type: protocol.TimelineAssistantMessage, Text: "The flaky test is TestLogin."},
		40: {Type: protocol.TimelineToolCall, ToolName: "Bash", Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test -run TestLogin"}},
	})
	act, err := mgr.ReadActivity(context.Background(), protocol.SessionActivityRequest{SessionID: ag.ID, Query: "testlogin", Context: 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(act.Matches) != 2 || act.Matches[0] != seqs[10] || act.Matches[1] != seqs[40] {
		t.Fatalf("matches = %v", act.Matches)
	}
	for _, want := range []string{fmt.Sprintf("#%d reply 9", seqs[9]), fmt.Sprintf("#%d The flaky test", seqs[10]), fmt.Sprintf("#%d reply 11", seqs[11]), "…", fmt.Sprintf("#%d [Tool] Bash $ go test", seqs[40])} {
		if !strings.Contains(act.Content, want) {
			t.Errorf("content lacks %q:\n%s", want, act.Content)
		}
	}
	if strings.Contains(act.Content, "reply 12\n") || act.UpdateCount != 6 {
		t.Fatalf("content = %q (%d entries)", act.Content, act.UpdateCount)
	}
}

func TestTimelineViewCoherenceOnAppendUpdateAndRetire(t *testing.T) {
	mgr, _, _ := newOrchestrationManager(t)
	ag, seqs := seedConversation(t, mgr, 600, map[int]protocol.TimelineItem{
		20: {Type: protocol.TimelineAssistantMessage, Text: "Initial decision: use sqlite wal mode"},
	})
	terms := searchTerms("sqlite wal")
	// Prime scanEntries, entryLines, and deep Activity paging.
	entries, err := mgr.scanEntries(ag.ID, terms)
	if err != nil || len(entries) != 600 {
		t.Fatalf("initial scanEntries: len=%d err=%v", len(entries), err)
	}
	if entries[20].terms == 0 {
		t.Fatal("expected term match on entry 20")
	}
	act, err := mgr.Activity(ag.ID, 5, 550)
	if err != nil || act.UpdateCount != 5 || !act.HasMore || !strings.Contains(act.Content, "reply 45") {
		t.Fatalf("initial deep Activity = %+v err=%v", act, err)
	}

	// Incremental append must update both cached postings and Activity slices immediately.
	appended, err := mgr.store.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{
		Type: protocol.TimelineAssistantMessage,
		ID:   "r-new",
		Text: "Follow-up: sqlite wal checkpoint tuned",
	})
	if err != nil {
		t.Fatal(err)
	}
	entries2, err := mgr.scanEntries(ag.ID, terms)
	if err != nil || len(entries2) != 601 {
		t.Fatalf("post-append scanEntries: len=%d err=%v", len(entries2), err)
	}
	if entries2[600].seq != appended.Sequence || entries2[600].terms == 0 {
		t.Fatalf("expected term match on appended entry, got %+v", entries2[600])
	}
	lines, err := mgr.entryLines(ag.ID, entries2, []int{600})
	if err != nil || !strings.Contains(lines[appended.Sequence], "checkpoint tuned") {
		t.Fatalf("entryLines for appended seq = %+v err=%v", lines, err)
	}
	actNewest, err := mgr.Activity(ag.ID, 1, 0)
	if err != nil || !strings.Contains(actNewest.Content, "checkpoint tuned") {
		t.Fatalf("Activity newest after append = %+v err=%v", actNewest, err)
	}

	// Retiring a row + invalidating view must immediately drop it.
	if err := mgr.store.RetireTimelineRow(ag.ID, seqs[20]); err != nil {
		t.Fatal(err)
	}
	mgr.invalidateTimelineView(ag.ID)
	entries3, err := mgr.scanEntries(ag.ID, terms)
	if err != nil || len(entries3) != 600 {
		t.Fatalf("post-retire scanEntries: len=%d err=%v", len(entries3), err)
	}
	for _, e := range entries3 {
		if e.seq == seqs[20] {
			t.Fatal("retired row still appeared in scanEntries")
		}
	}
}
