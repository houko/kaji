package terminal

import "testing"

func TestStripANSIEightBitControls(t *testing.T) {
	// A raw 0x9B byte is the 8-bit CSI introducer, while ✛ (U+271B) carries 0x9B as a UTF-8 continuation byte and must survive.
	in := "\x9b31mred\x9b0m ✛ \x1bP1$r0m\x1b\\done\x1b(B"
	if got := stripANSI(in); got != "red ✛ done" {
		t.Fatalf("stripANSI = %q", got)
	}
}
