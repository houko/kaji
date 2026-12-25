//go:build !js

package main

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBotProactiveSettingsCLI(t *testing.T) {
	c, cl := startAreaDaemon(t, "")
	var bot protocol.Bot
	c.run(&bot, "bot", "create", "Ann", "--provider", "demo", "--no-look-around", "--memory-upkeep", "off")
	c.run(&bot, "bot", "set", bot.ID, "--look-around-hours", "6", "--memory-upkeep", "weekly")
	check := func(enabled bool, hours int, upkeep protocol.BotMemoryUpkeepFrequency) {
		t.Helper()
		b, err := cl.GetBot(t.Context(), bot.ID)
		if err != nil || b.LookAroundEnabled != enabled || b.LookAroundHours != hours || b.MemoryUpkeep != upkeep || b.Name != "Ann" {
			t.Fatalf("bot = %+v, %v", b, err)
		}
	}
	check(true, 6, protocol.BotMemoryUpkeepWeekly)
	c.run(&bot, "bot", "set", bot.ID, "--no-look-around")
	check(false, 6, protocol.BotMemoryUpkeepWeekly)

	c.refused("at least 1", "bot", "set", bot.ID, "--name", "Eve", "--look-around-hours", "0")
	c.refused("daily, weekly or off", "bot", "set", bot.ID, "--name", "Eve", "--memory-upkeep", "hourly")
	c.refused("daily, weekly or off", "bot", "set", bot.ID, "--name", "Eve", "--memory-upkeep", "")
	c.refused("look-around", "bot", "set", bot.ID, "--look-around-hours", "2", "--no-look-around")
	c.refused("nothing to change", "bot", "set", bot.ID)
	check(false, 6, protocol.BotMemoryUpkeepWeekly)
	c.refused("daily, weekly or off", "bot", "create", "Eve", "--memory-upkeep", "hourly")
}

func TestBotProviderAndPermissionCLI(t *testing.T) {
	c, cl := startAreaDaemon(t, "", tunableProvider{})
	var bot protocol.Bot
	c.run(&bot, "bot", "create", "Ann", "--provider", "Demo", "--model", "kaji-fast", "--permission", "auto")
	check := func(want string, mode protocol.BotPermissionMode) {
		t.Helper()
		b, err := cl.GetBot(t.Context(), bot.ID)
		if err != nil || b.Name != "Ann" || b.Provider+"/"+b.Model != want || b.PermissionMode != mode {
			t.Fatalf("bot = %+v, %v; want %s in mode %s", b, err, want, mode)
		}
	}
	check("demo/kaji-fast", protocol.BotPermAuto)

	for _, bad := range []struct {
		want string
		args []string
	}{
		{"unknown provider", []string{"--provider", "nope"}},
		{"has no model", []string{"--provider", "demo", "--model", "none"}},
		{"ask, accept_edits, auto or full", []string{"--permission", "yolo"}},
		{"at least 1", []string{"--look-around-hours", "0"}},
		{"at least 1", []string{"--look-around-hours", "-5"}},
	} {
		c.refused(bad.want, append([]string{"bot", "create", "Eve"}, bad.args...)...)
		c.refused(bad.want, append([]string{"bot", "set", bot.ID, "--purpose", "x"}, bad.args...)...)
	}
	c.refused("has no model", "bot", "set", bot.ID, "--model", "none")
	c.refused("ask, accept_edits, auto or full", "bot", "set", bot.ID, "--permission", "")
	c.refused("--name must not be empty", "bot", "set", bot.ID, "--name", " ")
	c.refused("--provider must not be empty", "bot", "set", bot.ID, "--provider", "")
	check("demo/kaji-fast", protocol.BotPermAuto)
	if list, err := cl.ListBots(t.Context()); err != nil || len(list) != 1 || list[0].Purpose != bot.Purpose {
		t.Fatalf("refused commands left %+v, %v", list, err)
	}

	c.run(&bot, "bot", "set", bot.ID, "--provider", "Demo", "--permission", "ask")
	check("demo/kaji-fast", protocol.BotPermAsk)
	c.run(&bot, "bot", "set", bot.ID, "--provider", "tunable")
	check("tunable/", protocol.BotPermAsk)
	c.run(&bot, "bot", "set", bot.ID, "--provider", "demo", "--model", "kaji-fast")
	check("demo/kaji-fast", protocol.BotPermAsk)
	c.run(&bot, "bot", "set", bot.ID, "--model", "")
	check("demo/", protocol.BotPermAsk)
}

