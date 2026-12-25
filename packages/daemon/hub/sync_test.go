package hub

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// writeTree writes files, given by slash-separated path, below a new directory.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSyncDeleteReplacesRenamedAndRetypedFiles(t *testing.T) {
	for name, tc := range map[string]struct{ src, dst map[string]string }{
		"case of a file":     {map[string]string{"Readme.md": "r"}, map[string]string{"README.md": "r"}},
		"case of a folder":   {map[string]string{"docs/a": "a"}, map[string]string{"Docs/a": "a"}},
		"file to folder":     {map[string]string{"a": "a", "lib/x": "x"}, map[string]string{"lib": "l", "zextra": "z"}},
		"folder to file":     {map[string]string{"x": "x"}, map[string]string{"x/y/z": "z"}},
		"case and file type": {map[string]string{"Lib": "l"}, map[string]string{"lib/x": "x"}},
	} {
		src, dst := writeTree(t, tc.src), writeTree(t, tc.dst)
		if res, err := syncLocal(t, src, dst); err != nil || len(res.Copied) != len(tc.src) || len(res.Deleted) != len(tc.dst) {
			t.Errorf("%s: %+v %v", name, res, err)
		}
		if got := readTree(t, dst); !maps.Equal(got, tc.src) {
			t.Errorf("%s: target = %v, want %v", name, got, tc.src)
		}
		if res, err := syncLocal(t, src, dst); err != nil || res.Skipped != len(tc.src) {
			t.Errorf("%s: a second sync found changes: %+v %v", name, res, err)
		}
	}
}

func TestSyncRefusesToReplaceAFolderInUse(t *testing.T) {
	src, files := writeTree(t, map[string]string{"a": "new", "x": "x"}), map[string]string{"a": "old", "x/y": "y", "x/.git": "g"}
	dst := writeTree(t, files)
	if _, err := syncLocal(t, src, dst); err == nil || !strings.Contains(err.Error(), "x is a file in the source") {
		t.Errorf("folder with .git: %v", err)
	}
	for _, dirs := range [][2]string{{src, dst}, {dst, src}} {
		if _, err := NewManager(nil).SyncDirectory(protocol.DirectorySyncRequest{SourceDir: dirs[0], TargetDir: dirs[1]}); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
			t.Errorf("without deletions: %v", err)
		}
	}
	if got := readTree(t, dst); !maps.Equal(got, files) {
		t.Errorf("a refused sync changed the target: %v", got)
	}
}

func TestSyncNeverWritesThroughLinksOfTheTarget(t *testing.T) {
	src := writeTree(t, map[string]string{"docs/a": "new", "f": "new", "g": "g"})
	outside := writeTree(t, map[string]string{"a": "old", "f": "old"})
	dst := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dst, "docs")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(outside, "f"), filepath.Join(dst, "f")); err != nil {
		t.Fatal(err)
	}
	res, err := syncLocal(t, src, dst)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Copied, []string{"g"}) || !slices.Equal(res.LeftOut, []string{"docs/a", "f"}) || len(res.Deleted)+len(res.Updated) != 0 {
		t.Errorf("result = %+v", res)
	}
	// Another Kaji may ask for it all the same.
	for _, rel := range []string{"docs/a", "f"} {
		if _, err := NewManager(nil).ApplySyncBatch(protocol.DirSyncApplyRequest{Dir: dst, Files: []protocol.DirSyncFilePayload{{RelPath: "early"}, {RelPath: rel}}}); err == nil {
			t.Errorf("%s was written through a link", rel)
		}
		if _, err := NewManager(nil).ApplySyncBatch(protocol.DirSyncApplyRequest{Dir: dst, DeletePaths: []string{rel}}); err == nil {
			t.Errorf("%s was deleted through a link", rel)
		}
	}
	if got, want := readTree(t, outside), map[string]string{"a": "old", "f": "old"}; !maps.Equal(got, want) {
		t.Errorf("files outside the target = %v", got)
	}
	if _, err := os.Lstat(filepath.Join(dst, "early")); !os.IsNotExist(err) {
		t.Errorf("a refused batch wrote a file: %v", err)
	}
}

