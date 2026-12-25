//go:build !js

package review

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkSelectAndApplies(b *testing.B) {
	checks := []protocol.ReviewCheck{
		DefaultCheck(),
		{Name: "go-errors", Globs: []string{"*.go"}, Body: "check errors"},
		{Name: "go-tests", Globs: []string{"*_test.go"}, Body: "check tests"},
		{Name: "ts-types", Globs: []string{"*.ts", "*.tsx"}, Body: "check types"},
		{Name: "api-routes", Globs: []string{"packages/daemon/server/**", "api/**/*.go"}, Body: "check routes"},
		{Name: "sql-migrations", Globs: []string{"*.sql", "migrations/**"}, Body: "check sql"},
		{Name: "docs", Globs: []string{"*.md", "docs/**"}, Body: "check docs"},
		{Name: "rust", Globs: []string{"*.rs", "crates/**/*.rs"}, Body: "check rust"},
		{Name: "python", Globs: []string{"*.py"}, Body: "check python"},
		{Name: "css", Globs: []string{"*.css", "*.scss"}, Body: "check css"},
		{Name: "yaml", Globs: []string{"*.yaml", "*.yml"}, Body: "check yaml"},
		{Name: "json", Globs: []string{"*.json"}, Body: "check json"},
		{Name: "shell", Globs: []string{"*.sh", "scripts/**"}, Body: "check sh"},
		{Name: "docker", Globs: []string{"Dockerfile*", "*.dockerfile"}, Body: "check docker"},
		{Name: "proto", Globs: []string{"*.proto"}, Body: "check proto"},
		{Name: "graphql", Globs: []string{"*.graphql", "*.gql"}, Body: "check gql"},
		{Name: "terraform", Globs: []string{"*.tf"}, Body: "check tf"},
		{Name: "swift", Globs: []string{"*.swift"}, Body: "check swift"},
		{Name: "kotlin", Globs: []string{"*.kt"}, Body: "check kt"},
		{Name: "frontend-components", Globs: []string{"packages/web/src/components/**/*.tsx"}, Body: "check components"},
	}
	files := make([]string, 500)
	for i := range files {
		switch i % 5 {
		case 0:
			files[i] = fmt.Sprintf("packages/daemon/mod%02d/file%03d.go", i%10, i)
		case 1:
			files[i] = fmt.Sprintf("packages/web/src/pages/page%03d.tsx", i)
		case 2:
			files[i] = fmt.Sprintf("packages/web/src/utils/util%03d.ts", i)
		case 3:
			files[i] = fmt.Sprintf("internal/core/sub%02d/item%03d.txt", i%5, i)
		case 4:
			files[i] = fmt.Sprintf("assets/data/blob%03d.bin", i)
		}
	}
	b.ResetTimer()
	for b.Loop() {
		got, err := Select(checks, nil, files)
		if err != nil || len(got) == 0 {
			b.Fatalf("got=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkLoadChecks(b *testing.B) {
	dir := b.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	write("kaji.yaml", "review:\n  auto_send: true\n  checks:\n    - name: yaml-rule\n      severity: warning\n      globs: \"*.go\"\n      body: Check YAML rule.\n")
	for i := range 8 {
		write(fmt.Sprintf(".agents/checks/agent_%02d.md", i), fmt.Sprintf("---\nseverity: warning\nglobs: [\"*.go\", \"*.ts\"]\n---\nAgent check criteria %d.\n", i))
		write(fmt.Sprintf(".kaji/checks/kaji_%02d.md", i), fmt.Sprintf("---\nseverity: error\nglobs: \"packages/**\"\n---\nKaji check criteria %d.\n", i))
	}
	b.ResetTimer()
	for b.Loop() {
		cfg, err := LoadRepoConfig(dir)
		if err != nil {
			b.Fatal(err)
		}
		checks, err := LoadChecks(dir, cfg)
		if err != nil || len(checks) != 18 {
			b.Fatalf("checks=%d err=%v", len(checks), err)
		}
	}
}

func TestLoadChecksCacheInvalidatesOnEdit(t *testing.T) {
	dir := t.TempDir()
	checkPath := filepath.Join(dir, ".kaji", "checks", "custom.md")
	if err := os.MkdirAll(filepath.Dir(checkPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(checkPath, []byte("---\nseverity: info\n---\nVersion one.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checks, err := LoadChecks(dir, RepoConfig{})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := checkByName(checks, "custom")
	if !ok || c.Body != "Version one." {
		t.Fatalf("got %+v", c)
	}
	// Rewrite check file with different body and severity; cache must reflect immediately.
	if err := os.WriteFile(checkPath, []byte("---\nseverity: error\n---\nVersion two updated.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checks, err = LoadChecks(dir, RepoConfig{})
	if err != nil {
		t.Fatal(err)
	}
	c, ok = checkByName(checks, "custom")
	if !ok || c.Body != "Version two updated." || c.Severity != protocol.ReviewSeverityError {
		t.Fatalf("after update got %+v", c)
	}
	// Adding and deleting a check file must also invalidate the directory scan cache immediately.
	addedPath := filepath.Join(dir, ".kaji", "checks", "added.md")
	if err := os.WriteFile(addedPath, []byte("Added check.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checks, err = LoadChecks(dir, RepoConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := checkByName(checks, "added"); !ok {
		t.Fatalf("added check missing from cached dir scan: %+v", checks)
	}
	if err := os.Remove(addedPath); err != nil {
		t.Fatal(err)
	}
	checks, err = LoadChecks(dir, RepoConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := checkByName(checks, "added"); ok {
		t.Fatalf("removed check still returned from cached dir scan: %+v", checks)
	}
}

func TestSelectIndexParity(t *testing.T) {
	checks := []protocol.ReviewCheck{
		DefaultCheck(),
		{Name: "ext-go", Globs: []string{"*.go"}, Body: "b"},
		{Name: "suffix-test", Globs: []string{"*_test.go"}, Body: "b"},
		{Name: "double-ext", Globs: []string{"*.tar.gz"}, Body: "b"},
		{Name: "prefix-docker", Globs: []string{"Dockerfile*"}, Body: "b"},
		{Name: "dir-prefix", Globs: []string{"api/**"}, Body: "b"},
		{Name: "deep-dir-prefix", Globs: []string{"packages/daemon/server/**"}, Body: "b"},
		{Name: "deep-dir-suffix", Globs: []string{"packages/web/src/components/**/*.tsx"}, Body: "b"},
		{Name: "dir-exact-file", Globs: []string{"README.md"}, Body: "b"},
		{Name: "path-exact", Globs: []string{"pkg/sub/file.go"}, Body: "b"},
		{Name: "dir-suffix", Globs: []string{"pkg/**/*.tsx"}, Body: "b"},
		{Name: "doublestar-complex", Globs: []string{"[a-z]?.go"}, Body: "b"},
		{Name: "non-ascii", Globs: []string{"日本語*"}, Body: "b"},
		{Name: "any", Globs: []string{"**"}, Body: "b"},
		{Name: "miss", Globs: []string{"*.rs", "crates/**/*.rs"}, Body: "b"},
	}
	fileSets := [][]string{
		{"pkg/sub/file.go", "README.md", "Dockerfile.prod", "archive.tar.gz"},
		{"api", "a1.go", "日本語file.txt"},
		{"pkg/web/Button.tsx", "pkg/web/foo_test.go"},
		{"packages/daemon/server"},
		{"packages/daemon/server/http.go", "packages/web/src/pages/Home.tsx"},
		{"packages/web/src/components/ui/Modal.tsx"},
		{"unrelated/data.bin"},
	}
	for _, files := range fileSets {
		got, err := Select(checks, nil, files)
		if err != nil {
			t.Fatalf("Select(%v): %v", files, err)
		}
		var want []protocol.ReviewCheck
		for _, c := range checks {
			if Applies(c, files) {
				want = append(want, c)
			}
		}
		if len(got) != len(want) {
			t.Fatalf("files=%v: got %d checks, want %d", files, len(got), len(want))
		}
		for i := range want {
			if got[i].Name != want[i].Name {
				t.Fatalf("files=%v: got[%d]=%q want %q", files, i, got[i].Name, want[i].Name)
			}
		}
	}
}

func TestLoadChecksCacheInvalidatesOnYAMLAndMissingDirs(t *testing.T) {
	dir := t.TempDir()
	// Prime caches when kaji.yaml and check dirs do not exist.
	cfg, err := LoadRepoConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	checks, err := LoadChecks(dir, cfg)
	if err != nil || len(checks) != 1 {
		t.Fatalf("initial checks=%+v err=%v", checks, err)
	}
	// Create kaji.yaml; LoadRepoConfig and LoadChecks must reflect it immediately.
	yamlPath := filepath.Join(dir, "kaji.yaml")
	if err := os.WriteFile(yamlPath, []byte("review:\n  checks:\n    - name: y1\n      body: First rule.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadRepoConfig(dir)
	if err != nil || len(cfg.Checks) != 1 {
		t.Fatalf("after yaml create: cfg=%+v err=%v", cfg, err)
	}
	checks, err = LoadChecks(dir, cfg)
	if err != nil || len(checks) != 2 {
		t.Fatalf("after yaml create checks=%+v err=%v", checks, err)
	}
	// Create previously missing .kaji/checks dir; negative dir cache must invalidate immediately.
	checkPath := filepath.Join(dir, ".kaji", "checks", "fresh.md")
	if err := os.MkdirAll(filepath.Dir(checkPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(checkPath, []byte("Fresh check.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checks, err = LoadChecks(dir, cfg)
	if err != nil || len(checks) != 3 {
		t.Fatalf("after creating .kaji/checks: checks=%+v err=%v", checks, err)
	}
	// Deleting kaji.yaml must invalidate repo config cache immediately.
	if err := os.Remove(yamlPath); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadRepoConfig(dir)
	if err != nil || len(cfg.Checks) != 0 {
		t.Fatalf("after yaml delete: cfg=%+v err=%v", cfg, err)
	}
}

func TestSmallStringSetSpillToMapParity(t *testing.T) {
	checks := []protocol.ReviewCheck{
		{Name: "ext-45", Globs: []string{"*.e45"}, Body: "b"},
		{Name: "dir-45", Globs: []string{"d45/**"}, Body: "b"},
		{Name: "nested-45", Globs: []string{"d45/sub45/**/*.e45"}, Body: "b"},
		{Name: "miss", Globs: []string{"*.nope", "missing/**"}, Body: "b"},
	}
	files := make([]string, 0, 50)
	for i := range 50 {
		files = append(files, fmt.Sprintf("d%02d/sub%02d/file%02d.e%02d", i, i, i, i))
	}
	got, err := Select(checks, nil, files)
	if err != nil {
		t.Fatal(err)
	}
	var want []protocol.ReviewCheck
	for _, c := range checks {
		if Applies(c, files) {
			want = append(want, c)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("got %d checks, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Name != want[i].Name {
			t.Fatalf("got[%d]=%q want %q", i, got[i].Name, want[i].Name)
		}
	}
}
