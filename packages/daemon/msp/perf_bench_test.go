//go:build !js

package msp

import (
	"bytes"
	"encoding/json"
	"testing"
)

func BenchmarkMSP_DeltaApply_Summary(b *testing.B) {
	base := Item{ItemID: "it-1", Summary: []string{"step 0", "step 1"}}
	d := Delta{ItemID: "it-1", Field: "summary.2", Delta: "finished build"}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out, ok := d.Apply(base)
		if !ok || len(out.Summary) != 3 {
			b.Fatalf("ok=%v len=%d", ok, len(out.Summary))
		}
	}
}

func BenchmarkMSP_ParseArgs(b *testing.B) {
	it := Item{
		ItemID: "it-2",
		Args:   `{"command":"go test ./...","path":"/Users/dev/repo/packages/daemon","pattern":"Test.*","query":"foo","url":"https://example.com"}`,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		args, raw, ok := it.ParseArgs()
		if !ok || args.Command == "" || len(raw) != 5 {
			b.Fatalf("ok=%v args=%+v len=%d", ok, args, len(raw))
		}
	}
}

func BenchmarkMSP_PatchUnifiedDiff(b *testing.B) {
	var p Patch
	const sample = `{"files":[{"path":"packages/daemon/msp/wire.go","hunks":[{"oldStart":10,"oldLines":5,"newStart":10,"newLines":6,"lines":[" context line 1","-old line 2","+new line 2a","+new line 2b"," context line 3"," context line 4"]},{"oldStart":80,"oldLines":4,"newStart":81,"newLines":5,"lines":[" a","-b","+c","+d"," e"]}]},{"path":"packages/daemon/msp/client.go","hunks":[{"oldStart":1,"oldLines":3,"newStart":1,"newLines":3,"lines":[" package msp","-var x = 1","+var x = 2"," "]}]}]}`
	if err := json.Unmarshal([]byte(sample), &p); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out := p.UnifiedDiff()
		if len(out) == 0 {
			b.Fatal("empty diff")
		}
	}
}

func BenchmarkMSP_IsEffort(b *testing.B) {
	efforts := []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "invalid"}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, e := range efforts {
			_ = IsEffort(e)
		}
	}
}

func BenchmarkMSP_StderrTail(b *testing.B) {
	c := &Conn{}
	w := stderrTail{c}
	chunk := bytes.Repeat([]byte("stderr log line from muse host\n"), 32)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = w.Write(chunk)
	}
}

func TestMSPWireParity(t *testing.T) {
	// Delta.Apply
	it := Item{ItemID: "1", Summary: []string{"a"}}
	out, ok := (Delta{Field: "summary.2", Delta: "c"}).Apply(it)
	if !ok || len(out.Summary) != 3 || out.Summary[0] != "a" || out.Summary[1] != "" || out.Summary[2] != "c" {
		t.Fatalf("unexpected summary: ok=%v %+v", ok, out.Summary)
	}
	if _, ok := (Delta{Field: "summary.-1", Delta: "x"}).Apply(it); ok {
		t.Fatal("negative summary index should fail")
	}
	if _, ok := (Delta{Field: "summary.abc", Delta: "x"}).Apply(it); ok {
		t.Fatal("non-numeric summary index should fail")
	}

	// Item.ParseArgs
	args, raw, ok := (Item{Args: `{"command":"ls","Command":"ignored","path":null,"extra":42}`}).ParseArgs()
	if !ok || args.Command != "ls" || args.Path != "" || raw["extra"] != float64(42) {
		t.Fatalf("ParseArgs exact/null = %+v %+v %v", args, raw, ok)
	}
	args2, _, ok2 := (Item{Args: `{"Command":"echo hi"}`}).ParseArgs()
	if !ok2 || args2.Command != "echo hi" {
		t.Fatalf("ParseArgs case-insensitive = %+v %v", args2, ok2)
	}
	if _, _, ok := (Item{Args: `{"command":123}`}).ParseArgs(); ok {
		t.Fatal("non-string command must fail ParseArgs")
	}
	if _, _, ok := (Item{Args: `[1,2,3]`}).ParseArgs(); ok {
		t.Fatal("JSON array must fail ParseArgs")
	}

	// Patch.UnifiedDiff
	var p Patch
	const sample = `{"files":[{"path":"a.go","hunks":[{"oldStart":1,"oldLines":2,"newStart":1,"newLines":2,"lines":[" x","-y","+z"]}]}]}`
	if err := json.Unmarshal([]byte(sample), &p); err != nil {
		t.Fatal(err)
	}
	wantDiff := "--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n x\n-y\n+z\n"
	if got := p.UnifiedDiff(); got != wantDiff {
		t.Fatalf("UnifiedDiff = %q, want %q", got, wantDiff)
	}

	// IsEffort
	if !IsEffort("none") {
		t.Fatal("none should be valid")
	}
	for _, e := range Efforts {
		if !IsEffort(e) {
			t.Fatalf("%q should be valid", e)
		}
	}
	if IsEffort("unknown") {
		t.Fatal("unknown should be invalid")
	}

	// stderrTail ring preservation
	c := &Conn{}
	w := stderrTail{c}
	for i := range 20 {
		_, _ = w.Write(bytes.Repeat([]byte{byte('a' + i)}, 1000))
	}
	if len(c.stderrBuf) != 8192 {
		t.Fatalf("stderrBuf len = %d, want 8192", len(c.stderrBuf))
	}
	if c.stderrBuf[len(c.stderrBuf)-1] != byte('a'+19) {
		t.Fatalf("stderrBuf tail corrupted: got %q", c.stderrBuf[len(c.stderrBuf)-1])
	}
}
