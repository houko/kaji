//go:build !js

package cmdutil

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMatchAgent(t *testing.T) {
	list := []protocol.AgentSnapshot{
		{ID: "ag-abc12345", Title: "Fix login"},
		{ID: "ag-abd99999", Title: "Docs"},
	}
	if a, err := matchAgent(list, "abc"); err != nil || a.ID != "ag-abc12345" {
		t.Fatalf("prefix without ag-: %v %v", a.ID, err)
	}
	if a, err := matchAgent(list, "fix login"); err != nil || a.ID != "ag-abc12345" {
		t.Fatalf("title: %v %v", a.ID, err)
	}
	if _, err := matchAgent(list, "ab"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguity, got %v", err)
	}
	if _, err := matchAgent(list, "zzz"); err == nil {
		t.Fatal("expected not found")
	}
}
