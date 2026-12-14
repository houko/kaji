//go:build !js

package toolcmd

import (
	"testing"
)

func TestEncodeSendKeys(t *testing.T) {
	if got := encodeSendKeys([]string{"ls -la", "Enter"}, false); got != "ls -la\r" {
		t.Fatalf("tokens: %q", got)
	}
	if got := encodeSendKeys([]string{"C-c", "Escape", "Tab", "BSpace", "Space", "x"}, false); got != "\x03\x1b\t\x7f x" {
		t.Fatalf("control tokens: %q", got)
	}
	if got := encodeSendKeys([]string{"echo", "Enter"}, true); got != "echoEnter" {
		t.Fatalf("literal: %q", got)
	}
}

func TestParseLineNumber(t *testing.T) {
	if n, err := parseLineNumber("--start", " -5 "); err != nil || n != -5 {
		t.Fatalf("parseLineNumber = %d, %v", n, err)
	}
	if _, err := parseLineNumber("--end", "x"); err == nil {
		t.Fatal("non-integers are rejected")
	}
}
