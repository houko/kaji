package state

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTaskRuleSnapshotsAndRetries(t *testing.T) {
	disk := mapBackend{}
	h := dispatchHome(t, disk)
	s := h.app
	s.initTaskRecords()
	p := RuleSuggestion{Host: "local", Project: "a", Scope: "project", Source: "a#1", Reason: "Avoid noise", Body: "old"}
	if !s.SaveSuggestion(p) || !s.ReviewSuggestion(p.Source, true) {
		t.Fatal("new rule")
	}
	h.SetDraft("A")
	a, ok := h.takeDispatch()
	if !ok || len(a.Rules) != 1 {
		t.Fatal(a)
	}
	h.SetDraft("B")
	b, _ := h.takeDispatch()
	p.Source = "b#3"
	p.Version = 1
	p.RuleID = a.Rules[0].ID
	p.Body = "new"
	if !s.SaveSuggestion(p) || !s.ReviewSuggestion(p.Source, false) || s.taskRules("a")[0].Body != "old" {
		t.Fatal("rejection changed rules")
	}
	s.SaveSuggestion(p)
	h = dispatchHome(t, disk)
	s = h.app
	s.initTaskRecords()
	if !s.ReviewSuggestion(p.Source, true) {
		t.Fatal("pending review lost")
	}
	if !h.RestoreDispatch(a.Key) {
		t.Fatal("restore")
	}
	retry, _ := h.takeDispatch()
	h.SetDraft("C")
	c, _ := h.takeDispatch()
	if a.Rules[0].Body != "old" || b.Rules[0].Version != 1 || retry.Key != a.Key || retry.arena().Rules[0].Body != "old" || c.Rules[0].Body != "new" || c.Rules[0].Version != 2 {
		t.Fatal("history was rewritten")
	}
	req := protocol.CreateWorkspaceRequest{ProjectID: "a", InitialPrompt: "hi"}
	s.applyCreationRules(&req)
	if req.InitialSession == nil || req.InitialSession.Provider != "demo" || len(req.InitialSession.Rules) != 1 {
		t.Fatalf("rules of a workspace started with a prompt alone: %+v", req.InitialSession)
	}
	if len(s.taskRules("b")) != 0 {
		t.Fatal("project rules leaked")
	}
	if !s.SaveSuggestion(p) || s.ReviewSuggestion(p.Source, true) {
		t.Fatal("stale revision")
	}
	p.RuleID = ""
	p.Version = 0
	for _, scope := range []string{"host", "global"} {
		p.Scope = scope
		p.Source = scope
		if !s.SaveSuggestion(p) || !s.ReviewSuggestion(scope, true) {
			t.Fatal(scope)
		}
	}
	if len(s.taskRules("b")) != 2 {
		t.Fatal("host rule missing")
	}
	s.ActiveHostID.Set("remote")
	if got := s.taskRules("a"); len(got) != 1 || got[0].Scope != "global" {
		t.Fatal(got)
	}
}

func TestRepairReturnsWithoutRetargeting(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	s := h.app
	s.SettingsSection = core.NewSignal(s.Scope, "")
	s.SettingsHighlight = core.NewSignal(s.Scope, "")
	h.SetDraft("first")
	r, _ := h.takeDispatch()
	b, i := h.lookup(r.Key)
	b.Records[i].Error = "provider unavailable"
	h.save(b)
	h.SetProject("b")
	h.SetDraft("second")
	h.Repair(r.Key)
	if s.ActiveNav.Get() != NavSettings || s.SettingsSection.Get() != SettingsProviders {
		t.Fatal("wrong destination")
	}
	s.LeaveSettings()
	if s.ActiveNav.Get() != NavHome || h.Draft() != "second" || h.Project().ID != "b" || h.Dispatches()[0].ProjectID != "a" {
		t.Fatal("repair changed destination")
	}
	if RepairSetting("daemon incompatible", protocol.CreationStageWorkspace) != "daemon.status" || RepairSetting("error", "") != "" {
		t.Fatal("unrelated settings")
	}
}

func TestDesignVerificationUsesSourceRevision(t *testing.T) {
	disk := mapBackend{}
	s := dispatchHome(t, disk).app
	s.initTaskRecords()
	s.RememberDesignOrigin("designs/a.html", "designs/b.html")
	d := s.NewDelivery("designs/b.html", "revision 1")
	d.Task = "checkout"
	d.Stop = "cancel"
	d.Submitted = true
	d.Checks = []DesignCheck{{State: "default", Change: "show", Target: "cart", Step: "click"}, {State: "failure", Change: "retry", Target: "home", Step: "offline"}}
	if !s.SaveDelivery(d) || d.Verified() || !strings.Contains(d.Prompt(), "designs/a.html") || !strings.Contains(d.Prompt(), "offline") {
		t.Fatal(d)
	}
	d.Checks[0].Result = "pass"
	if s.SaveDelivery(d) {
		t.Fatal("unproven pass")
	}
	d.Checks[0].Evidence = "screen A"
	d.Checks[1].Result = "fail"
	d.Checks[1].Evidence = "screen B"
	if !s.SaveDelivery(d) || d.Verified() {
		t.Fatal("failed state accepted")
	}
	d.Checks[1].Result = "pass"
	d.Checks[1].Evidence = "test B"
	if !s.SaveDelivery(d) {
		t.Fatal("save")
	}
	s = dispatchHome(t, disk).app
	s.initTaskRecords()
	if !s.NewDelivery(d.Source, "revision 1").Verified() || s.NewDelivery(d.Source, "revision 2").Submitted {
		t.Fatal("revision mismatch")
	}
	d.Checks[0].Target = "new"
	if s.SaveDelivery(d) {
		t.Fatal("submitted spec was edited")
	}
	s.ActiveHostID.Set("other")
	if s.NewDelivery(d.Source, "revision 1").Submitted || s.SaveDelivery(d) {
		t.Fatal("host mismatch")
	}
}
