package phone

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkInitialASCII(b *testing.B) {
	names := []string{
		"Refactor command center fuzzy search performance",
		"  build-pipeline-worker-01",
		"kaji-daemon",
		"Fix authentication timeout on mobile client",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, name := range names {
			sink = Initial(name)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkInitialCJK(b *testing.B) {
	names := []string{
		"张伟",
		"小明正在调试性能瓶颈",
		"タロウ",
		"홍길동",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, name := range names {
			sink = Initial(name)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkUnbroken(b *testing.B) {
	cmds := []string{
		"go test -p=2 -count=1 -race ./apps/kaji/internal/ui/phone/...",
		"git commit -m 'fix perf' --no-verify",
		"ls -la /Users/dev/workspace/project/src/main.go",
		"echo hello world",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, c := range cmds {
			sink = unbroken(c)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkEditsFiles(b *testing.B) {
	tools := []string{"Bash", "Read", "EditFile", "WriteFile", "ApplyPatch", "FileChange", "Search"}
	b.ReportAllocs()
	b.ResetTimer()
	var count int
	for range b.N {
		for _, tool := range tools {
			if editsFiles(tool) {
				count++
			}
		}
	}
	if count == 0 {
		b.Fatal("unexpected zero")
	}
}

func BenchmarkPressedStyle(b *testing.B) {
	b.ReportAllocs()
	var sink core.Style
	for range b.N {
		fn := Pressed(nil)
		sink = fn()
	}
	if sink.Active == nil {
		b.Fatal("unexpected nil")
	}
}

func BenchmarkSpokenAndPermissionText(b *testing.B) {
	reqs := []protocol.SessionPermissionRequest{
		{Command: "go test ./apps/kaji/internal/state/..."},
		{FilePath: "apps/kaji/internal/ui/workspace/chat_pane.go"},
		{Description: "Run lint verification"},
		{Title: "Tool permission"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for i := range b.N {
		sink = Spoken("Main workspace", "", "Needs approval", "2m", "")
		t, _ := permissionText(reqs[i%len(reqs)])
		if t == "" {
			b.Fatal("expected text")
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func TestPass4PhoneParity(t *testing.T) {
	// 1. Initial CJK & ASCII fast-path parity.
	cases := [][2]string{
		{"张伟", "伟"},
		{"小明正在调试性能瓶颈", "颈"},
		{"タロウ", "ウ"},
		{"홍길동", "동"},
		{"  「张伟」 ", "伟"},
		{"  build-pipeline", "B"},
		{"élan", "É"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := Initial(tc[0]); got != tc[1] {
			t.Errorf("Initial(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}

	// 2. editsFiles fast-switch parity vs containsASCIIFold.
	for _, tool := range []string{"", "Bash", "Read", "ReadFile", "Edit", "EditFile", "Write", "WriteFile", "ApplyPatch", "FileChange", "TodoWrite", "Search", "custom_PATCH_v2", "my_editor", "READ"} {
		want := containsASCIIFold(tool, "edit") || containsASCIIFold(tool, "write") || containsASCIIFold(tool, "patch") || containsASCIIFold(tool, "filechange")
		if got := editsFiles(tool); got != want {
			t.Errorf("editsFiles(%q) = %v, want %v", tool, got, want)
		}
	}

	// 3. unbroken two-pass exact pre-size parity.
	if got := unbroken("echo hello world"); got != "echo hello world" {
		t.Errorf("unbroken plain = %q", got)
	}
	if got := unbroken("-count=1"); got != "-"+joiner+"count="+joiner+"1" {
		t.Errorf("unbroken flags = %q", got)
	}
}

func TestPass6PhoneParity(t *testing.T) {
	if got := Spoken("", ""); got != "" {
		t.Errorf("Spoken empty = %q", got)
	}
	if got := Spoken("", "Only", ""); got != "Only" {
		t.Errorf("Spoken single = %q", got)
	}
	if got := Spoken("Alice", "", "Running", "2m", ""); got != "Alice, Running, 2m" {
		t.Errorf("Spoken multi = %q", got)
	}
	if text, mono := permissionText(protocol.SessionPermissionRequest{Command: "  ls -la "}); text != "ls -la" || !mono {
		t.Errorf("permissionText(Command) = (%q, %v)", text, mono)
	}
	if text, mono := permissionText(protocol.SessionPermissionRequest{Description: "Allow read"}); text != "Allow read" || mono {
		t.Errorf("permissionText(Description) = (%q, %v)", text, mono)
	}
}
