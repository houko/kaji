package state

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/protocol/diffrank"
)

func TestDiffKinds(t *testing.T) {
	files := []protocol.CheckoutDiffFile{
		{Path: "README.md", Additions: 4},
		{Path: "server/login.go", Additions: 30, Deletions: 6},
		{Path: "server/login.go", Staged: true, Additions: 2},
		{Path: "server/login_test.go", Additions: 50},
		{Path: "go.sum", Generated: true, Additions: 200, Deletions: 180},
		{Path: "docs/logo.png", Status: "added"},
	}
	want := []DiffKind{
		{Kind: diffrank.KindCode, Additions: 32, Deletions: 6},
		{Kind: diffrank.KindTests, Additions: 50},
		{Kind: diffrank.KindGenerated, Additions: 200, Deletions: 180},
		{Kind: diffrank.KindDocuments, Additions: 4},
	}
	if got := DiffKinds(files); !slices.Equal(got, want) {
		t.Errorf("DiffKinds = %+v, want %+v", got, want)
	}
	if got := DiffKinds(files[1:3]); got != nil {
		t.Errorf("a change of code alone is split: %+v", got)
	}
	// A picture has no lines, so it is no second kind.
	if got := DiffKinds([]protocol.CheckoutDiffFile{files[1], files[5]}); got != nil {
		t.Errorf("a file without lines counts as a kind: %+v", got)
	}
}
