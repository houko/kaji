//go:build !js

package terminal

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func buildColorfulTerminalOutput(targetBytes int) []byte {
	var b bytes.Buffer
	b.Grow(targetBytes + 512)
	lines := []string{
		"\x1b[32m   Compiling\x1b[0m kaji-daemon v0.4.2 (/Users/dev/kaji/packages/daemon)\r\n",
		"\x1b[1;33mwarning\x1b[0m: unused variable: `x` in \x1b]8;;file:///src/main.go\x1b\\src/main.go:42:9\x1b]8;;\x1b\\\r\n",
		"\x1b[36m=== RUN\x1b[0m   TestTerminalStreamingThroughput/subtest_with_ansi_colors\r\n",
		"\x1b[38;5;244m    2026-12-25T11:00:00Z INFO  worker frame dispatched bytes=8192 latency=0.14ms\x1b[0m\r\n",
		"plain output line without escape sequences for baseline text throughput measurement\r\n",
	}
	i := 0
	for b.Len() < targetBytes {
		if i%200 == 0 {
			b.WriteString("\x1b]2;cargo test --workspace\x07\x1b]633;C\x07")
		}
		b.WriteString(lines[i%len(lines)])
		if i%200 == 199 {
			b.WriteString("\x1b]633;D;0\x07")
		}
		i++
	}
	return b.Bytes()
}

type chunkReader struct {
	data      []byte
	off       int
	chunkSize int
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	n := min(len(p), r.chunkSize, len(r.data)-r.off)
	copy(p[:n], r.data[r.off:r.off+n])
	r.off += n
	return n, nil
}

func (r *chunkReader) Write(p []byte) (int, error) { return len(p), nil }
func (r *chunkReader) Close() error                { return nil }

func BenchmarkOSCScanner1MB(b *testing.B) {
	data := buildColorfulTerminalOutput(1024 * 1024)
	var titles, cmds int
	sc := oscScanner{
		onTitle:   func(string) { titles++ },
		onCommand: func(byte, *int) { cmds++ },
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for off := 0; off < len(data); off += 8192 {
			sc.write(data[off:min(off+8192, len(data))])
		}
	}
}

func BenchmarkReadLoop1MB(b *testing.B) {
	data := buildColorfulTerminalOutput(1024 * 1024)
	m := NewManager(nil)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := &chunkReader{data: data, chunkSize: 8192}
		s := &session{
			info: protocol.TerminalInfo{ID: "term-bench", Slot: 1, Rows: 24, Cols: 80, Named: true},
			proc: &ptyProcess{RW: r},
			subs: map[string]*Subscriber{
				"sub1": {OnOutput: func(uint8, []byte) {}},
			},
		}
		m.readLoop(s)
	}
}

func BenchmarkReadLoopNoSubs1MB(b *testing.B) {
	data := buildColorfulTerminalOutput(1024 * 1024)
	m := NewManager(nil)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := &chunkReader{data: data, chunkSize: 8192}
		s := &session{
			info: protocol.TerminalInfo{ID: "term-bench", Slot: 1, Rows: 24, Cols: 80, Named: true},
			proc: &ptyProcess{RW: r},
			subs: map[string]*Subscriber{},
		}
		m.readLoop(s)
	}
}

func BenchmarkStripANSI256KB(b *testing.B) {
	text := string(buildColorfulTerminalOutput(256 * 1024))
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = stripANSI(text)
	}
}

func BenchmarkStripANSIPlain256KB(b *testing.B) {
	text := strings.Repeat("plain log line without escape sequences 1234567890 abcdefghij\n", 4200)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = stripANSI(text)
	}
}

func BenchmarkSplitTerminalLines256KB(b *testing.B) {
	text := string(buildColorfulTerminalOutput(256*1024)) + strings.Repeat("\r\n", 20)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = splitTerminalLines(text)
	}
}

