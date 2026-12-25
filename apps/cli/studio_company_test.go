//go:build !js

package main

import (
	"encoding/json"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioCommandsRegistered(t *testing.T) {
	root := newStudioCmd()
	for _, path := range [][]string{{"deliver"}, {"status"}, {"order"}, {"ls"}, {"control"}, {"operations"}, {"profile"}, {"profile", "set"}} {
		if cmd, _, err := root.Find(path); err != nil || cmd.Name() != path[len(path)-1] {
			t.Fatalf("missing studio %v: %v", path, err)
		}
	}
	order, _, _ := root.Find([]string{"order"})
	if seats := order.Flags().Lookup("seats"); seats == nil || seats.DefValue != "0" {
		t.Fatalf("order --seats must default to the company team size, got %+v", seats)
	}
}

func TestParseStudioLeads(t *testing.T) {
	leads, err := parseStudioLeads(" Mira，Aya, Luna,Ken ,Rei，Sora,Akira,  Nao ")
	if err != nil || !slices.Equal(leads, protocol.DefaultStudioLeads[:]) {
		t.Fatal(leads, err)
	}
	for _, bad := range []string{"", "Mira", "Mira,Aya,Luna,Ken,Rei,Sora,Akira", "Mira,Aya,Luna,Ken,Rei,Sora,Akira,Nao,Extra", "Mira,,Luna,Ken,Rei,Sora,Akira,Nao", "Mira, ，Luna,Ken,Rei,Sora,Akira,Nao"} {
		if _, err := parseStudioLeads(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestStudioProfileFlagsApply(t *testing.T) {
	base := protocol.DefaultStudioProfile()
	base.Revision = 4
	only := func(names ...string) func(string) bool {
		return func(name string) bool { return slices.Contains(names, name) }
	}
	v := studioProfileFlags{kind: " game ", language: "ja", floors: 3, hires: 2, seats: 1, turnMinutes: 45, checkMinutes: 10, repairs: 2, members: 4, parallel: 2, hour: 7, leads: "A,B,C,D,E,F,G,H"}
	got, err := v.apply(only("kind", "language", "floors", "hires", "seats", "turn-minutes", "check-minutes", "repairs", "swarm-members", "swarm-parallel", "practice-hour", "leads"), base)
	if err != nil {
		t.Fatal(err)
	}
	want := protocol.StudioProfile{Revision: 4, Kind: "game", Floors: 3, Hires: 2, Language: "ja", Seats: 1, TurnMinutes: 45, CheckMinutes: 10, Repairs: 2, SwarmMembers: 4, SwarmParallel: 2, PracticeHour: 7, Leads: []string{"A", "B", "C", "D", "E", "F", "G", "H"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if !slices.Equal(base.Leads, protocol.DefaultStudioLeads[:]) {
		t.Fatal("apply changed the leads of the profile it read")
	}

	got, err = v.apply(only("floors"), base)
	want = base
	want.Floors = 3
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("unpassed flags changed the profile: %+v %v", got, err)
	}

	base.Language = "ja"
	if got, err = (studioProfileFlags{}).apply(only("language"), base); err != nil || got.Language != "" {
		t.Fatalf("empty --language must follow the owner: %+v %v", got, err)
	}

	for name, bad := range map[string]studioProfileFlags{
		"":              {},
		"hires":         {hires: 1},
		"floors":        {floors: protocol.StudioFloors + 1},
		"kind":          {kind: "bakery"},
		"language":      {language: "fr"},
		"practice-hour": {hour: 24},
		"leads":         {leads: "A,B"},
	} {
		if _, err := bad.apply(only(name), protocol.DefaultStudioProfile()); err == nil {
			t.Fatalf("accepted --%s %+v", name, bad)
		}
	}
}

func TestStudioProfileCLI(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var p protocol.StudioProfile
	if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), "studio", "profile")), &p); err != nil {
		t.Fatal(err)
	}
	if want := protocol.DefaultStudioProfile(); p.Revision != 0 || !reflect.DeepEqual(p, want) {
		t.Fatalf("fresh host profile %+v", p)
	}
	if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), "studio", "profile", "set", "--floors", "2", "--hires", "1", "--seats", "1", "--language", "zh-Hans", "--leads", "A，B,C,D,E,F,G,H")), &p); err != nil {
		t.Fatal(err)
	}
	if p.Revision != 1 || p.Floors != 2 || p.Hires != 1 || p.Seats != 1 || p.Language != "zh-Hans" || p.Leads[1] != "B" || p.TurnMinutes != 30 {
		t.Fatalf("saved profile %+v", p)
	}
	if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), "studio", "profile", "set", "--practice-hour", "6")), &p); err != nil {
		t.Fatal(err)
	}
	if p.Revision != 2 || p.PracticeHour != 6 || p.Floors != 2 || p.Language != "zh-Hans" {
		t.Fatalf("second edit %+v", p)
	}
	for _, args := range [][]string{{"studio", "profile", "set"}, {"studio", "profile", "set", "--seats", "3"}} {
		if err := runCLIError(d.Addr(), args...); err == nil {
			t.Fatalf("kaji %v succeeded", args)
		}
	}

	var op protocol.StudioOperations
	if err := json.Unmarshal([]byte(runCLICapture(t, d.Addr(), "studio", "operations")), &op); err != nil {
		t.Fatal(err)
	}
	if op.Profile.Revision != 2 || op.Profile.Headcount() != 2*protocol.StudioAssignableRooms*2 {
		t.Fatalf("operations profile %+v", op.Profile)
	}
}