func TestPlanSyncOnADiskThatIgnoresCase(t *testing.T) {
	files := func(names ...string) (out []protocol.DirSyncFileMeta) {
		for _, n := range names {
			path, hash, _ := strings.Cut(n, "=")
			out = append(out, protocol.DirSyncFileMeta{RelPath: path, SHA256: hash})
		}
		return out
	}
	for name, tc := range map[string]struct {
		from, to                          protocol.DirSyncManifestResponse
		keep                              bool
		copied, updated, deleted, leftOut []string
	}{
		"two source files in one place": {
			from:    protocol.DirSyncManifestResponse{Files: files("A=1", "a=2", "Lib=1", "lib/x=1")},
			to:      protocol.DirSyncManifestResponse{Files: files("a=2", "old=1")},
			copied:  []string{"Lib"},
			deleted: []string{"old"},
			leftOut: []string{"A", "lib/x"},
		},
		"a link under another spelling": {
			from:    protocol.DirSyncManifestResponse{Files: files("docs/a=1")},
			to:      protocol.DirSyncManifestResponse{LeftOut: []string{"Docs"}},
			leftOut: []string{"docs/a"},
		},
		"below a link of the source": {
			from: protocol.DirSyncManifestResponse{LeftOut: []string{"Dir"}},
			to:   protocol.DirSyncManifestResponse{Files: files("dir/mine=1")},
		},
		"without deletions": {
			from:    protocol.DirSyncManifestResponse{Files: files("Readme=1", "Same=1")},
			to:      protocol.DirSyncManifestResponse{Files: files("README=2", "SAME=1")},
			keep:    true,
			updated: []string{"Readme"},
		},
		// The folder keeps its name because of what stays in it, so its files are not under another spelling.
		"a renamed folder that has to stay": {
			from:    protocol.DirSyncManifestResponse{Files: files("Docs/a=1", "Docs/b=1", "Docs/In/c=1")},
			to:      protocol.DirSyncManifestResponse{Files: files("docs/a=1", "docs/b=2", "docs/in/c=1", "docs/old=1"), LeftOut: []string{"docs/node_modules"}},
			copied:  []string{"Docs/In/c"},
			updated: []string{"Docs/b"},
			deleted: []string{"docs/in/c", "docs/old"},
		},
	} {
		tc.to.FoldsCase = true
		var res protocol.DirectorySyncResult
		if _, _, err := planSync(tc.from, tc.to, !tc.keep, &res); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !slices.Equal(res.Copied, tc.copied) || !slices.Equal(res.Updated, tc.updated) || !slices.Equal(res.Deleted, tc.deleted) || !slices.Equal(res.LeftOut, tc.leftOut) {
			t.Errorf("%s: %+v", name, res)
		}
	}
}

func TestPlanSyncOnADiskThatIgnoresHowLettersAreComposed(t *testing.T) {
	const composed, decomposed = "caf\u00e9", "cafe\u0301"
	man := func(folds bool, paths ...string) protocol.DirSyncManifestResponse {
		out := protocol.DirSyncManifestResponse{FoldsCase: folds, FoldsForm: true}
		for _, p := range paths {
			out.Files = append(out.Files, protocol.DirSyncFileMeta{RelPath: p, SHA256: "of " + p})
		}
		return out
	}
	plan := func(from, to protocol.DirSyncManifestResponse, deleteExtra bool) (protocol.DirectorySyncResult, error) {
		var res protocol.DirectorySyncResult
		_, _, err := planSync(from, to, deleteExtra, &res)
		return res, err
	}
	for _, folds := range []bool{true, false} {
		if res, err := plan(man(folds, composed+".txt"), man(folds, decomposed+".txt"), false); err != nil || len(res.Updated) != 1 || len(res.Copied) != 0 {
			t.Errorf("the same file: %+v %v", res, err)
		}
		if res, err := plan(man(folds, "a", composed+"/x"), man(folds, decomposed), false); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
			t.Errorf("a file in the place of a folder: %+v %v", res, err)
		}
		link := man(folds)
		link.LeftOut = []string{decomposed}
		if res, err := plan(man(folds, "a", composed+"/x"), link, true); err != nil || !slices.Equal(res.Copied, []string{"a"}) || !slices.Equal(res.LeftOut, []string{composed + "/x"}) {
			t.Errorf("a link in the place of a folder: %+v %v", res, err)
		}
	}
	if res, err := plan(man(true, "stra\u00dfe"), man(true, "STRASSE"), false); err != nil || len(res.Updated) != 1 {
		t.Errorf("a letter that folds to two: %+v %v", res, err)
	}
	other := man(false, decomposed)
	other.FoldsForm = false
	if res, err := plan(man(false, composed), other, false); err != nil || len(res.Copied) != 1 {
		t.Errorf("on another disk they are two files: %+v %v", res, err)
	}
}

