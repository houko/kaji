//go:build !js

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIInstallsSkillsFromARepository(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	d := startCLIDaemon(t)
	repo := filepath.Join(t.TempDir(), "office")
	for _, name := range []string{"tables", "notes"} {
		dir := filepath.Join(repo, "skills", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: Work with "+name+"\n---\nSteps for "+name+".\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "Start"}} {
		testGit(t, repo, args...)
	}
	run := func(args ...string) string {
		t.Helper()
		return runCLICapture(t, d.Addr(), append([]string{"skill"}, args...)...)
	}
	installed := func(name string) bool {
		_, err := os.Stat(filepath.Join(home, ".claude", "skills", name, "SKILL.md"))
		return err == nil
	}

	if out := run("add", repo); !strings.Contains(out, "Work with tables") || !strings.Contains(out, "Steps for notes.") || installed("tables") {
		t.Fatalf("add without a name:\n%s", out)
	}
	var list []protocol.RepositorySkill
	if err := json.Unmarshal([]byte(run("add", repo, "tables", "--yes")), &list); err != nil || len(list) != 1 || list[0].Name != "tables" || len(list[0].Commit) != 40 || !installed("tables") || installed("notes") {
		t.Fatalf("add = %+v, %v", list, err)
	}
	if out := run("added"); !strings.Contains(out, "tables") || strings.Contains(out, "notes") {
		t.Fatalf("added:\n%s", out)
	}
	if out := run("remove", "tables", "--yes"); strings.Contains(out, "tables") || installed("tables") {
		t.Fatalf("remove:\n%s", out)
	}
}
