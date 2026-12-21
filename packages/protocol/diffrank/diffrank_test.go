package diffrank

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestHeuristicOrder(t *testing.T) {
	files := []protocol.CheckoutDiffRankFile{
		{Path: "README.md", Additions: 40},
		{Path: "api/service.go", Additions: 30, Deletions: 5},
		{Path: "api/service_test.go", Additions: 50},
		{Path: "api/helpers.go", Additions: 3},
		{Path: "cmd/tool/main.go", Additions: 2},
		{Path: "proto/service.proto", Additions: 8},
		{Path: "web/button.tsx", Additions: 12},
		{Path: "web/__tests__/button.test.tsx", Additions: 20},
		{Path: "e2e/tests/flow_test.go", Additions: 9},
		{Path: "go.sum", Additions: 400, Generated: true},
		{Path: "api/service.pb.go", Additions: 900, Generated: true},
	}
	want := []string{
		"cmd/tool/main.go",
		"api/service.go",
		"api/service_test.go",
		"web/button.tsx",
		"web/__tests__/button.test.tsx",
		"api/helpers.go",
		"proto/service.proto",
		"e2e/tests/flow_test.go",
		"README.md",
		"api/service.pb.go",
		"go.sum",
	}
	if got := Heuristic(files); !slices.Equal(got, want) {
		t.Fatalf("Heuristic =\n%q\nwant\n%q", got, want)
	}
}

func TestCheckPermutation(t *testing.T) {
	paths := []string{"a.go", "b.go", "c.go"}
	if errs := CheckPermutation([]string{"c.go", "a.go", "b.go"}, paths); len(errs) != 0 {
		t.Fatalf("a permutation failed: %v", errs)
	}
	if errs := CheckPermutation([]string{"a.go", "a.go", "x.go"}, paths); len(errs) != 4 {
		t.Fatalf("errors = %v, want a duplicate, an unknown path and two missing", errs)
	}
}

func TestIsTestPath(t *testing.T) {
	for p, want := range map[string]bool{
		"pkg/a/a_test.go":          true,
		"web/a.test.ts":            true,
		"web/a.spec.tsx":           true,
		"web/__tests__/a.tsx":      true,
		"tests/fixtures/data.json": true,
		"pkg/a/a.go":               false,
		"latest/readme.md":         false,
	} {
		if got := IsTestPath(p); got != want {
			t.Errorf("IsTestPath(%q) = %v, want %v", p, got, want)
		}
	}
}
