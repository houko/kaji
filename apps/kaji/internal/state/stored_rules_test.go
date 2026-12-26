package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func rule(id, scope, host, body string, version int) ScopedRule {
	r := ScopedRule{AppliedRule: protocol.AppliedRule{ID: id, Scope: scope, Body: body, Version: version}, Host: host}
	if scope == protocol.RuleScopeProject {
		r.Project = "a"
	}
	return r
}

func keptRule(r ScopedRule, author string) protocol.StoredRule {
	out := r.stored()
	out.AuthorID = author
	return out
}

func sentIDs(send []protocol.StoredRule) map[string]int {
	out := map[string]int{}
	for _, r := range send {
		out[r.ID] = r.Version
	}
	return out
}

func TestRulesMoveToTheHost(t *testing.T) {
	owner := &protocol.SessionAccess{PrincipalID: protocol.OwnerPrincipalID, Permissions: []protocol.DaemonPermission{protocol.PermDaemonManage, protocol.PermWorkspaceManage}}
	off := rule("off", "project", "local", "Off", 2)
	off.Disabled = true
	gone := rule("gone", "global", "", "", 4)
	gone.Deleted = true
	book := []ScopedRule{rule("project", "project", "local", "P", 1), rule("host", "host", "local", "H", 1), off, rule("elsewhere", "host", "remote", "R", 1),
		rule("newer", "global", "", "G2", 2), rule("same", "global", "", "S", 1), rule("older", "global", "", "O1", 1), rule("new", "global", "", "N", 1), gone}
	kept := []protocol.StoredRule{keptRule(rule("newer", "global", "", "G1", 1), "owner"), keptRule(rule("same", "global", "", "S", 1), "owner"), keptRule(rule("older", "global", "", "O2", 2), "owner"),
		keptRule(rule("phone", "global", "", "From the phone", 1), "owner"), keptRule(rule("theirs", "global", "", "Theirs", 1), "guest"), keptRule(rule("gone", "global", "", "Back", 3), "owner")}
	rules, send := mergeRules(book, "local", kept, owner)
	got := sentIDs(send)
	if len(got) != 6 || got["project"] != 1 || got["host"] != 1 || got["off"] != 2 || got["newer"] != 2 || got["new"] != 1 || got["gone"] != 4 {
		t.Fatalf("sent %v", got)
	}
	for _, r := range send {
		if r.ID == "off" && !r.Disabled || r.ID == "gone" && !r.Deleted || r.ID == "project" && r.ProjectID != "a" {
			t.Errorf("sent %+v", r)
		}
	}
	if i := scopedRuleIndex(rules, "older"); rules[i].Body != "O2" || rules[i].Version != 2 {
		t.Errorf("the newer version of the host did not reach the app: %+v", rules[i])
	}
	if i := scopedRuleIndex(rules, "phone"); i < 0 || rules[i].Host != "" {
		t.Error("a rule for all hosts that the user wrote elsewhere is missing")
	}
	if scopedRuleIndex(rules, "theirs") >= 0 {
		t.Error("the app took over the rule of somebody else")
	}

	guest := &protocol.SessionAccess{PrincipalID: "guest", Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceManage}}
	if _, send := mergeRules(book, "local", kept, guest); len(send) != 2 || sentIDs(send)["project"] != 1 || sentIDs(send)["off"] != 2 {
		t.Errorf("a guest who manages workspaces sent %v", sentIDs(send))
	}
	guest.Permissions = append(guest.Permissions, protocol.PermDaemonManage)
	if _, send := mergeRules(book, "local", nil, guest); sentIDs(send)["new"] != 0 {
		t.Error("a guest's rules for all hosts would steer everybody on the host")
	}
	if _, send := mergeRules(book, "local", nil, nil); len(send) != 0 {
		t.Error("rules sent to a host that says nothing about permissions")
	}
}

