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
