//go:build !js

package review

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func checkByName(checks []protocol.ReviewCheck, name string) (protocol.ReviewCheck, bool) {
	i := slices.IndexFunc(checks, func(c protocol.ReviewCheck) bool { return c.Name == name })
	if i < 0 {
		return protocol.ReviewCheck{}, false
	}
	return checks[i], true
}

func TestLoadChecksPrecedence(t *testing.T) {
	dir := t.TempDir()
	// Amp's format: name and description in front matter, Amp's severity-default key.
	writeFile(t, dir, ".agents/checks/perf.md", "---\nname: performance\ndescription: Flags common performance anti-patterns\nseverity-default: info\n---\nLook for nested loops over the same collection.\n")
	writeFile(t, dir, ".agents/checks/security.md", "---\nseverity: error\nglobs: \"*.go\"\n---\nAmp security\n")
	// .kaji/checks replaces .agents/checks by name.
	writeFile(t, dir, ".kaji/checks/security.md", "---\nseverity: error\nglobs: [\"api/**\", \"*.sql\"]\nprovider: codex\nmodel: gpt-5\n---\nKaji security\n")
	// kaji.yaml wins over both and over the built-in check.
	writeFile(t, dir, "kaji.yaml", "review:\n  auto_send: true\n  profile:\n    provider: claude\n    mode: plan\n  checks:\n    - name: general\n      description: House rules\n      body: Follow the house rules.\n    - name: docs\n      severity: info\n      globs: docs/**\n      body: Keep the docs current.\n")

	cfg, err := LoadRepoConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AutoSend == nil || !*cfg.AutoSend || cfg.Profile != (protocol.ReviewProfile{Provider: "claude", Mode: "plan"}) {
		t.Fatalf("repo config = %+v", cfg)
	}
	checks, err := LoadChecks(dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range checks {
		names = append(names, c.Name)
	}
	if want := []string{"docs", "general", "performance", "security"}; !slices.Equal(names, want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
	perf, _ := checkByName(checks, "performance")
	if perf.Severity != protocol.ReviewSeverityInfo || perf.Description != "Flags common performance anti-patterns" || perf.Source != ".agents/checks/perf.md" || !strings.HasPrefix(perf.Body, "Look for nested") {
		t.Fatalf("performance = %+v", perf)
	}
	sec, _ := checkByName(checks, "security")
	if sec.Body != "Kaji security" || sec.Source != ".kaji/checks/security.md" || !slices.Equal(sec.Globs, []string{"api/**", "*.sql"}) || sec.Provider != "codex" || sec.Model != "gpt-5" {
		t.Fatalf("security = %+v", sec)
	}
	general, _ := checkByName(checks, "general")
	if general.Body != "Follow the house rules." || general.Source != "kaji.yaml" || general.Severity != protocol.ReviewSeverityWarning {
		t.Fatalf("general = %+v", general)
	}
	docs, _ := checkByName(checks, "docs")
	if !slices.Equal(docs.Globs, []string{"docs/**"}) || docs.Severity != protocol.ReviewSeverityInfo {
		t.Fatalf("docs = %+v", docs)
	}
}

func TestLoadChecksBuiltinAndInvalid(t *testing.T) {
	checks, err := LoadChecks("", RepoConfig{})
	if err != nil || len(checks) != 1 || checks[0].Name != protocol.ReviewDefaultCheck || checks[0].Source != "builtin" {
		t.Fatalf("no checkout = %+v, %v", checks, err)
	}

	dir := t.TempDir()
	writeFile(t, dir, ".kaji/checks/empty.md", "---\nseverity: warning\n---\n")
	writeFile(t, dir, ".kaji/checks/loud.md", "---\nseverity: critical\n---\nBody\n")
	writeFile(t, dir, ".kaji/checks/huge.md", strings.Repeat("x", protocol.ReviewCheckBodyMaxChars+1))
	writeFile(t, dir, ".kaji/checks/glob.md", "---\nglobs: \"[\"\n---\nBody\n")
	writeFile(t, dir, ".kaji/checks/ok.md", "Plain criteria without front matter.\n")
	writeFile(t, dir, ".kaji/checks/notes.txt", "not a check")
	checks, err = LoadChecks(dir, RepoConfig{Checks: []checkMeta{{Name: "bad name!", Body: "x"}}})
	if err == nil {
		t.Fatal("invalid checks reported no error")
	}
	for _, want := range []string{"empty.md", "loud.md", "huge.md", "glob.md", "review.checks[0]"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %s", err, want)
		}
	}
	if len(checks) != 2 {
		t.Fatalf("checks = %+v, want general and ok", checks)
	}
	if ok, found := checkByName(checks, "ok"); !found || ok.Severity != protocol.ReviewSeverityWarning || len(ok.Globs) != 0 {
		t.Fatalf("ok = %+v", ok)
	}
}

func TestLoadChecksCap(t *testing.T) {
	dir := t.TempDir()
	var listed []checkMeta
	for i := range protocol.ReviewChecksMax + 5 {
		listed = append(listed, checkMeta{Name: fmt.Sprintf("c%02d", i), Body: "criteria"})
	}
	checks, err := LoadChecks(dir, RepoConfig{Checks: listed})
	if err == nil || !strings.Contains(err.Error(), "only the first") {
		t.Fatalf("over the cap: err = %v", err)
	}
	if len(checks) != protocol.ReviewChecksMax || checks[0].Name != "c00" {
		t.Fatalf("%d checks, first %q", len(checks), checks[0].Name)
	}
}

func TestAppliesAndSelect(t *testing.T) {
	goOnly := protocol.ReviewCheck{Name: "go", Globs: []string{"*.go"}}
	api := protocol.ReviewCheck{Name: "api", Globs: []string{"api/**"}}
	all := protocol.ReviewCheck{Name: "general"}
	files := []string{"cmd/main.go", "README.md"}
	if !Applies(goOnly, files) {
		t.Fatal("*.go does not cover cmd/main.go")
	}
	if Applies(api, files) {
		t.Fatal("api/** covers files outside api/")
	}
	if !Applies(all, nil) {
		t.Fatal("a check without globs does not apply")
	}
	if !Applies(api, []string{"api/v1/routes.go"}) {
		t.Fatal("api/** does not cover api/v1/routes.go")
	}

	checks := []protocol.ReviewCheck{api, all, goOnly}
	got, err := Select(checks, nil, files)
	if err != nil || len(got) != 2 || got[0].Name != "general" || got[1].Name != "go" {
		t.Fatalf("applicable = %+v, %v", got, err)
	}
	got, err = Select(checks, []string{"api", "api"}, files)
	if err != nil || len(got) != 1 || got[0].Name != "api" {
		t.Fatalf("named = %+v, %v", got, err)
	}
	if _, err := Select(checks, []string{"missing"}, files); err == nil {
		t.Fatal("an unknown check name was accepted")
	}
}
