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

func TestHeuristicNoTestsAndMultiTestPairing(t *testing.T) {
	noTests := []protocol.CheckoutDiffRankFile{
		{Path: "README.md", Additions: 100},
		{Path: "pkg/b.go", Additions: 10},
		{Path: "pkg/a.go", Additions: 30},
		{Path: "cmd/main.go", Additions: 5},
		{Path: "gen.pb.go", Additions: 500, Generated: true},
	}
	wantNoTests := []string{"cmd/main.go", "pkg/a.go", "pkg/b.go", "README.md", "gen.pb.go"}
	if got := Heuristic(noTests); !slices.Equal(got, wantNoTests) {
		t.Fatalf("no-tests Heuristic = %q, want %q", got, wantNoTests)
	}

	multi := []protocol.CheckoutDiffRankFile{
		{Path: "pkg/foo.go", Additions: 20},
		{Path: "pkg/foo_test.go", Additions: 15},
		{Path: "pkg/foo.spec.go", Additions: 40},
		{Path: "tests/foo.go", Additions: 5},
		{Path: "pkg/unmatched_test.go", Additions: 10},
	}
	wantMulti := []string{
		"pkg/foo.go",
		"pkg/foo.spec.go",
		"pkg/foo_test.go",
		"tests/foo.go",
		"pkg/unmatched_test.go",
	}
	if got := Heuristic(multi); !slices.Equal(got, wantMulti) {
		t.Fatalf("multi-test Heuristic = %q, want %q", got, wantMulti)
	}
}

func TestHeuristicDuplicateBaseSameDirAndStability(t *testing.T) {
	files := []protocol.CheckoutDiffRankFile{
		{Path: "pkg/a/util.go", Additions: 100},
		{Path: "pkg/b/util.go", Additions: 20},
		{Path: "pkg/c/util.go", Additions: 20},
		{Path: "pkg/b/util_test.go", Additions: 5},
		{Path: "pkg/d/util_test.go", Additions: 5},
	}
	// pkg/b/util_test.go must pair with same-dir pkg/b/util.go,
	// while pkg/d/util_test.go (no source in pkg/d) falls back to first util.go (pkg/a/util.go).
	want := []string{
		"pkg/a/util.go",
		"pkg/d/util_test.go",
		"pkg/b/util.go",
		"pkg/b/util_test.go",
		"pkg/c/util.go",
	}
	if got := Heuristic(files); !slices.Equal(got, want) {
		t.Fatalf("duplicate-base Heuristic =\n%q\nwant\n%q", got, want)
	}
}

func TestKindOf(t *testing.T) {
	for p, want := range map[string]Kind{
		"cmd/kaji/main.go":             KindCode,
		"api/user.proto":               KindCode,
		"web/app.config.ts":            KindCode,
		"internal/login/login_test.go": KindTests,
		"web/login.spec.ts":            KindTests,
		"tests/fixtures/user.json":     KindTests,
		"README.md":                    KindDocuments,
		"docs/setup/linux.html":        KindDocuments,
	} {
		if got := KindOf(p, false); got != want {
			t.Errorf("KindOf(%q) = %d, want %d", p, got, want)
		}
		if got := KindOf(p, true); got != KindGenerated {
			t.Errorf("KindOf(%q) of a generated file = %d, want %d", p, got, KindGenerated)
		}
	}
}