func TestSettledRulesLeaveTheBook(t *testing.T) {
	mine, all := rule("mine", "host", "local", "Mine", 2), rule("all", "global", "", "All", 1)
	b := InstructionBook{Rules: []ScopedRule{mine, all}}
	next, lost := settleRule(b, "local", mine.stored(), mine.stored())
	if lost || len(next.Rules) != 1 || next.Rules[0].ID != "all" || len(b.Rules) != 2 {
		t.Fatalf("after a save: %+v", next)
	}
	if next, _ := settleRule(next, "local", all.stored(), all.stored()); len(next.Rules) != 1 {
		t.Error("a rule for all hosts left the book, so no other host gets it")
	}
	changed := mine
	changed.Version = 3
	if next, _ := settleRule(InstructionBook{Rules: []ScopedRule{changed}}, "local", mine.stored(), mine.stored()); len(next.Rules) != 1 {
		t.Error("a change made while an older version was on its way is gone")
	}
	theirs := mine.stored()
	theirs.Body, theirs.Version = "Theirs", 5
	next, lost = settleRule(b, "local", mine.stored(), theirs)
	if p := next.Suggestions["rule/mine"]; !lost || p.Body != "Mine" || p.RuleID != "mine" || p.Version != 5 || p.Reason == "" {
		t.Fatalf("the text of a rule that somebody else changed first is lost: %+v", next)
	}
}

func TestRulesOfTheHostAndTheApp(t *testing.T) {
	s := dispatchHome(t, mapBackend{}).app
	s.initTaskRecords()
	if !s.WriteRule(rule("", "host", "", "Only here", 0)) || s.WriteRule(rule("", "project", "", " ", 0)) {
		t.Fatal("writing a rule")
	}
	s.HostRules.Set(HostRules{Host: "local", Rules: []protocol.StoredRule{keptRule(rule("kept", "host", "local", "Kept", 1), "owner")}})
	all := s.Rules()
	if len(all) != 2 || all[0].ID != "kept" || all[1].Body != "Only here" {
		t.Fatalf("rules = %+v", all)
	}
	if s.CanChangeRule(all[0]) || !s.CanChangeRule(all[1]) {
		t.Fatal("a rule of the host takes a permission, one of the app does not")
	}
	s.ServerInfo.Set(protocol.ServerInfoPayload{Access: &protocol.SessionAccess{PrincipalID: "owner", Permissions: []protocol.DaemonPermission{protocol.PermDaemonManage}}})
	s.ToggleRule(all[0])
	if got := s.Rules(); !got[0].Disabled || got[0].Version != 2 {
		t.Fatalf("switched off: %+v", got[0])
	}
	if s.WriteRule(all[0]) {
		t.Fatal("a change of an old version went through")
	}
	s.DeleteRule(s.Rules()[0])
	s.DeleteRule(s.Rules()[0])
	if got := s.Rules(); len(got) != 0 {
		t.Fatalf("after deleting: %+v", got)
	}
	// The host still has to hear of the one it keeps.
	if b := s.Instructions.GetUntracked().Rules; len(b) != 1 || b[0].ID != "kept" || !b[0].Deleted {
		t.Fatalf("book = %+v", b)
	}
	s.ActiveHostID.Set("remote")
	if len(s.Rules()) != 0 {
		t.Fatal("rules of one host show on another")
	}
}

func TestRuleAuthorIsNamedToOthers(t *testing.T) {
	s := dispatchHome(t, mapBackend{}).app
	s.initTaskRecords()
	theirs := keptRule(rule("r", "host", "local", "R", 1), "guest")
	theirs.Author = "Mika"
	owners := keptRule(rule("o", "host", "local", "O", 1), "owner")
	s.HostRules.Set(HostRules{Host: "local", Rules: []protocol.StoredRule{theirs, owners}})
	s.ServerInfo.Set(protocol.ServerInfoPayload{Access: &protocol.SessionAccess{PrincipalID: "owner"}})
	if a, b := s.RuleAuthor(theirs.Applied(), "the owner"), s.RuleAuthor(owners.Applied(), "the owner"); a != "Mika" || b != "" {
		t.Errorf("the owner reads %q and %q", a, b)
	}
	s.ServerInfo.Set(protocol.ServerInfoPayload{Access: &protocol.SessionAccess{PrincipalID: "guest"}})
	if a, b := s.RuleAuthor(theirs.Applied(), "the owner"), s.RuleAuthor(owners.Applied(), "the owner"); a != "" || b != "the owner" {
		t.Errorf("the guest reads %q and %q", a, b)
	}
}
