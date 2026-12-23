//go:build !js

package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMatchStudioItem(t *testing.T) {
	items := []protocol.BotItem{{ID: "studio-abc1"}, {ID: "studio-abd2"}}
	for _, ref := range []string{"studio-abc1", "abc", "studio-abc"} {
		if it, err := matchStudioItem(items, ref); err != nil || it.ID != "studio-abc1" {
			t.Fatalf("%q: %v %v", ref, it.ID, err)
		}
	}
	for _, ref := range []string{"", "ab", "zz"} {
		if _, err := matchStudioItem(items, ref); err == nil {
			t.Fatalf("accepted %q", ref)
		}
	}
}

func TestStudioStage(t *testing.T) {
	for want, m := range map[string]protocol.StudioMission{
		"design":     {Room: "design"},
		"3/8 design": {Room: "design", Cycle: "c", Stage: 2},
		"10 data":    {Room: "data", Cycle: "c", Stage: 9},
	} {
		if got := studioStage(&m); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestStudioSettled(t *testing.T) {
	item := func(status protocol.BotItemStatus, phase string) protocol.BotItem {
		return protocol.BotItem{ID: "studio-1", Status: status, Studio: &protocol.StudioMission{Phase: phase}}
	}
	for _, c := range []struct {
		items       []protocol.BotItem
		done, fails bool
	}{
		{[]protocol.BotItem{item(protocol.BotItemClosed, "review"), item(protocol.BotItemPlanned, "queued")}, false, false},
		{[]protocol.BotItem{item(protocol.BotItemInProgress, "building")}, false, false},
		{[]protocol.BotItem{item(protocol.BotItemClosed, "review")}, true, false},
		{[]protocol.BotItem{item(protocol.BotItemPlanned, "queued"), item(protocol.BotItemNeedsYou, "review")}, true, false},
		{[]protocol.BotItem{item(protocol.BotItemNeedsYou, "stopped")}, true, true},
		{[]protocol.BotItem{item(protocol.BotItemNeedsYou, "queue-error")}, true, true},
		{[]protocol.BotItem{item(protocol.BotItemClosed, "cancelled")}, true, true},
		{[]protocol.BotItem{item(protocol.BotItemClosed, "returned")}, true, true},
		{[]protocol.BotItem{item(protocol.BotItemClosed, "returned"), item(protocol.BotItemClosed, "review")}, true, false},
		{[]protocol.BotItem{item(protocol.BotItemPlanned, "held")}, true, true},
		{[]protocol.BotItem{item(protocol.BotItemPlanned, "held"), item(protocol.BotItemInProgress, "building")}, false, false},
	} {
		if done, err := studioSettled(c.items, c.items); done != c.done || (err != nil) != c.fails {
			t.Fatalf("%+v: %v %v", c.items, done, err)
		}
	}
}

func TestStudioBlocker(t *testing.T) {
	item := func(id string, status protocol.BotItemStatus, phase, previous, feedback string) protocol.BotItem {
		return protocol.BotItem{ID: id, Status: status, Studio: &protocol.StudioMission{Phase: phase, Previous: previous, Feedback: feedback}}
	}
	last := item("c", protocol.BotItemPlanned, "queued", "a", "")
	for name, c := range map[string]struct {
		all  []protocol.BotItem
		want string
	}{
		"accepted":           {[]protocol.BotItem{item("a", protocol.BotItemClosed, "review", "", "")}, ""},
		"running":            {[]protocol.BotItem{item("a", protocol.BotItemInProgress, "building", "", "")}, ""},
		"in review":          {[]protocol.BotItem{item("a", protocol.BotItemNeedsYou, "review", "", "")}, "decision on a"},
		"revision in review": {[]protocol.BotItem{item("a", protocol.BotItemClosed, "returned", "", ""), item("b", protocol.BotItemNeedsYou, "review", "a", "x")}, "decision on b"},
		"behind a held one":  {[]protocol.BotItem{item("a", protocol.BotItemPlanned, "held", "", "")}, "a is held"},
	} {
		err := studioBlocker(last, append(c.all, last))
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestStudioLead(t *testing.T) {
	staff := []protocol.StudioEmployee{{ID: "luna", Name: "Luna", Room: "design", Level: 3}, {ID: "aya", Name: "Aya", Room: "product", Level: 1}, {ID: "rei", Name: "Rei", Room: "product", Level: 4}, {ID: "emi", Room: "ops", Seat: 1}}
	for _, c := range []struct {
		room, bot string
		level     int
		set       bool
		id        string
		want      int
		fails     string
	}{
		{room: "design", id: "luna", want: 3},
		{room: "product", fails: "2F (Aya), 5F (Rei)"},
		{room: "product", level: 4, set: true, id: "rei", want: 4},
		{room: "product", bot: "rei", id: "rei", want: 4},
		{room: "design", bot: "aya", id: "aya", want: 0},
		{room: "design", set: true, fails: "only on 4F"},
		{room: "ops", fails: "--recruit"},
	} {
		id, level, err := studioLead(staff, c.room, c.bot, c.level, c.set)
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) {
				t.Fatalf("%+v: %v", c, err)
			}
		} else if err != nil || id != c.id || level != c.want {
			t.Fatalf("%+v: %s %d %v", c, id, level, err)
		}
	}
}

func TestStudioActionResult(t *testing.T) {
	pr := func(status string) protocol.BotItem {
		return protocol.BotItem{Studio: &protocol.StudioMission{Handoff: &protocol.StudioHandoff{ChangeRequestStatus: status}, Actions: []protocol.StudioAction{{ID: "x", Status: status}}}}
	}
	for _, c := range []struct {
		status, action string
		done, fails    bool
	}{{"opening", "open-pr", false, false}, {"failed", "open-pr", true, true}, {"", "open-pr", true, false}, {"running", "run-action", false, false}, {"failed", "run-action", true, true}, {"done", "run-action", true, false}} {
		if done, err := studioActionResult(pr(c.status), protocol.StudioControl{Action: c.action, ActionID: "x"}); done != c.done || (err != nil) != c.fails {
			t.Fatalf("%+v: %v %v", c, done, err)
		}
	}
}

func TestUnknownSubcommandFails(t *testing.T) {
	if err := runCLIError("127.0.0.1:1", "studio", "contrl"); err == nil || !strings.Contains(err.Error(), `did you mean "control"`) {
		t.Fatalf("a typo gets no suggestion: %v", err)
	}
	for _, args := range [][]string{{"studio", "nosuch"}, {"ui", "windws"}, {"project", "nosuch"}} {
		if err := runCLIError("127.0.0.1:1", args...); err == nil || !strings.Contains(err.Error(), "unknown command") {
			t.Fatalf("kaji %v: %v", args, err)
		}
	}
}

// The practice daemon runs only the built-in demo provider, so the whole path from dispatch to sign-off works offline.
func TestStudioWorkCLI(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: filepath.Join(t.TempDir(), "home"), ListenAddr: "127.0.0.1:0", StudioPractice: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	run := func(v any, args ...string) {
		t.Helper()
		if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), args...)), v); err != nil {
			t.Fatalf("kaji %v: %v", args, err)
		}
	}

	// A fresh practice home writes its own daily limit in the background at startup.
	var limits protocol.StudioLimits
	for deadline := time.Now().Add(10 * time.Second); limits.Revision == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("practice limits were not initialised")
		}
		run(&limits, "studio", "limits")
	}
	run(&limits, "studio", "limits", "set", "--daily-turns", "30", "--department", "design=5", "--pause-practice")
	run(&limits, "studio", "limits", "set", "--monthly", "12.5")
	if limits.DailyTurns != 30 || limits.MonthlyUSD != 12.5 || limits.Departments["design"] != 5 || !limits.PracticePaused {
		t.Fatalf("limits %+v", limits)
	}

	var boss protocol.Bot
	run(&boss, "bot", "create", "Boss", "--provider", "demo")
	var person protocol.StudioEmployee
	run(&person, "studio", "staff", "hire", "Emi", "--room", "design", "--skill", "Illustrator")
	if person.Seat != 1 || person.Level != 0 {
		t.Fatalf("hired %+v", person)
	}
	run(&person, "studio", "staff", "set", "emi", "--skill", "Animator", "--on-duty=false")
	if person.Skill != "Animator" || !person.OffDuty || person.Room != "design" {
		t.Fatalf("changed %+v", person)
	}

	if err := runCLIError(d.Addr(), "studio", "assign", "--room", "security", "--practice", "x"); err == nil || !strings.Contains(err.Error(), "--recruit") {
		t.Fatalf("an empty room must ask for a lead, got %v", err)
	}
	var it, next protocol.BotItem
	run(&it, "studio", "assign", "--room", "product", "--practice", "--bot", boss.ID, "--seats", "1", "--hold", "Plan a small game")
	if it.Studio.Phase != "held" {
		t.Fatalf("held plan %+v", it.Studio)
	}
	run(&it, "studio", "control", it.ID, "note", "--note", "keep it tiny")
	if err := runCLIError(d.Addr(), "studio", "watch", it.ID, "--timeout", "10s"); err == nil || !strings.Contains(err.Error(), "unhold") {
		t.Fatalf("watching a held plan: %v", err)
	}
	run(&it, "studio", "control", it.ID, "cancel-queued")
	if it.Status != protocol.BotItemClosed {
		t.Fatalf("cancelled plan is %s", it.Status)
	}

	run(&it, "studio", "assign", "--room", "product", "--practice", "--bot", boss.ID, "--seats", "1", "Plan a small game")
	settle := func(id string) protocol.BotItem {
		t.Helper()
		lines := strings.Split(strings.TrimSpace(runCLICapture(t, d.Addr(), "studio", "watch", id, "--timeout", "40s")), "\n")
		var last protocol.BotItem
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
			t.Fatal(err)
		}
		if last.ID != id || last.Status != protocol.BotItemNeedsYou || last.Studio.Phase != "review" {
			t.Fatalf("settled as %s %s", last.Status, last.Studio.Phase)
		}
		return last
	}
	settle(it.ID)
	run(&boss, "bot", "set", boss.ID, "--name", "Chief")
	if boss.Name != "Chief" || boss.Provider != "demo" {
		t.Fatalf("renamed bot %+v", boss)
	}
	run(&next, "studio", "revise", it.ID, "Make", "it", "shorter")
	if next.Studio.Previous != it.ID || next.Studio.Feedback != "Make it shorter" {
		t.Fatalf("revision %+v", next.Studio)
	}
	settle(next.ID)
	run(&next, "studio", "accept", next.ID)
	if next.Status != protocol.BotItemClosed {
		t.Fatalf("accepted delivery is %s", next.Status)
	}
	if err := runCLIError(d.Addr(), "studio", "accept", next.ID); err == nil {
		t.Fatal("accepted a closed delivery twice")
	}
	var reports []protocol.StudioReport
	run(&reports, "studio", "reports")
	if len(reports) == 0 || reports[0].Completed == 0 {
		t.Fatalf("reports %+v", reports)
	}
	start := time.Now()
	runCLICapture(t, d.Addr(), "studio", "watch", next.ID)
	if time.Since(start) > 5*time.Second {
		t.Fatal("watching closed work must return at once")
	}
}
