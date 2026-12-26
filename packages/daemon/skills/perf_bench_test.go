//go:build !js

package skills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func newBenchSkillsManager(b *testing.B) *Manager {
	b.Helper()
	home := b.TempDir()
	roots := DefaultInstallDirs(home)
	return newManager(b.TempDir(), BundleFS(), func() ([]string, error) { return roots, nil })
}

func BenchmarkStatusNotInstalled(b *testing.B) {
	m := newBenchSkillsManager(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		snap, err := m.Status()
		if err != nil || snap.State != protocol.SkillsStateNotInstalled {
			b.Fatalf("state=%q err=%v", snap.State, err)
		}
	}
}

func BenchmarkStatusUpToDate(b *testing.B) {
	m := newBenchSkillsManager(b)
	if _, err := m.Reconcile(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		snap, err := m.Status()
		if err != nil || snap.State != protocol.SkillsStateUpToDate {
			b.Fatalf("state=%q err=%v", snap.State, err)
		}
	}
}

func BenchmarkAutoUpdateUpToDate(b *testing.B) {
	m := newBenchSkillsManager(b)
	if _, err := m.Reconcile(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		snap, err := m.AutoUpdate()
		if err != nil || snap.State != protocol.SkillsStateUpToDate {
			b.Fatalf("state=%q err=%v", snap.State, err)
		}
	}
}

func TestInstalledSkillCacheFreshness(t *testing.T) {
	home := t.TempDir()
	roots := DefaultInstallDirs(home)
	m := newManager(t.TempDir(), BundleFS(), func() ([]string, error) { return roots, nil })
	if _, err := m.Reconcile(); err != nil {
		t.Fatal(err)
	}
	if snap, err := m.Status(); err != nil || snap.State != protocol.SkillsStateUpToDate {
		t.Fatalf("initial status: state=%q err=%v", snap.State, err)
	}
	target := filepath.Join(roots[0], "kaji", "SKILL.md")
	if err := os.WriteFile(target, []byte("drifted content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if snap, err := m.Status(); err != nil || snap.State != protocol.SkillsStateDrift {
		t.Fatalf("expected drift after file edit, got state=%q err=%v", snap.State, err)
	}
	if snap, err := m.AutoUpdate(); err != nil || snap.State != protocol.SkillsStateUpToDate {
		t.Fatalf("expected up_to_date after AutoUpdate, got state=%q err=%v", snap.State, err)
	}
	// Verify parallel root scan catches drift in every install root individually.
	for ri, root := range roots {
		p := filepath.Join(root, "kaji", "SKILL.md")
		if err := os.WriteFile(p, []byte("drifted root\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if snap, err := m.Status(); err != nil || snap.State != protocol.SkillsStateDrift {
			t.Fatalf("root %d: expected drift, got state=%q err=%v", ri, snap.State, err)
		}
		if snap, err := m.AutoUpdate(); err != nil || snap.State != protocol.SkillsStateUpToDate {
			t.Fatalf("root %d: expected up_to_date, got state=%q err=%v", ri, snap.State, err)
		}
	}
}