func BenchmarkCaptureLinesRaw256KB(b *testing.B) {
	data := buildColorfulTerminalOutput(256 * 1024)
	m := NewManager(nil)
	s := &session{
		info: protocol.TerminalInfo{ID: "term-cap", Slot: 1, Rows: 24, Cols: 80, Named: true},
		proc: &ptyProcess{RW: &chunkReader{data: data, chunkSize: 8192}},
		subs: map[string]*Subscriber{},
	}
	m.readLoop(s)
	m.mu.Lock()
	m.sessions[s.info.ID] = s
	m.mu.Unlock()

	start := -50
	req := protocol.TerminalCaptureRequest{TerminalID: s.info.ID, Start: &start}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := m.CaptureLines(req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetBySlot32Sessions(b *testing.B) {
	m := NewManager(nil)
	for i := 1; i <= 32; i++ {
		id := "term-" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		s := &session{
			info: protocol.TerminalInfo{ID: id, Slot: uint8(i)},
			subs: map[string]*Subscriber{},
		}
		m.sessions[id] = s
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := m.GetBySlot(uint8((i % 32) + 1)); !ok {
			b.Fatal("slot not found")
		}
	}
}

func TestCaptureRawLinesParity(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	inputs := []string{
		"",
		"   \r\n\t\n\x1b[32m  \x1b[0m\n",
		"hello world\r\nsecond line   \r\n\x1b[31mred\x1b[0m text\n\n\n",
		"abc\bd\nline2\n\x1b]2;title\x07line3  \r\n\x1b[0m   ",
		string(buildColorfulTerminalOutput(32 * 1024)),
	}
	bounds := [][2]*int{
		{nil, nil},
		{intPtr(0), intPtr(0)},
		{intPtr(-5), nil},
		{intPtr(-2), intPtr(-1)},
		{intPtr(1), intPtr(3)},
		{intPtr(50), intPtr(2)},
		{intPtr(-9999), intPtr(9999)},
	}
	for ci, raw := range inputs {
		for _, keepANSI := range []bool{false, true} {
			refText := raw
			if !keepANSI {
				refText = stripANSI(refText)
			}
			refLines := splitTerminalLines(refText)
			for _, bd := range bounds {
				wantSelected := selectCaptureLines(refLines, bd[0], bd[1])
				wantOutput := strings.Join(wantSelected, "\n")

				gotOutput, gotSelected, gotTotal := captureRawLines([]byte(raw), keepANSI, bd[0], bd[1])
				if gotTotal != len(refLines) || gotOutput != wantOutput || len(gotSelected) != len(wantSelected) {
					t.Fatalf("case=%d ansi=%v bounds=%v: got (total=%d, lines=%d, out=%q), want (total=%d, lines=%d, out=%q)",
						ci, keepANSI, bd, gotTotal, len(gotSelected), gotOutput, len(refLines), len(wantSelected), wantOutput)
				}
				for i := range wantSelected {
					if gotSelected[i] != wantSelected[i] {
						t.Fatalf("case=%d ansi=%v line[%d]=%q, want %q", ci, keepANSI, i, gotSelected[i], wantSelected[i])
					}
				}
			}
		}
	}
}

func TestOSCScannerChunkBoundariesAndCSIInterleaving(t *testing.T) {
	stream := []byte(
		"\x1b[32mgreen [bracket] ]\x1b[0m" +
			"\x1b]2;my title\x07" +
			"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\" +
			"\x1b]633;C\x07" +
			"\x1b[1;33mrunning]command\x1b[0m" +
			"\x1b]633;D;42\x07" +
			"\x1b]0;st title\x1b\\",
	)
	for _, chunkSize := range []int{1, 2, 3, 7, 16, 64, len(stream)} {
		var titles []string
		var markers []byte
		var codes []int
		sc := oscScanner{
			onTitle: func(title string) { titles = append(titles, title) },
			onCommand: func(m byte, code *int) {
				markers = append(markers, m)
				if code != nil {
					codes = append(codes, *code)
				} else {
					codes = append(codes, -1)
				}
			},
		}
		for off := 0; off < len(stream); off += chunkSize {
			sc.write(stream[off:min(off+chunkSize, len(stream))])
		}
		if len(titles) != 2 || titles[0] != "my title" || titles[1] != "st title" {
			t.Fatalf("chunkSize=%d titles=%v", chunkSize, titles)
		}
		if len(markers) != 2 || markers[0] != 'C' || markers[1] != 'D' || codes[0] != -1 || codes[1] != 42 {
			t.Fatalf("chunkSize=%d markers=%v codes=%v", chunkSize, markers, codes)
		}
	}
}

func TestCaptureRawLinesFastPathEdgeCases(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	pad := string(buildColorfulTerminalOutput(8192))
	cases := []struct {
		name string
		raw  string
	}{
		{"ascii_with_trailing_ansi_blanks", pad + "\x1b[32m   \x1b[0m\r\n\x1b[0m\t\n"},
		{"multiline_osc", pad + "\x1b]2;line1\nline2\x07after\nfinal\n"},
		{"backspace_across_newline", pad + "abc\n\bdef\nlast\n"},
		{"unclosed_csi_across_newline", pad + "\x1b[31\nstill_csi_m_end\nlast\n"},
		{"eight_bit_c1_and_utf8", pad + "\x9b31mred\x9b0m ✛ 你好\nlast\n"},
	}
	for _, tc := range cases {
		refLines := splitTerminalLines(stripANSI(tc.raw))
		for _, start := range []*int{intPtr(-10), intPtr(-1), intPtr(5)} {
			wantSelected := selectCaptureLines(refLines, start, nil)
			wantOut := strings.Join(wantSelected, "\n")
			gotOut, gotSelected, gotTotal := captureRawLines([]byte(tc.raw), false, start, nil)
			if gotTotal != len(refLines) || gotOut != wantOut || len(gotSelected) != len(wantSelected) {
				t.Fatalf("%s start=%d: got (total=%d, lines=%d, out=%q), want (total=%d, lines=%d, out=%q)",
					tc.name, *start, gotTotal, len(gotSelected), gotOut, len(refLines), len(wantSelected), wantOut)
			}
		}
	}
}

func TestManagerSlotArrayAndSubListConsistency(t *testing.T) {
	m := NewManager(nil)
	s1 := m.newSession(protocol.TerminalInfo{ID: "t1", Slot: 3, Rows: 24, Cols: 80}, &ptyProcess{}, "")
	m.mu.Lock()
	m.sessions[s1.info.ID] = s1
	m.mu.Unlock()
	// Lazy rebuild when sessions map was populated directly.
	if info, ok := m.GetBySlot(3); !ok || info.ID != "t1" {
		t.Fatalf("GetBySlot(3) = (%+v, %v)", info, ok)
	}
	var got []byte
	_, _, detach, err := m.Attach("t1", "sub-a", Subscriber{
		OnOutput: func(_ uint8, data []byte) { got = append(got, data...) },
	})
	if err != nil {
		t.Fatal(err)
	}
	s1.proc.RW = &chunkReader{data: []byte("hello world"), chunkSize: 5}
	m.readLoop(s1)
	if string(got) != "hello world" {
		t.Fatalf("subscriber output = %q", string(got))
	}
	detach()
	if err := m.Kill("t1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.GetBySlot(3); ok {
		t.Fatal("expected slot 3 cleared after Kill")
	}
}

func TestAnswerBookScanFastSkipParity(t *testing.T) {
	stream := []byte(
		"\x1b[32mgreen\x1b[0m" +
			"\x1b]2;title\x07" +
			"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\" +
			"\x1b]633;C\x07" +
			"\x1b[6n" +
			"\x1b[1;33mwarn\x1b[0m" +
			"\x1b[?2026$p" +
			"\x1b]11;?\x07" +
			"\x1b[c" +
			"\x1bZ" +
			"\x1bP+q544e\x1b\\",
	)
	want := []string{"cursor", "mode?2026", "color 11", "device", "device", "capability 544E"}
	for _, chunkSize := range []int{1, 2, 3, 7, 17, len(stream)} {
		var b answerBook
		for off := 0; off < len(stream); off += chunkSize {
			b.scan(stream[off:min(off+chunkSize, len(stream))], nil)
		}
		if len(b.open) != len(want) {
			t.Fatalf("chunkSize=%d open=%d want=%d", chunkSize, len(b.open), len(want))
		}
		for i, w := range want {
			if b.open[i].kind != w {
				t.Fatalf("chunkSize=%d open[%d]=%q want=%q", chunkSize, i, b.open[i].kind, w)
			}
		}
	}
}
