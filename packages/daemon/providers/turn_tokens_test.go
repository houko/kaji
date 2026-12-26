//go:build !js

package providers

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// codexTokenNote builds the params of thread/tokenUsage/updated from {input, cached, output} counts.
func codexTokenNote(thread, turn string, total, last [3]int) []byte {
	count := func(c [3]int) string {
		return fmt.Sprintf(`{"inputTokens":%d,"cachedInputTokens":%d,"outputTokens":%d,"totalTokens":%d}`, c[0], c[1], c[2], c[0]+c[2])
	}
	return fmt.Appendf(nil, `{"threadId":%q,"turnId":%q,"tokenUsage":{"total":%s,"last":%s,"modelContextWindow":200000}}`, thread, turn, count(total), count(last))
}

func TestCodexTurnTokens(t *testing.T) {
	type note = []byte
	for _, c := range []struct {
		name  string
		notes []note
		want  protocol.SessionUsage
	}{
		{"all requests of the turn", []note{
			codexTokenNote("t", "now", [3]int{1000, 0, 50}, [3]int{1000, 0, 50}),
			codexTokenNote("t", "now", [3]int{2200, 900, 80}, [3]int{1200, 900, 30}),
		}, protocol.SessionUsage{InputTokens: 1300, CachedInputTokens: 900, OutputTokens: 80, ContextWindowUsed: 1230}},
		{"earlier turns do not count", []note{
			codexTokenNote("t", "now", [3]int{9500, 7000, 600}, [3]int{500, 400, 20}),
			codexTokenNote("t", "now", [3]int{10100, 7500, 630}, [3]int{600, 500, 30}),
		}, protocol.SessionUsage{InputTokens: 200, CachedInputTokens: 900, OutputTokens: 50, ContextWindowUsed: 630}},
		{"a resumed thread repeats its last turn", []note{
			codexTokenNote("t", "before", [3]int{9000, 6600, 580}, [3]int{800, 600, 10}),
			codexTokenNote("t", "now", [3]int{9500, 7000, 600}, [3]int{500, 400, 20}),
		}, protocol.SessionUsage{InputTokens: 100, CachedInputTokens: 400, OutputTokens: 20, ContextWindowUsed: 520}},
		{"a repeated notification adds nothing", []note{
			codexTokenNote("t", "now", [3]int{1000, 0, 50}, [3]int{1000, 0, 50}),
			codexTokenNote("t", "now", [3]int{1000, 0, 50}, [3]int{1000, 0, 50}),
		}, protocol.SessionUsage{InputTokens: 1000, OutputTokens: 50, ContextWindowUsed: 1050}},
		{"a sub-agent's thread counts and leaves the context alone", []note{
			codexTokenNote("t", "now", [3]int{1000, 0, 50}, [3]int{1000, 0, 50}),
			codexTokenNote("child", "other", [3]int{300, 100, 5}, [3]int{300, 100, 5}),
		}, protocol.SessionUsage{InputTokens: 1200, CachedInputTokens: 100, OutputTokens: 55, ContextWindowUsed: 1050}},
	} {
		var tokens codexTurnTokens
		var got protocol.SessionUsage
		for _, n := range c.notes {
			got, _ = tokens.observe(n, "t", "now")
		}
		c.want.ContextWindowMaxTokens = 200000
		if got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

func TestTokensSince(t *testing.T) {
	base := protocol.SessionUsage{InputTokens: 100, CachedInputTokens: 50, OutputTokens: 10}
	if got := tokensSince(base, protocol.SessionUsage{InputTokens: 130, CachedInputTokens: 50, OutputTokens: 15, TotalCostUSD: 2}); got != (protocol.SessionUsage{InputTokens: 30, OutputTokens: 5, TotalCostUSD: 2}) {
		t.Errorf("difference = %+v", got)
	}
	over := protocol.SessionUsage{InputTokens: 40, OutputTokens: 4}
	if got := tokensSince(base, over); got != over {
		t.Errorf("a total that was started over = %+v, want all of it", got)
	}
}

// Pi, OMP and Muse report what the whole session cost, also in a new process and under a profile; Claude counts from zero in every process.
func TestProvidersThatKeepTheCostOfTheirSession(t *testing.T) {
	for kind, want := range map[string]bool{"pi": true, "omp": true, "claude": false} {
		base := builtinProvider(kind, protocol.ProviderUserConf{}, "")
		if got := newProfileProvider("mine", kind, base, protocol.ProviderUserConf{}).KeepsSessionCost(); got != want {
			t.Errorf("%s: keeps its cost = %v, want %v", kind, got, want)
		}
	}
	if !newProfileProvider("mine", "muse", NewMuseProvider(protocol.ProviderUserConf{}), protocol.ProviderUserConf{}).KeepsSessionCost() {
		t.Error("muse counts its cost from zero")
	}
}