func TestBotGroupSetCLI(t *testing.T) {
	c, cl := startAreaDaemon(t, "")
	ids := map[string]string{}
	for _, name := range []string{"Ann", "Bob", "Cid"} {
		var b protocol.Bot
		c.run(&b, "bot", "create", name, "--provider", "demo")
		ids[name] = b.ID
	}
	var g protocol.BotGroup
	c.refused("--routing must be", "bot", "group", "create", "Desk", "--member", "ann", "--routing", "loud")
	c.run(&g, "bot", "group", "create", "Desk", "--member", "ann", "--member", "bob", "--lead", "ann", "--description", "Triage")
	group := func() protocol.BotGroup {
		t.Helper()
		list, err := cl.ListBotGroups(t.Context())
		if err != nil || len(list) != 1 {
			t.Fatalf("groups = %+v, %v", list, err)
		}
		return list[0]
	}
	var sent protocol.BotGroupSendResponse
	c.run(&sent, "bot", "group", "send", g.ID, "@ann @bob hello")
	waitUntil(t, "the members' sessions", func() bool { return len(group().MemberSessions) == 2 })
	sessions := group().MemberSessions

	c.run(&g, "bot", "group", "set", g.ID, "--name", "Release desk", "--routing", "mention_only", "--max-hops", "0", "--read-only")
	if got := group(); got.Name != "Release desk" || got.Description != "Triage" || got.RoutingMode != protocol.BotGroupRoutingMentionOnly || !got.DisableAutoHandoff || !got.ReadOnly || got.LeadBotID != ids["Ann"] || len(got.MemberBotIDs) != 2 || got.MemberSessions[ids["Ann"]] != sessions[ids["Ann"]] || got.Dir == "" {
		t.Fatalf("group after the first change = %+v", got)
	}
	c.run(&g, "bot", "group", "set", g.ID, "--description", "", "--max-hops", "6", "--read-only=false", "--add-member", "@cid", "--remove-member", "ann", "--lead", "cid")
	got := group()
	if got.Description != "" || got.DisableAutoHandoff || got.MaxAutoHops != 6 || got.ReadOnly || got.LeadBotID != ids["Cid"] || !slices.Equal(got.MemberBotIDs, []string{ids["Bob"], ids["Cid"]}) {
		t.Fatalf("group after the second change = %+v", got)
	}
	if _, stays := got.MemberSessions[ids["Ann"]]; stays || got.MemberSessions[ids["Bob"]] != sessions[ids["Bob"]] {
		t.Fatalf("sessions after a bot left = %v, before %v", got.MemberSessions, sessions)
	}
	if a, err := cl.GetSession(t.Context(), sessions[ids["Ann"]]); err != nil || !a.Archived {
		t.Fatalf("the session of the bot that left = %+v, %v", a, err)
	}

	for want, args := range map[string][]string{
		"nothing to change":        {},
		"--name must not be empty": {"--name", " "},
		"--routing must be":        {"--name", "X", "--routing", "loud"},
		"--max-hops must be":       {"--name", "X", "--max-hops", "11"},
		"cannot lead it":           {"--name", "X", "--lead", "ann"},
		"--lead":                   {"--name", "X", "--lead", ""},
		"--add-member must name":   {"--name", "X", "--add-member", ""},
		`"nosuch" not found`:       {"--name", "X", "--add-member", "nosuch"},
		"not a member":             {"--name", "X", "--remove-member", "ann"},
		"at least one member":      {"--remove-member", "bob", "--remove-member", "cid"},
		"none of the others can":   {"--lead", "bob", "--no-lead"},
	} {
		c.refused(want, append([]string{"bot", "group", "set", g.ID}, args...)...)
	}
	c.refused(`"grp-none" not found`, "bot", "group", "set", "grp-none", "--name", "X")
	if now := group(); !now.UpdatedAt.Equal(got.UpdatedAt) {
		t.Fatalf("refused changes were saved: %+v", now)
	}
	c.run(&g, "bot", "group", "set", g.ID, "--no-lead")
	if got := group(); got.LeadBotID != "" || got.Name != "Release desk" {
		t.Fatalf("group without a lead = %+v", got)
	}
}
