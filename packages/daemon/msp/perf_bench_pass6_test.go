//go:build !js

package msp

import (
	"encoding/json"
	"testing"
)

func BenchmarkMSP_ParseArgs_UTF8(b *testing.B) {
	it := Item{
		ItemID: "it-utf8",
		Args:   `{"path":"/Users/dev/repo/README.md","find":"旧的实现 — 需要优化","replace":"新的实现 → 零拷贝快速路径 ✓","content":"支持中文与 emoji 🚀 的工具参数解析"}`,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		args, raw, ok := it.ParseArgs()
		if !ok || args.Path == "" || len(raw) != 4 {
			b.Fatalf("ok=%v args=%+v len=%d", ok, args, len(raw))
		}
	}
}

func BenchmarkMSP_ModelVariants(b *testing.B) {
	raw := json.RawMessage(`["minimal","low","medium","high","xhigh","max"]`)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		v := ModelVariants(raw)
		if len(v) != 6 {
			b.Fatalf("len=%d", len(v))
		}
	}
}

func TestMSPPass6UTF8ArgsAndModelVariantsParity(t *testing.T) {
	it := Item{
		Args: `{"path":"/repo/中文.md","find":"旧\n实现","replace":"新 → 实现 🚀","extra":"val"}`,
	}
	args, raw, ok := it.ParseArgs()
	if !ok || args.Path != "/repo/中文.md" || args.Find != "旧\n实现" || args.Replace != "新 → 实现 🚀" || raw["extra"] != "val" {
		t.Fatalf("UTF8 ParseArgs = %+v %+v %v", args, raw, ok)
	}
	// Invalid UTF-8 falls back cleanly to encoding/json replacement behavior.
	bad := Item{Args: "{\"path\":\"a\xffb\"}"}
	badArgs, _, badOK := bad.ParseArgs()
	if !badOK || badArgs.Path != "a\ufffdb" {
		t.Fatalf("invalid UTF-8 fallback = %q ok=%v", badArgs.Path, badOK)
	}

	// ModelVariants edge cases.
	if got := ModelVariants(json.RawMessage(`["minimal","low","high","custom"]`)); len(got) != 4 || got[0] != "minimal" || got[3] != "custom" {
		t.Fatalf("ModelVariants = %+v", got)
	}
	if got := ModelVariants(json.RawMessage(`[]`)); got == nil || len(got) != 0 {
		t.Fatalf("empty array = %#v", got)
	}
	if got := ModelVariants(json.RawMessage(`"unknown"`)); got != nil {
		t.Fatalf("non-array should yield nil, got %+v", got)
	}
	if got := ModelVariants(json.RawMessage(`["a\nb"]`)); len(got) != 1 || got[0] != "a\nb" {
		t.Fatalf("escaped string fallback = %+v", got)
	}
}
