//go:build !js

package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestExtraDirs works on files of a further folder by their full paths as on those of the workspace, and still not outside of both.
func TestExtraDirs(t *testing.T) {
	base := t.TempDir()
	root, lib, gone, outside := filepath.Join(base, "shop"), filepath.Join(base, "libs", "money"), filepath.Join(base, "gone", "docs"), filepath.Join(base, "private")
	write := func(dir, rel, text string) string {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(p)
	}
	write(root, "docs/round.md", "Round up.\n")
	round := write(lib, "round.go", "package money // Round up.\n")
	secret := write(outside, "round.key", "Round up.\n")
	s := NewService()
	defer s.Close()
	if _, err := s.Read(root, round); err == nil {
		t.Fatal("a folder that is not the workspace's was read")
	}
	s.SetExtraDirs(func(cwd string) []string {
		if filepath.Clean(cwd) == root {
			return []string{lib, gone}
		}
		return nil
	})

	list, err := s.List(root, "")
	if err != nil || len(list) != 3 {
		t.Fatalf("root: %+v %v", list, err)
	}
	if e := list[1]; e.Name != "money" || e.Path != filepath.ToSlash(lib) || !e.IsDir || !e.Extra {
		t.Fatalf("further folder: %+v", e)
	}
	// Another entry has its name.
	if e := list[2]; e.Name != "docs (gone)" || !e.Extra {
		t.Fatalf("further folder with a name that is taken: %+v", e)
	}
	if list, err = s.List(root, filepath.ToSlash(lib)); err != nil || len(list) != 1 || list[0].Path != round || list[0].Extra {
		t.Fatalf("in the further folder: %+v %v", list, err)
	}
	read, err := s.Read(root, round)
	if err != nil || read.Path != round || read.Content == "" {
		t.Fatalf("read: %+v %v", read, err)
	}
	if v := s.Version(root, round); v.Status != protocol.FileVersionReady || v.Path != round || v.Revision != read.Revision {
		t.Fatalf("version: %+v", v)
	}
	if res := s.Save(root, round, "package money\n", read.Revision); res.Status != protocol.FileSaveWritten || res.Version.Path != round {
		t.Fatalf("save: %+v", res)
	}
	made, err := s.CreateEntry(root, filepath.ToSlash(lib), "tax.go", "file")
	if err != nil || made != filepath.ToSlash(filepath.Join(lib, "tax.go")) {
		t.Fatalf("create: %q %v", made, err)
	}
	if made, err = s.Duplicate(root, made); err != nil || made != filepath.ToSlash(filepath.Join(lib, "tax copy.go")) {
		t.Fatalf("duplicate: %q %v", made, err)
	}
	if err := s.Rename(root, made, "docs/tax.go"); err != nil {
		t.Fatalf("move into the workspace: %v", err)
	}
	if err := s.Delete(root, filepath.ToSlash(filepath.Join(lib, "tax.go"))); err != nil {
		t.Fatalf("delete: %v", err)
	}
	add, err := s.AddFile(root, round, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := add.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	if name, err := add.Finish(); err != nil || name != filepath.ToSlash(filepath.Join(lib, "round (2).go")) {
		t.Fatalf("add: %q %v", name, err)
	}
	if name, err := s.AddFolder(root, filepath.ToSlash(filepath.Join(lib, "rates"))); err != nil || name != filepath.ToSlash(filepath.Join(lib, "rates")) {
		t.Fatalf("add folder: %q %v", name, err)
	}

	found, err := s.Search(root, "round", 10)
	if err != nil || len(found) != 3 {
		t.Fatalf("search: %+v %v", found, err)
	}
	paths := map[string]bool{}
	for _, e := range found {
		paths[e.Path] = true
	}
	if !paths["docs/round.md"] || !paths[round] {
		t.Fatalf("search: %v", paths)
	}
	if hits := s.SuggestDirectories(root, "round.go", 10); len(hits) != 1 || hits[0].Path != round {
		t.Fatalf("suggestions: %+v", hits)
	}
	write(lib, "round.go", "package money // Round up.\n")
	text, err := s.ContentSearch(context.Background(), root, protocol.FileContentSearchRequest{Query: "Round up"})
	if err != nil || len(text.Matches) != 2 || text.Matches[0].Path != "docs/round.md" || text.Matches[1].Path != round {
		t.Fatalf("text search: %+v %v", text, err)
	}

	for what, err := range map[string]error{
		"read outside":              second(s.Read(root, secret)),
		"move outside":              s.Rename(root, round, filepath.ToSlash(filepath.Join(outside, "round.go"))),
		"climb out":                 second(s.Read(root, filepath.ToSlash(lib)+"/../../private/round.key")),
		"delete the folder":         s.Delete(root, filepath.ToSlash(lib)),
		"rename the folder":         s.Rename(root, filepath.ToSlash(lib), "money"),
		"duplicate the folder":      second(s.Duplicate(root, filepath.ToSlash(lib))),
		"read of another workspace": second(s.Read(outside, round)),
	} {
		if err == nil {
			t.Errorf("%s was allowed", what)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestTrashInAFurtherFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	root, lib := t.TempDir(), t.TempDir()
	s := NewService()
	s.SetExtraDirs(func(string) []string { return []string{lib} })
	kept := filepath.Join(lib, "round.go")
	writeFile(t, kept, "package money\n")
	if res, err := s.Trash(root, filepath.ToSlash(lib)); err == nil {
		t.Fatalf("the folder itself went to the trash: %+v", res)
	}
	res, err := s.Trash(root, filepath.ToSlash(kept))
	if err != nil || !res.Deleted || res.UndoID == "" {
		t.Fatalf("trash = %+v %v", res, err)
	}
	if err := s.RestoreTrashed(root, res.UndoID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(kept); string(b) != "package money\n" {
		t.Fatalf("restored file holds %q", b)
	}
}
