package screens

import (
	"maps"
	"testing"

	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestControlNeedPrefersWhatAnSessionAsksOverItsOrder(t *testing.T) {
	ask := protocol.SessionQuestionRequest{ID: "q", Questions: []protocol.SessionQuestionItem{{Question: "Which?", Options: []protocol.SessionQuestionOption{{Label: "A"}, {Label: "B"}}}}}
	review := companydata.ControlEmployee{ID: "e", Status: companydata.CtrlAttention, HasMission: true, MissionID: "m", MissionPhase: "review", MissionStatus: protocol.BotItemNeedsYou}
	for _, tc := range []struct {
		name    string
		emp     companydata.ControlEmployee
		kind    companydata.ControlNeedKind
		id      string
		section companydata.ControlSection
	}{
		{"permission", companydata.ControlEmployee{ID: "e", Status: companydata.CtrlAttention, Permissions: []protocol.SessionPermissionRequest{{ID: "p"}}, Questions: []protocol.SessionQuestionRequest{ask}}, companydata.NeedPermission, "p", companydata.SectionNeeds},
		{"question", companydata.ControlEmployee{ID: "e", Status: companydata.CtrlAttention, Questions: []protocol.SessionQuestionRequest{ask}}, companydata.NeedQuestion, "q", companydata.SectionNeeds},
		{"plan", companydata.ControlEmployee{ID: "e", Status: companydata.CtrlAttention, Questions: []protocol.SessionQuestionRequest{{ID: "q", Kind: "plan"}}}, companydata.NeedPlan, "q", companydata.SectionNeeds},
		{"order to accept", review, companydata.NeedAccept, "m", companydata.SectionNeeds},
		{"other wait", companydata.ControlEmployee{ID: "e", Status: companydata.CtrlAttention, WaitReason: "budget"}, companydata.NeedLook, "e", companydata.SectionNeeds},
		{"finished session", companydata.ControlEmployee{ID: "e", Status: companydata.CtrlAttention, WaitReason: string(protocol.AttentionFinished)}, companydata.NeedNothing, "", companydata.SectionReady},
		{"session that failed", companydata.ControlEmployee{ID: "e", Status: companydata.CtrlAttention, WaitReason: string(protocol.AttentionError)}, companydata.NeedNothing, "", companydata.SectionFailed},
		{"error", companydata.ControlEmployee{ID: "e", Status: companydata.CtrlError}, companydata.NeedNothing, "", companydata.SectionFailed},
		{"thinking", companydata.ControlEmployee{ID: "e", Status: companydata.CtrlThinking}, companydata.NeedNothing, "", companydata.SectionWorking},
		{"idle", companydata.ControlEmployee{ID: "e", Status: companydata.CtrlIdle}, companydata.NeedNothing, "", companydata.SectionIdle},
	} {
		if n := companydata.ControlNeedOf(tc.emp); n.Kind != tc.kind || n.ID != tc.id {
			t.Errorf("%s waits for %v %q, want %v %q", tc.name, n.Kind, n.ID, tc.kind, tc.id)
		}
		if s := companydata.ControlSectionOf(tc.emp); s != tc.section {
			t.Errorf("%s is in section %v, want %v", tc.name, s, tc.section)
		}
	}
}

// Three people on one order ask for its acceptance once, through its lead.
func TestAnOrderIsAskedAboutOnce(t *testing.T) {
	on := func(id, order, phase string, st companydata.ControlStatus) companydata.ControlEmployee {
		return companydata.ControlEmployee{ID: id, Name: id, Status: st, HasMission: true, MissionID: order, MissionPhase: phase, MissionStatus: protocol.BotItemNeedsYou}
	}
	asks := on("dev", "a", "review", companydata.CtrlAttention)
	asks.Permissions = []protocol.SessionPermissionRequest{{ID: "p"}}
	list := []companydata.ControlEmployee{on("hire", "a", "review", companydata.CtrlAttention), on("lead", "a", "review", companydata.CtrlAttention), asks, on("x", "b", "stopped", companydata.CtrlError), on("y", "b", "stopped", companydata.CtrlError)}
	got := map[string]companydata.ControlSection{}
	for _, e := range companydata.SpeakForOrders(list, func(id string) string { return map[string]string{"a": "lead"}[id] }) {
		got[e.ID] = companydata.ControlSectionOf(e)
		if e.Resumable() != (e.ID == "x") {
			t.Errorf("%s can be resumed: %v", e.ID, e.Resumable())
		}
	}
	want := map[string]companydata.ControlSection{"hire": companydata.SectionIdle, "lead": companydata.SectionNeeds, "dev": companydata.SectionNeeds, "x": companydata.SectionFailed, "y": companydata.SectionIdle}
	if !maps.Equal(got, want) {
		t.Fatalf("sections are %v, want %v", got, want)
	}
}