func TestSyncSettlesWhenARenamedFolderStays(t *testing.T) {
	src := writeTree(t, map[string]string{"Docs/a": "a", "Docs/b": "b"})
	dst := writeTree(t, map[string]string{"docs/a": "a", "docs/node_modules/x": "x"})
	if _, err := syncLocal(t, src, dst); err != nil {
		t.Fatal(err)
	}
	if res, err := syncLocal(t, src, dst); err != nil || res.Skipped != 2 || len(res.Copied)+len(res.Updated)+len(res.Deleted) != 0 {
		t.Errorf("a second sync found changes: %+v %v", res, err)
	}
}

func TestSyncReplacesReadOnlyFiles(t *testing.T) {
	src, dst := writeTree(t, map[string]string{"gen": "v1", "k": "k"}), writeTree(t, map[string]string{"gone": "x"})
	gen := filepath.Join(src, "gen")
	for _, want := range []string{"v1", "v2", "v3"} {
		if err := os.Chmod(gen, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(gen, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(gen, 0o444); err != nil {
			t.Fatal(err)
		}
		if _, err := syncLocal(t, src, dst); err != nil {
			t.Fatal(err)
		}
		if got := readTree(t, dst); !maps.Equal(got, map[string]string{"gen": want, "k": "k"}) {
			t.Errorf("target = %v, want gen %s", got, want)
		}
		if info, err := os.Stat(filepath.Join(dst, "gen")); err != nil || info.Mode().Perm() != 0o444 {
			t.Errorf("gen has mode %v %v", info.Mode(), err)
		}
	}
}

func TestSyncChecksThatItCanWriteBeforeItDeletes(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder that cannot be written")
	}
	files := map[string]string{"gone": "x", "locked/old": "o"}
	src, dst := writeTree(t, map[string]string{"locked/old": "o", "locked/new": "n"}), writeTree(t, files)
	locked := filepath.Join(dst, "locked")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	if _, err := syncLocal(t, src, dst); err == nil || !strings.Contains(err.Error(), "nothing was changed: locked/new") {
		t.Errorf("sync into a folder that cannot be written: %v", err)
	}
	batch := protocol.DirSyncApplyRequest{Dir: dst, DeletePaths: []string{"gone"}, Files: []protocol.DirSyncFilePayload{{RelPath: "locked/new"}}}
	if _, err := NewManager(nil).ApplySyncBatch(batch); err == nil {
		t.Error("a batch that cannot be written was applied")
	}
	if got := readTree(t, dst); !maps.Equal(got, files) {
		t.Errorf("a refused sync changed the target: %v", got)
	}
}

func TestSyncTellsOfATargetItCannotRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file that cannot be read")
	}
	src, dst := writeTree(t, map[string]string{"a": "a", "both": "new"}), writeTree(t, map[string]string{"both": "old", "extra": "x"})
	for _, name := range []string{"both", "extra"} {
		if err := os.Chmod(filepath.Join(dst, name), 0); err != nil {
			t.Fatal(err)
		}
	}
	res, err := syncLocal(t, src, dst)
	if err != nil || res.TargetReadError == "" {
		t.Fatalf("sync = %+v %v", res, err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "both")); err != nil || string(b) != "new" {
		t.Errorf("both = %q %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "extra")); err != nil {
		t.Error(err)
	}
}

func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func syncLocal(t *testing.T, src, dst string) (protocol.DirectorySyncResult, error) {
	t.Helper()
	return NewManager(nil).SyncDirectoryWithContext(context.Background(), protocol.DirectorySyncRequest{SourceDir: src, TargetDir: dst, DeleteExtra: true, Exclude: []string{"keepme"}})
}

func TestLocalSyncComparesContentAndKeepsWhatItLeavesOut(t *testing.T) {
	src := writeTree(t, map[string]string{"a": "A", "same": "s", "node_modules/new": "n"})
	dst := writeTree(t, map[string]string{"a": "B", "same": "s", "extra": "x", "sub/extra": "x", ".git": "gitdir: elsewhere", "node_modules/keep": "k", "keepme/x": "x"})
	res, err := syncLocal(t, src, dst)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": "A", "same": "s", ".git": "gitdir: elsewhere", "node_modules/keep": "k", "keepme/x": "x"}
	if got := readTree(t, dst); !maps.Equal(got, want) {
		t.Errorf("target = %v, want %v", got, want)
	}
	slices.Sort(res.Deleted)
	if !slices.Equal(res.Updated, []string{"a"}) || !slices.Equal(res.Deleted, []string{"extra", "sub/extra"}) || res.Skipped != 1 {
		t.Errorf("result = %+v", res)
	}
}

