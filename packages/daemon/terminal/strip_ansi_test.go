package terminal

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func refStripANSI(s string) string {
	s = ansi.Strip(s)
	if !strings.ContainsAny(s, "\r\b") {
		return s
	}
	out := make([]rune, 0, len(s))
	for _, r := range s {
		switch r {
		case '\r':
		case '\b':
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, r)
		}
	}
	return string(out)
}

func TestStripANSIEightBitControls(t *testing.T) {
	// A raw 0x9B byte is the 8-bit CSI introducer, while ✛ (U+271B) carries 0x9B as a UTF-8 continuation byte and must survive.
	in := "\x9b31mred\x9b0m ✛ \x1bP1$r0m\x1b\\done\x1b(B"
	if got := stripANSI(in); got != "red ✛ done" {
		t.Fatalf("stripANSI = %q", got)
	}
}

func TestStripANSIMatchesReference(t *testing.T) {
	cases := []string{
		"",
		"plain ascii text\nline 2\tindented",
		"你好世界 ✛ 🚀 emoji UTF-8",
		"\x1b[32mgreen\x1b[0m\r\n\x1b[1;38;5;200mbold\x1b[0m",
		"\x1b]2;title\x07text\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\",
		"abc\bd\r\n你好\b世界\r",
		"\x9b31mred\x9b0m ✛ \x1bP1$r0m\x1b\\done\x1b(B",
		"partial \x1b[123",
		"osc interrupted \x1b]2;foo\x18bar",
		"\x1b[?25lhidden\x1b[?25h",
		string(buildColorfulTerminalOutput(8192)),
	}
	for i, tc := range cases {
		got := stripANSI(tc)
		want := refStripANSI(tc)
		if got != want {
			t.Fatalf("case %d mismatch:\n got %q\nwant %q", i, got, want)
		}
	}
}

func TestScrollbackRingExactSemantics(t *testing.T) {
	var ring scrollbackRing
	var ref bytes.Buffer
	chunk := make([]byte, 13777)
	for i := range chunk {
		chunk[i] = byte('a' + (i % 26))
	}
	for round := 0; round < 40; round++ {
		chunk[0] = byte('A' + (round % 26))
		ring.Write(chunk)
		ref.Write(chunk)
		if ref.Len() > maxScrollbackBytes {
			ref.Next(ref.Len() - maxScrollbackBytes)
		}
		if ring.Len() != ref.Len() {
			t.Fatalf("round %d len=%d want %d", round, ring.Len(), ref.Len())
		}
		if !bytes.Equal(ring.Bytes(), ref.Bytes()) {
			t.Fatalf("round %d bytes mismatch", round)
		}
		if ring.String() != ref.String() {
			t.Fatalf("round %d string mismatch", round)
		}
	}
	// Oversized single write > maxScrollbackBytes.
	huge := bytes.Repeat([]byte("0123456789"), maxScrollbackBytes/10+500)
	ring.Write(huge)
	want := huge[len(huge)-maxScrollbackBytes:]
	if !bytes.Equal(ring.Bytes(), want) || ring.String() != string(want) {
		t.Fatal("oversized write mismatch")
	}
}
