//go:build !js

package cmdutil

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMatchSession(t *testing.T) {
	list := []protocol.SessionSnapshot{
		{ID: "se-abc12345", Title: "Fix login"},
		{ID: "se-abd99999", Title: "Docs"},
	}
	if a, err := matchSession(list, "abc"); err != nil || a.ID != "se-abc12345" {
		t.Fatalf("prefix without se-: %v %v", a.ID, err)
	}
	if a, err := matchSession(list, "fix login"); err != nil || a.ID != "se-abc12345" {
		t.Fatalf("title: %v %v", a.ID, err)
	}
	if _, err := matchSession(list, "ab"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguity, got %v", err)
	}
	if _, err := matchSession(list, "zzz"); err == nil {
		t.Fatal("expected not found")
	}
}
