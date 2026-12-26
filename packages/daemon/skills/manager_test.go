//go:build !js

package skills

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func testBundle() fstest.MapFS {
	return fstest.MapFS{
		"alpha/SKILL.md":       {Data: []byte("---\nname: alpha\ndescription: Alpha skill\n---\nbody a\n")},
		"alpha/refs/notes.md":  {Data: []byte("notes\n")},
		"beta/SKILL.md":        {Data: []byte("---\nname: beta\ndescription: \"Beta skill\"\n---\nbody b\n")},
		"gamma/SKILL.md":       {Data: []byte("---\nname: gamma\n---\nbody g\n")},
		"gamma/scripts/run.sh": {Data: []byte("echo run\n")},
	}
}

func newTestManager(t *testing.T, bundle fstest.MapFS) (*Manager, []string) {
	t.Helper()
	home := t.TempDir()
	roots := DefaultInstallDirs(home)
	return newManager(t.TempDir(), bundle, func() ([]string, error) { return roots, nil }), roots
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStatusNotInstalledListsCatalog(t *testing.T) {
	m, _ := newTestManager(t, testBundle())
	snap, err := m.Status()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != protocol.SkillsStateNotInstalled {
		t.Fatalf("state = %q", snap.State)
	}
	if len(snap.Ops) != 3 || snap.Ops[0].Kind != protocol.SkillOpAdd {
		t.Fatalf("ops = %+v", snap.Ops)
	}
	if snap.Selection.Mode != protocol.SkillSelectionAll {
		t.Fatalf("default selection = %+v", snap.Selection)
	}
	if snap.Catalog[0].Description != "Alpha skill" || snap.Catalog[1].Description != "Beta skill" || snap.Catalog[2].Description != "" {
		t.Fatalf("catalog = %+v", snap.Catalog)
	}
}

func TestReconcileInstallsEverySkillIntoEveryRoot(t *testing.T) {
	m, roots := newTestManager(t, testBundle())
	snap, err := m.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != protocol.SkillsStateUpToDate || len(snap.Ops) != 0 {
		t.Fatalf("snap = %+v", snap)
	}
	for _, root := range roots {
		if got := readFile(t, filepath.Join(root, "alpha", "refs", "notes.md")); got != "notes\n" {
			t.Fatalf("%s: %q", root, got)
		}
		if readManagedManifest(filepath.Join(root, "gamma")) == nil {
			t.Fatalf("%s: gamma has no managed manifest", root)
		}
	}
}

func TestAutoUpdateRepairsDriftButNeverInstallsFresh(t *testing.T) {
	m, roots := newTestManager(t, testBundle())
	snap, err := m.AutoUpdate()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != protocol.SkillsStateNotInstalled {
		t.Fatalf("auto update installed into an empty home: %+v", snap)
	}
	if _, err := m.Reconcile(); err != nil {
		t.Fatal(err)
	}
	edited := filepath.Join(roots[1], "beta", "SKILL.md")
	if err := os.WriteFile(edited, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err = m.AutoUpdate()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != protocol.SkillsStateUpToDate {
		t.Fatalf("state after repair = %q (%+v)", snap.State, snap.Ops)
	}
	if got := readFile(t, edited); got != "---\nname: beta\ndescription: \"Beta skill\"\n---\nbody b\n" {
		t.Fatalf("beta not repaired: %q", got)
	}
}

func TestSyncRemovesRetiredFilesButKeepsUserEdits(t *testing.T) {
	bundle := testBundle()
	m, roots := newTestManager(t, bundle)
	if _, err := m.Reconcile(); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(roots[0], "gamma", "mine.txt")
	if err := os.WriteFile(userFile, []byte("user"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The next release drops gamma's script.
	delete(bundle, "gamma/scripts/run.sh")
	if _, err := m.Reconcile(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(roots[0], "gamma", "scripts")); !os.IsNotExist(err) {
		t.Fatalf("retired script directory still present: %v", err)
	}
	if readFile(t, userFile) != "user" {
		t.Fatal("user file was touched")
	}
}

func TestSaveRequiresConfirmationBeforeDeleting(t *testing.T) {
	m, roots := newTestManager(t, testBundle())
	if _, err := m.Reconcile(); err != nil {
		t.Fatal(err)
	}
	custom := protocol.AgentSkillSelection{Mode: protocol.SkillSelectionCustom, Skills: []string{"beta", "alpha", "alpha"}}
	snap, err := m.Save(protocol.AgentSkillsSaveRequest{Selection: custom})
	if err != nil {
		t.Fatal(err)
	}
	if snap.ConfirmationRequired == nil || len(snap.ConfirmationRequired.Removals) != 1 || snap.ConfirmationRequired.Removals[0] != "gamma" {
		t.Fatalf("confirmation = %+v", snap.ConfirmationRequired)
	}
	if snap.Selection.Mode != protocol.SkillSelectionAll {
		t.Fatalf("unconfirmed save changed the selection: %+v", snap.Selection)
	}
	if _, err := os.Stat(filepath.Join(roots[2], "gamma")); err != nil {
		t.Fatalf("unconfirmed save deleted gamma: %v", err)
	}

	snap, err = m.Save(protocol.AgentSkillsSaveRequest{Selection: custom, ConfirmedRemovals: []string{"gamma"}})
	if err != nil {
		t.Fatal(err)
	}
	if snap.ConfirmationRequired != nil || snap.State != protocol.SkillsStateUpToDate {
		t.Fatalf("snap = %+v", snap)
	}
	if got := snap.Selection.Skills; len(got) != 2 || got[0] != "alpha" || got[1] != "beta" {
		t.Fatalf("selection = %+v", snap.Selection)
	}
	for _, root := range roots {
		if _, err := os.Stat(filepath.Join(root, "gamma")); !os.IsNotExist(err) {
			t.Fatalf("gamma still in %s", root)
		}
	}
	// The selection persists across managers.
	again := newManager(m.stateDir, testBundle(), m.roots)
	st, err := again.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Selection.Mode != protocol.SkillSelectionCustom || len(st.Ops) != 0 {
		t.Fatalf("reloaded status = %+v", st)
	}
}

func TestSaveRollsBackWhenARootIsUnwritable(t *testing.T) {
	m, roots := newTestManager(t, testBundle())
	if _, err := m.Save(protocol.AgentSkillsSaveRequest{Selection: protocol.AgentSkillSelection{Mode: protocol.SkillSelectionCustom, Skills: []string{"alpha"}}}); err != nil {
		t.Fatal(err)
	}
	// Block the third root for beta with a symlinked file inside its target, which syncSkill refuses to write through.
	betaDir := filepath.Join(roots[2], "beta")
	if err := os.MkdirAll(betaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "elsewhere"), filepath.Join(betaDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	_, err := m.Save(protocol.AgentSkillsSaveRequest{Selection: protocol.AgentSkillSelection{Mode: protocol.SkillSelectionAll}})
	if err == nil {
		t.Fatal("save through a symlink succeeded")
	}
	for _, root := range roots[:2] {
		if _, err := os.Stat(filepath.Join(root, "beta")); !os.IsNotExist(err) {
			t.Fatalf("rollback left beta in %s", root)
		}
	}
	if _, err := os.Lstat(filepath.Join(betaDir, "SKILL.md")); err != nil {
		t.Fatalf("rollback did not restore the pre-existing directory: %v", err)
	}
	st, err := m.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Selection.Mode != protocol.SkillSelectionCustom {
		t.Fatalf("failed save persisted its selection: %+v", st.Selection)
	}
	entries, _ := os.ReadDir(txnRoot(m.stateDir))
	if len(entries) != 0 {
		t.Fatalf("transaction backups left behind: %d", len(entries))
	}
}

func TestRecoverRollsBackInterruptedSave(t *testing.T) {
	m, roots := newTestManager(t, testBundle())
	if _, err := m.Reconcile(); err != nil {
		t.Fatal(err)
	}
	txn, err := beginTransaction(m.stateDir, roots, []string{"alpha"})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a daemon that died after deleting alpha but before committing.
	if err := removeSkill("alpha", roots); err != nil {
		t.Fatal(err)
	}
	_ = txn
	st, err := m.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.State != protocol.SkillsStateUpToDate {
		t.Fatalf("interrupted save was not rolled back: %+v", st)
	}
}

func TestUninstallRemovesEverythingAndKeepsSelection(t *testing.T) {
	m, roots := newTestManager(t, testBundle())
	if _, err := m.Reconcile(); err != nil {
		t.Fatal(err)
	}
	snap, err := m.Uninstall()
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != protocol.SkillsStateNotInstalled || len(snap.Installed) != 0 {
		t.Fatalf("snap = %+v", snap)
	}
	for _, root := range roots {
		entries, _ := os.ReadDir(root)
		if len(entries) != 0 {
			t.Fatalf("%s not empty", root)
		}
	}
}

func TestEmbeddedBundleShipsKajiSkills(t *testing.T) {
	names := listBundled(BundleFS())
	want := []string{"kaji", "kaji-advisor", "kaji-committee", "kaji-handoff", "kaji-help", "kaji-plugin"}
	if len(names) != len(want) {
		t.Fatalf("bundle = %v", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("bundle = %v", names)
		}
	}
	for _, sk := range catalog(BundleFS()) {
		if sk.Description == "" {
			t.Fatalf("%s has no description", sk.Name)
		}
	}
}

func TestSaveIsNotUndoneWhenItsBackupStays(t *testing.T) {
	m, roots := newTestManager(t, testBundle())
	if _, err := m.Reconcile(); err != nil {
		t.Fatal(err)
	}
	txn, err := beginTransaction(m.stateDir, roots, []string{"alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if err := removeSkill("alpha", roots); err != nil {
		t.Fatal(err)
	}
	// The daemon dies, or the disk refuses, while the backup of the finished save is deleted.
	backup := filepath.Join(txn.dir, "backup")
	if err := os.Chmod(backup, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := txn.commit(); err == nil {
		t.Skip("the backup could be deleted without write permission")
	}
	if err := os.Chmod(backup, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := recoverTransactions(m.stateDir); err != nil {
		t.Fatal(err)
	}
	for _, root := range roots {
		if _, err := os.Stat(filepath.Join(root, "alpha")); !os.IsNotExist(err) {
			t.Errorf("the removed skill is back in %s: %v", root, err)
		}
	}
	if entries, _ := os.ReadDir(txnRoot(m.stateDir)); len(entries) != 0 {
		t.Fatalf("the backup was not discarded: %d left", len(entries))
	}
}
