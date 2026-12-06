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
