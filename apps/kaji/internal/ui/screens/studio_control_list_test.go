package screens

import (
	"maps"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestControlNeedPrefersWhatAnSessionAsksOverItsOrder(t *testing.T) {
	ask := protocol.SessionQuestionRequest{ID: "q", Questions: []protocol.SessionQuestionItem{{Question: "Which?", Options: []protocol.SessionQuestionOption{{Label: "A"}, {Label: "B"}}}}}
	review := controlEmployee{ID: "e", Status: ctrlAttention, HasMission: true, MissionID: "m", MissionPhase: "review", MissionStatus: protocol.BotItemNeedsYou}
	for _, tc := range []struct {
		name    string
		emp     controlEmployee
		kind    controlNeedKind
		id      string
		section controlSection
	}{
		{"permission", controlEmployee{ID: "e", Status: ctrlAttention, Permissions: []protocol.SessionPermissionRequest{{ID: "p"}}, Questions: []protocol.SessionQuestionRequest{ask}}, needPermission, "p", sectionNeeds},
		{"question", controlEmployee{ID: "e", Status: ctrlAttention, Questions: []protocol.SessionQuestionRequest{ask}}, needQuestion, "q", sectionNeeds},
		{"plan", controlEmployee{ID: "e", Status: ctrlAttention, Questions: []protocol.SessionQuestionRequest{{ID: "q", Kind: "plan"}}}, needPlan, "q", sectionNeeds},
		{"order to accept", review, needAccept, "m", sectionNeeds},
		{"other wait", controlEmployee{ID: "e", Status: ctrlAttention, WaitReason: "budget"}, needLook, "e", sectionNeeds},
		{"finished session", controlEmployee{ID: "e", Status: ctrlAttention, WaitReason: string(protocol.AttentionFinished)}, needNothing, "", sectionReady},
		{"session that failed", controlEmployee{ID: "e", Status: ctrlAttention, WaitReason: string(protocol.AttentionError)}, needNothing, "", sectionFailed},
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

// Three people on one order ask for its acceptance once, through its lead.
func TestAnOrderIsAskedAboutOnce(t *testing.T) {
	on := func(id, order, phase string, st controlStatus) controlEmployee {
		return controlEmployee{ID: id, Name: id, Status: st, HasMission: true, MissionID: order, MissionPhase: phase, MissionStatus: protocol.BotItemNeedsYou}
	}
	asks := on("dev", "a", "review", ctrlAttention)
	asks.Permissions = []protocol.SessionPermissionRequest{{ID: "p"}}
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