// Kaji's home is below both folders in turn. Its database is neither read nor replaced, and everything else is synced.
func TestSyncLeavesTheOwnDatabaseAlone(t *testing.T) {
	src := writeTree(t, map[string]string{"a": "A", ".kaji/config.yaml": "new"})
	dst := writeTree(t, map[string]string{".kaji/kaji.db": "another daemon's"})
	st, err := store.Open(filepath.Join(src, ".kaji"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	res, err := syncLocal(t, src, dst)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": "A", ".kaji/config.yaml": "new", ".kaji/kaji.db": "another daemon's"}
	if got := readTree(t, dst); !maps.Equal(got, want) {
		t.Errorf("target = %v, want %v", got, want)
	}

	database := filepath.Join(src, ".kaji", "kaji.db")
	before, err := os.Stat(database)
	if err != nil {
		t.Fatal(err)
	}
	if res, err = syncLocal(t, dst, src); err != nil || !slices.Contains(res.LeftOut, ".kaji/kaji.db") || len(res.Deleted) != 0 {
		t.Errorf("sync over the home: %+v, %v", res, err)
	}
	m := NewManager(nil)
	if _, err := m.ReadSyncFiles(protocol.DirSyncReadRequest{Dir: src, Paths: []string{".kaji/kaji.db"}}); !errors.Is(err, store.ErrOwnFile) {
		t.Errorf("read = %v, want it refused", err)
	}
	for _, req := range []protocol.DirSyncApplyRequest{
		{Dir: src, Files: []protocol.DirSyncFilePayload{{RelPath: ".kaji/kaji.db"}}},
		{Dir: src, DeletePaths: []string{".kaji/kaji.db"}},
	} {
		if _, err := m.ApplySyncBatch(req); !errors.Is(err, store.ErrOwnFile) {
			t.Errorf("apply %+v = %v, want it refused", req, err)
		}
	}
	if after, err := os.Stat(database); err != nil || !os.SameFile(before, after) || after.Size() != before.Size() {
		t.Errorf("the database was changed: %v", err)
	}
}

func TestSyncDeletesNothingWithoutAReadableSource(t *testing.T) {
	files := map[string]string{"p1": "1", "p2": "2"}
	dst := writeTree(t, files)
	if _, err := syncLocal(t, filepath.Join(t.TempDir(), "typo"), dst); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing source: %v", err)
	}
	if _, err := syncLocal(t, "src", dst); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("relative source: %v", err)
	}
	if _, err := syncLocal(t, dst, filepath.Join(dst, "sub", "new")); err == nil || !strings.Contains(err.Error(), "contain each other") {
		t.Errorf("target inside the source: %v", err)
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		src := writeTree(t, map[string]string{"p1": "1", "locked/p2": "2"})
		locked := filepath.Join(src, "locked")
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o755)
		if _, err := syncLocal(t, src, dst); err == nil || !strings.Contains(err.Error(), "cannot be read") {
			t.Errorf("unreadable source: %v", err)
		}
	}
	if got := readTree(t, dst); !maps.Equal(got, files) {
		t.Errorf("a refused sync changed the target: %v", got)
	}
}

func TestSyncWithLinks(t *testing.T) {
	src := writeTree(t, map[string]string{"real": "r"})
	outside := writeTree(t, map[string]string{"f": "outside"})
	if err := os.Symlink(outside, filepath.Join(src, "dir")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(outside, "f"), filepath.Join(src, "file")); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "src")
	if err := os.Symlink(src, linked); err != nil {
		t.Fatal(err)
	}
	// The source is named by a link; what sync leaves out of it, the linked folder, stays in the target.
	dst := writeTree(t, map[string]string{"dir/mine": "m", "extra": "x"})
	if _, err := syncLocal(t, linked, dst); err != nil {
		t.Fatal(err)
	}
	if got, want := readTree(t, dst), map[string]string{"real": "r", "file": "outside", "dir/mine": "m"}; !maps.Equal(got, want) {
		t.Errorf("target = %v, want %v", got, want)
	}
	man, err := NewManager(nil).BuildManifest(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(man.LeftOut)
	if !man.Found || len(man.Files) != 1 || !slices.Equal(man.LeftOut, []string{"dir", "file"}) {
		t.Errorf("manifest for another host = %+v", man)
	}
}

