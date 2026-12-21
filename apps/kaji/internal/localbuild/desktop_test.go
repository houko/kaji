//go:build !js && !ios && !android

package localbuild

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestFirstRollbackVerifiesOriginal(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(t.TempDir(), "original")
	if err := os.WriteFile(original, []byte("first"), 0700); err != nil {
		t.Fatal(err)
	}
	first, err := m.next(Selection{}, Target{ID: "first"}, original)
	if err != nil {
		t.Fatal(err)
	}
	if path, err := m.check(first, first.Previous); err != nil || path != original {
		t.Fatalf("%q: %v", path, err)
	}
	if repeated, err := m.next(first, first.Current, ""); err != nil || repeated != first {
		t.Fatalf("repeated build lost the original rollback target: %+v %v", repeated, err)
	}
	second, err := m.next(first, Target{ID: "second"}, "")
	if err != nil || second.Previous.ID != "first" || second.Base != first.Base {
		t.Fatalf("%+v: %v", second, err)
	}
	if err = os.WriteFile(original, []byte("different"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = m.check(first, first.Previous); err == nil {
		t.Fatal("changed launcher accepted")
	}
}

func TestBadSelectionDoesNotActivate(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.check(Selection{}, Target{ID: "../other"}); err == nil {
		t.Fatal("invalid digest accepted")
	}
	if _, err = m.Build(context.Background(), Target{Repo: t.TempDir(), Revision: "deadbeef"}); err == nil {
		t.Fatal("bad source accepted")
	}
	if got, err := m.Load(); err != nil || got != (Selection{}) {
		t.Fatalf("selected after failed build: %+v %v", got, err)
	}
}

func TestDaemonTargetSelection(t *testing.T) {
	home := t.TempDir()
	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DaemonTarget(Target{ID: "../bad"}); err == nil {
		t.Fatal("invalid daemon digest accepted")
	}
	sel, err := m.LoadDaemonSelection()
	if err != nil || sel.Current.ID != "" || sel.Current.Binary != "" {
		t.Fatalf("empty selection = %+v %v", sel, err)
	}
}
