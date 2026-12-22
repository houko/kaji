package screens

import (
	"maps"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestControlNeedPrefersWhatAnAgentAsksOverItsOrder(t *testing.T) {
	ask := protocol.AgentQuestionRequest{ID: "q", Questions: []protocol.AgentQuestionItem{{Question: "Which?", Options: []protocol.AgentQuestionOption{{Label: "A"}, {Label: "B"}}}}}
	review := controlEmployee{ID: "e", Status: ctrlAttention, HasMission: true, MissionID: "m", MissionPhase: "review", MissionStatus: protocol.BotItemNeedsYou}
	for _, tc := range []struct {
		name    string
		emp     controlEmployee
		kind    controlNeedKind
		id      string
		section controlSection
	}{
		{"permission", controlEmployee{ID: "e", Status: ctrlAttention, Permissions: []protocol.AgentPermissionRequest{{ID: "p"}}, Questions: []protocol.AgentQuestionRequest{ask}}, needPermission, "p", sectionNeeds},
		{"question", controlEmployee{ID: "e", Status: ctrlAttention, Questions: []protocol.AgentQuestionRequest{ask}}, needQuestion, "q", sectionNeeds},
		{"plan", controlEmployee{ID: "e", Status: ctrlAttention, Questions: []protocol.AgentQuestionRequest{{ID: "q", Kind: "plan"}}}, needPlan, "q", sectionNeeds},
		{"order to accept", review, needAccept, "m", sectionNeeds},
		{"other wait", controlEmployee{ID: "e", Status: ctrlAttention, WaitReason: "budget"}, needLook, "e", sectionNeeds},
		{"finished agent", controlEmployee{ID: "e", Status: ctrlAttention, WaitReason: string(protocol.AttentionFinished)}, needNothing, "", sectionReady},
		{"agent that failed", controlEmployee{ID: "e", Status: ctrlAttention, WaitReason: string(protocol.AttentionError)}, needNothing, "", sectionFailed},
		{"error", controlEmployee{ID: "e", Status: ctrlError}, needNothing, "", sectionFailed},
		{"thinking", controlEmployee{ID: "e", Status: ctrlThinking}, needNothing, "", sectionWorking},
		{"idle", controlEmployee{ID: "e", Status: ctrlIdle}, needNothing, "", sectionIdle},
	} {
		if n := controlNeedOf(tc.emp); n.Kind != tc.kind || n.ID != tc.id {
			t.Errorf("%s waits for %v %q, want %v %q", tc.name, n.Kind, n.ID, tc.kind, tc.id)
		}
		if s := controlSectionOf(tc.emp); s != tc.section {
			t.Errorf("%s is in section %v, want %v", tc.name, s, tc.section)
		}
	}
}

// A form of several questions, a multiple choice and a free answer cannot be answered by one tap in the list.
func TestControlChoicesAreOnlyThoseOneTapAnswers(t *testing.T) {
	one := protocol.AgentQuestionItem{Question: "Which?", Options: []protocol.AgentQuestionOption{{Label: "A"}, {Label: "B"}}}
	many := one
	many.MultiSelect = true
	need := func(items ...protocol.AgentQuestionItem) controlNeed {
		return controlNeedOf(controlEmployee{Questions: []protocol.AgentQuestionRequest{{ID: "q", Questions: items}}})
	}
	if got := need(one).Choices(); len(got) != 2 {
		t.Errorf("a single choice offers %v", got)
	}
	for name, n := range map[string]controlNeed{"form": need(one, one), "multiple choice": need(many), "free answer": need(protocol.AgentQuestionItem{Question: "Why?"})} {
		if got := n.Choices(); len(got) != 0 {
			t.Errorf("a %s offers %v", name, got)
		}
	}
}

func TestPermissionTextDoesNotRepeatItsTitle(t *testing.T) {
	text := func(p protocol.AgentPermissionRequest) string {
		s, _ := controlNeedOf(controlEmployee{Permissions: []protocol.AgentPermissionRequest{p}}).Text()
		return s
	}
	if got := text(protocol.AgentPermissionRequest{Title: "Run it", Command: "make", FilePath: "a.go"}); got != "make" {
		t.Errorf("the command shows as %q", got)
	}
	if got := text(protocol.AgentPermissionRequest{Title: "make", Command: "make", Description: "Builds"}); got != "Builds" {
		t.Errorf("a command that is the title shows as %q", got)
	}
	if got := text(protocol.AgentPermissionRequest{ToolName: "Bash"}); got != "" {
		t.Errorf("a bare request shows %q", got)
	}
}

func TestArrangeControlRowsHoldsPlacesWhileStill(t *testing.T) {
	at := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	asks := func(id string, minutes int) controlEmployee {
		return controlEmployee{ID: id, Status: ctrlAttention, Permissions: []protocol.AgentPermissionRequest{{ID: "p-" + id, CreatedAt: at.Add(time.Duration(minutes) * time.Minute)}}}
	}
	is := func(id string, s controlStatus) controlEmployee { return controlEmployee{ID: id, Status: s} }
	ids := func(rows []controlRow) string {
		s := ""
		for i, r := range rows {
			if i > 0 && rows[i-1].Section != r.Section {
				s += "|"
			}
			s += r.ID
		}
		return s
	}
	first := arrangeControlRows(nil, []controlEmployee{is("i", ctrlIdle), is("w", ctrlWorking), asks("b", 5), asks("a", 1), is("f", ctrlError)}, false)
	if got := ids(first); got != "ab|f|w|i" {
		t.Fatalf("the list opens as %s", got)
	}
	// Ken (w) finished and i started, a new one asks: at rest the list follows, while still only what asks or was answered moves.
	next := []controlEmployee{asks("c", 0), asks("b", 5), is("a", ctrlWorking), is("w", ctrlIdle), is("i", ctrlWorking), is("f", ctrlError)}
	if got := ids(arrangeControlRows(first, next, false)); got != "cb|f|ai|w" {
		t.Errorf("at rest the list is %s", got)
	}
	if got := ids(arrangeControlRows(first, next, true)); got != "bc|f|wa|i" {
		t.Errorf("while still the list is %s", got)
	}
	// Who leaves the roster leaves the list.
	if got := ids(arrangeControlRows(first, next[:1], true)); got != "c" {
		t.Errorf("a roster of one lists %s", got)
	}
}

func TestOrdersAcceptedOnKeepsTheDayLatestFirst(t *testing.T) {
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.Local)
	it := func(id string, at time.Time, status protocol.BotItemStatus) protocol.BotItem {
		return protocol.BotItem{ID: id, Status: status, UpdatedAt: at, Studio: &protocol.StudioMission{Phase: "review"}}
	}
	got := ordersAcceptedOn([]protocol.BotItem{it("early", now.Add(-5*time.Hour), protocol.BotItemClosed), it("yesterday", now.Add(-24*time.Hour), protocol.BotItemClosed), it("open", now, protocol.BotItemNeedsYou), it("late", now.Add(-time.Hour), protocol.BotItemClosed)}, now)
	if len(got) != 2 || got[0].ID != "late" || got[1].ID != "early" {
		t.Fatalf("accepted today: %+v", got)
	}
}