// The folder's own disk answers, not that of its parent, which is another one for a mounted volume. Links stand in for a disk of the other kind.
func TestFoldsCaseAsksTheFolderItself(t *testing.T) {
	parent := t.TempDir()
	exact := filepath.Join(parent, "Volume")
	if err := os.MkdirAll(filepath.Join(exact, "2024"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exact, filepath.Join(parent, "vOLUME")); err != nil {
		t.Skip("the temporary directory is on a disk that ignores case")
	}
	if err := os.Symlink(exact, filepath.Join(parent, "VOLUME")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exact, "a.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{exact, filepath.Join(exact, "2024"), filepath.Join(exact, "2024", "new")} {
		if foldsCase(dir) {
			t.Errorf("%s is said to ignore case as its parent does", dir)
		}
	}
	folding := filepath.Join(parent, "folding")
	if err := os.Mkdir(folding, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folding, "a.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(folding, "a.txt"), filepath.Join(folding, "A.TXT")); err != nil {
		t.Skip(err)
	}
	if !foldsCase(folding) || !foldsCase(filepath.Join(folding, "new", "folder")) {
		t.Error("a folder that ignores case is said to tell it apart")
	}
}

func TestPullsAskForLittleAtATime(t *testing.T) {
	var files []protocol.DirSyncFileMeta
	for _, size := range []int64{300 << 10, 300 << 10, 1 << 10, 5 << 20, 1 << 10} {
		files = append(files, protocol.DirSyncFileMeta{RelPath: "f", Size: size})
	}
	var asked, checked []int
	err := transferSync(t.Context(), pullBatchBytes, files, nil, func(_ context.Context, paths []string) ([]protocol.DirSyncFilePayload, error) {
		asked = append(asked, len(paths))
		return nil, nil
	}, func(_ context.Context, req protocol.DirSyncApplyRequest) error {
		if req.DryRun {
			checked = append(checked, len(req.Files))
		}
		return nil
	})
	if err != nil || !slices.Equal(asked, []int{1, 2, 1, 1}) || !slices.Equal(checked, []int{5}) {
		t.Fatalf("files asked for at once = %v, checked = %v, %v", asked, checked, err)
	}
}

func TestTransferChangesNothingAfterAFailedCheck(t *testing.T) {
	files := []protocol.DirSyncFileMeta{{RelPath: "f", Size: 1}}
	err := transferSync(t.Context(), pushBatchBytes, files, []string{"gone"}, func(context.Context, []string) ([]protocol.DirSyncFilePayload, error) {
		t.Error("files were read")
		return nil, nil
	}, func(_ context.Context, req protocol.DirSyncApplyRequest) error {
		if !req.DryRun {
			t.Errorf("applied %+v", req)
		}
		return errors.New("read-only disk")
	})
	if err == nil || !strings.Contains(err.Error(), "nothing was changed: read-only disk") {
		t.Fatalf("transfer = %v", err)
	}
}

func TestFoldPathCaseNFDParity(t *testing.T) {
	inputs := []string{
		"",
		"packages/app/index.ts",
		"Packages/APP/README.MD",
		"packages/module-01/sub-02/caf\u00e9-file-001.ts",
		"packages/module-01/sub-02/cafe\u0301-file-001.ts",
		"PACKAGES/CAFE\u0301/File.TS",
		"stra\u00dfe/STRASSE.txt",
		"\u0130stanbul/\u00c5ngstr\u00f6m/\u212b",
		"\u039f\u03a3/\u03bf\u03c2/\u038c\u03a3",
		"\ud55c\uae00/test/\u1112\u1161\u11ab\u1100\u1173\u11af",
		"dir/\u00e9/sub/\u00c9/end",
	}
	refFold := cases.Fold()
	fold := cases.Fold()
	var arena stringArena
	midCache := make(map[string]string, 16)
	var b1, b2, b3 []byte
	for _, s := range inputs {
		want := norm.NFD.String(refFold.String(norm.NFD.String(s)))
		got := foldPathCaseNFD(s, fold, &arena, midCache, &b1, &b2, &b3)
		if got != want {
			t.Errorf("foldPathCaseNFD(%q) = %q, want %q", s, got, want)
		}
		// Run a second time to exercise midCache hit path.
		got2 := foldPathCaseNFD(s, fold, &arena, midCache, &b1, &b2, &b3)
		if got2 != want {
			t.Errorf("foldPathCaseNFD cached(%q) = %q, want %q", s, got2, want)
		}
	}
}
