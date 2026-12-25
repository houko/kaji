//go:build !js

package profiles

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func openBenchManager(b *testing.B, customCount int) *Manager {
	b.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { st.Close() })
	m := NewManager(st)
	if customCount > 0 {
		if _, err := m.SaveProfile(protocol.SessionProfile{
			ID:           "builtin-reviewer",
			Name:         "Code Reviewer",
			Provider:     "claude",
			SystemPrompt: "Custom reviewer prompt.",
		}); err != nil {
			b.Fatal(err)
		}
		for i := 1; i < customCount; i++ {
			if _, err := m.SaveProfile(protocol.SessionProfile{
				Name:         fmt.Sprintf("Custom Profile %d", i),
				Provider:     "demo",
				Mode:         "plan",
				SystemPrompt: "Custom instructions.",
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	return m
}

func BenchmarkListProfilesEmpty(b *testing.B) {
	m := openBenchManager(b, 0)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		list, err := m.ListProfiles()
		if err != nil || len(list) == 0 {
			b.Fatalf("list=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkListProfilesCustom(b *testing.B) {
	m := openBenchManager(b, 10)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		list, err := m.ListProfiles()
		if err != nil || len(list) == 0 {
			b.Fatalf("list=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkFindByID(b *testing.B) {
	m := openBenchManager(b, 10)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		p, err := m.Find("builtin-reviewer")
		if err != nil || p.ID != "builtin-reviewer" {
			b.Fatalf("p=%+v err=%v", p, err)
		}
	}
}

func BenchmarkFindByName(b *testing.B) {
	m := openBenchManager(b, 10)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		p, err := m.Find("code reviewer")
		if err != nil || p.ID != "builtin-reviewer" {
			b.Fatalf("p=%+v err=%v", p, err)
		}
	}
}

func BenchmarkDiscoverSkills(b *testing.B) {
	ws := b.TempDir()
	// Create 20 skills in .agents/skills and 10 duplicates in .claude/skills.
	for i := range 20 {
		dir := filepath.Join(ws, ".agents", "skills", fmt.Sprintf("skill-%02d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		content := fmt.Sprintf("---\nname: skill-%02d\ndescription: Skill description %d for benchmarking.\n---\n\n# Instructions\n\nFollow step 1, step 2, and step 3.\n", i, i)
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
		if i < 10 {
			dupDir := filepath.Join(ws, ".claude", "skills", fmt.Sprintf("skill-%02d", i))
			if err := os.MkdirAll(dupDir, 0o755); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dupDir, "SKILL.md"), []byte(content), 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.Setenv("HOME", b.TempDir())
	m := &Manager{}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		skills := m.DiscoverSkills(ws)
		if len(skills) < 20 {
			b.Fatalf("skills=%d", len(skills))
		}
	}
}