// Three people on one order ask for its acceptance once, through its lead.
func TestAnOrderIsAskedAboutOnce(t *testing.T) {
	on := func(id, order, phase string, st controlStatus) controlEmployee {
		return controlEmployee{ID: id, Name: id, Status: st, HasMission: true, MissionID: order, MissionPhase: phase, MissionStatus: protocol.BotItemNeedsYou}
	}
	asks := on("dev", "a", "review", ctrlAttention)
	asks.Permissions = []protocol.AgentPermissionRequest{{ID: "p"}}
	list := []controlEmployee{on("hire", "a", "review", ctrlAttention), on("lead", "a", "review", ctrlAttention), asks, on("x", "b", "stopped", ctrlError), on("y", "b", "stopped", ctrlError)}
	got := map[string]controlSection{}
	for _, e := range speakForOrders(list, func(id string) string { return map[string]string{"a": "lead"}[id] }) {
		got[e.ID] = controlSectionOf(e)
		if e.resumable() != (e.ID == "x") {
			t.Errorf("%s can be resumed: %v", e.ID, e.resumable())
		}
	}
	want := map[string]controlSection{"hire": sectionIdle, "lead": sectionNeeds, "dev": sectionNeeds, "x": sectionFailed, "y": sectionIdle}
	if !maps.Equal(got, want) {
		t.Fatalf("sections are %v, want %v", got, want)
	}
}