func runCLIError(addr string, args ...string) error {
	cmdutil.FlagHost, cmdutil.FlagHome, cmdutil.FlagToken, cmdutil.FlagFormat, cmdutil.FlagJSONOut, cmdutil.FlagQuiet, cmdutil.FlagNoHeaders = "", "", "", cmdutil.FormatTable, false, false, false
	root := newRootCmd()
	root.SetArgs(append([]string{"--host", addr, "-o", "json"}, args...))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.Execute()
}

func TestStudioStaffFlagsApplyProvider(t *testing.T) {
	person := protocol.StudioEmployee{ID: "emp-1", Name: "Emi", Room: "design", Skill: "Art", Seat: 1, Provider: "claude", Model: "opus"}
	for _, step := range []struct {
		flags   studioStaffFlags
		changed []string
		want    string
	}{
		{studioStaffFlags{provider: " Codex "}, []string{"provider"}, "codex/"},
		{studioStaffFlags{provider: "Claude"}, []string{"provider"}, "claude/opus"},
		{studioStaffFlags{provider: "codex", model: "gpt"}, []string{"provider", "model"}, "codex/gpt"},
		{studioStaffFlags{}, []string{"provider"}, "/"},
		{studioStaffFlags{skill: "Animation"}, []string{"skill"}, "claude/opus"},
	} {
		got, err := step.flags.apply(func(name string) bool { return slices.Contains(step.changed, name) }, person)
		if err != nil || got.Provider+"/"+got.Model != step.want {
			t.Errorf("%v gave %s/%s, %v; want %s", step.changed, got.Provider, got.Model, err, step.want)
		}
	}
}

// A model or provider that does not exist is refused before anyone is hired or any work is queued.
func TestStudioRefusesUnknownProviders(t *testing.T) {
	c, cl := startAreaDaemon(t, "")
	var projects []protocol.Project
	c.run(&projects, "project", "create", areaRepo(t))
	var lead protocol.Bot
	c.run(&lead, "bot", "create", "Lead", "--provider", "demo")
	order := []string{"studio", "order", "Ship it", "--bot", lead.ID, "--project", projects[0].ID, "--check", "true", "--max-turns", "10", "--head"}
	c.refused("unknown provider", append(order, "engineering=nope/x")...)
	c.refused("has no model", append(order, "engineering=demo/none")...)
	for want, choice := range map[string][]string{"unknown provider": {"--provider", "nope"}, "has no model": {"--provider", "demo", "--model", "none"}} {
		c.refused(want, append([]string{"studio", "assign", "--room", "ops", "--practice", "--recruit", "Eve", "x"}, choice...)...)
		c.refused(want, append([]string{"studio", "staff", "hire", "Emi", "--room", "design", "--skill", "Art"}, choice...)...)
	}
	if list, err := cl.ListBots(t.Context()); err != nil || len(list) != 1 {
		t.Fatalf("refused commands left the bots %+v, %v", list, err)
	}
}

func TestWriteStudioProfile(t *testing.T) {
	p := protocol.DefaultStudioProfile()
	p.Floors = 3
	var out strings.Builder
	writeStudioProfile(&out, p)
	text := out.String()
	for _, want := range []string{"not set up", "game studio", "follows the owner", "Headcount:", "120", "Mira", "STAGE"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	// Stage 3 (design) sits on 4F in the full company and moves to the top active floor here.
	if !strings.Contains(text, "3      design       3F") {
		t.Fatalf("stage 3 not on 3F:\n%s", text)
	}
	p.Revision, p.Language = 1, "ja"
	out.Reset()
	writeStudioProfile(&out, p)
	if text := out.String(); strings.Contains(text, "not set up") || !strings.Contains(text, "Japanese (ja)") {
		t.Fatalf("set up profile:\n%s", text)
	}
}
