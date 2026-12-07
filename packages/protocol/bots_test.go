package protocol

import (
	"reflect"
	"testing"
)

func TestNormalizeAndValidateBotHandle(t *testing.T) {
	if got := NormalizeBotHandle("  @Release_Bot 2.0! "); got != "release-bot-2-0" {
		t.Fatalf("NormalizeBotHandle = %q, want release-bot-2-0", got)
	}
	if err := ValidateBotHandle("scout"); err != nil {
		t.Fatalf("ValidateBotHandle(scout) unexpected error: %v", err)
	}
	if err := ValidateBotHandle("Scout!"); err == nil {
		t.Fatalf("ValidateBotHandle(Scout!) expected error")
	}
}

func TestExtractBotMentions(t *testing.T) {
	got := ExtractBotMentions("Hey @Scout and @bug_hunter, ask @scout to check email@example.com and (@ops-bot).")
	want := []string{"scout", "bug-hunter", "ops-bot"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractBotMentions = %v, want %v", got, want)
	}
}

func TestBotsConfigDefaults(t *testing.T) {
	var cfg BotsConfig
	if !cfg.EffectiveEnabled() {
		t.Fatalf("zero BotsConfig should be enabled by default")
	}
	if cfg.EffectivePermissionMode() != BotPermAsk {
		t.Fatalf("default perm = %q, want %q", cfg.EffectivePermissionMode(), BotPermAsk)
	}
	if cfg.EffectiveLookAroundHours() != 4 {
		t.Fatalf("default look-around hours = %d, want 4", cfg.EffectiveLookAroundHours())
	}
	if cfg.EffectiveMemoryUpkeep() != BotMemoryUpkeepDaily {
		t.Fatalf("default memory upkeep = %q, want %q", cfg.EffectiveMemoryUpkeep(), BotMemoryUpkeepDaily)
	}
	if got := (BotsConfig{DefaultLookAroundHours: -1}).EffectiveLookAroundHours(); got != 0 {
		t.Fatalf("expected -1 LookAroundHours to mean off (0), got %d", got)
	}
}

func TestBotGroupMentionsBroadcastAndDisplayNames(t *testing.T) {
	if !HasBroadcastMention("Hey @all please review") {
		t.Fatal("expected @all broadcast match")
	}
	if !HasBroadcastMention("请@所有人 看一下发布清单") {
		t.Fatal("expected @所有人 broadcast match")
	}
	if !HasBroadcastMention("@everyone status?") {
		t.Fatal("expected @everyone broadcast match")
	}
	if HasBroadcastMention("email@all.com is not a broadcast") {
		t.Fatal("email address must not trigger broadcast mention")
	}

	gotCJK := ExtractBotMentions("请@scout 帮我看下，你好，@ops-bot！")
	wantCJK := []string{"scout", "ops-bot"}
	if !reflect.DeepEqual(gotCJK, wantCJK) {
		t.Fatalf("ExtractBotMentions(CJK) = %v, want %v", gotCJK, wantCJK)
	}

	members := []Bot{
		{ID: "b1", Handle: "pr-review", Name: "PR 代码审查"},
		{ID: "b2", Handle: "security", Name: "安全审计"},
	}
	gotDisplay := MatchGroupMemberMentions("先请@安全审计 扫一下，再交给 @pr-review", members)
	wantDisplay := []string{"pr-review", "security"}
	if !reflect.DeepEqual(gotDisplay, wantDisplay) {
		t.Fatalf("MatchGroupMemberMentions = %v, want %v", gotDisplay, wantDisplay)
	}

	for _, pass := range []string{"[PASS]", "pass", "`[PASS]`", "NO_REPLY."} {
		if !IsGroupPassReply(pass) {
			t.Fatalf("expected IsGroupPassReply(%q) = true", pass)
		}
	}
	if IsGroupPassReply("I will pass along the checklist shortly.") {
		t.Fatal("normal sentence must not match IsGroupPassReply")
	}
}
