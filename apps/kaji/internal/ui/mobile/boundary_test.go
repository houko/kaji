package mobile

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The phone's shell stays a leaf: only the shell that picks a layout knows it, and what both layouts share knows neither. The files are parsed one by one, so those of every platform count.
func TestImportBoundaries(t *testing.T) {
	const app, ui = "github.com/yldm-ai/kaji/apps/kaji", "github.com/yldm-ai/kaji/apps/kaji/internal/ui/"
	var layouts []string
	for _, name := range []string{"screens", "sidebar", "workspace", "mobile", "desktop", "phone", "shell", "studio"} {
		layouts = append(layouts, ui+name)
	}
	// in reports whether pkg is parent or lies in it.
	in := func(pkg, parent string) bool { return pkg == parent || strings.HasPrefix(pkg, parent+"/") }

	root := filepath.Join("..", "..", "..")
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := app + "/" + filepath.ToSlash(rel)
		seen[pkg] = true
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			// Cross-layout tests compare the same interaction on two surfaces.
			if !strings.HasSuffix(path, "_test.go") && !in(pkg, app+"/internal/uitest") {
				if in(imported, ui+"desktop") && !in(pkg, ui+"desktop") && pkg != ui+"shell" {
					t.Errorf("%s imports desktop presentation %s outside the layout selector", path, imported)
				}
				if in(pkg, ui+"desktop") && (in(imported, ui+"phone") || in(imported, ui+"shell")) {
					t.Errorf("%s imports %s from the desktop layout", path, imported)
				}
			}
			if in(imported, ui+"mobile") && !in(pkg, ui+"mobile") && !(pkg == ui+"shell" && imported == ui+"mobile") {
				t.Errorf("%s imports the phone's shell, which only internal/ui/shell may", path)
			}
			if in(pkg, ui+"mobile") && (in(imported, ui+"shell") || in(imported, ui+"studio") || imported == ui+"modals") {
				t.Errorf("%s imports desktop entry point %s", path, imported)
			}
			if pkg == ui+"mobile" && (imported == ui+"screens" || imported == ui+"sidebar" || imported == ui+"workspace") {
				t.Errorf("%s must route to a mobile page, got %s", path, imported)
			}
			if in(pkg, ui+"hostview") && slices.ContainsFunc(layouts, func(l string) bool { return in(imported, l) }) {
				t.Errorf("%s imports %s, but hostview is shared by the layouts and may know none", path, imported)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mobile", "mobile/pages", "mobile/spaces", "mobile/thread", "desktop/screens", "desktop/sidebar", "desktop/workspace", "phone/sheets", "shell", "hostview"} {
		if !seen[ui+name] {
			t.Errorf("found no files of internal/ui/%s, so the test checks nothing", name)
		}
	}
}
