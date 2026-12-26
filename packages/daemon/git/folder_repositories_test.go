package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// folderRepo makes a repository with one commit at path below root.
func folderRepo(t *testing.T, root, path string) string {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "init", "-q", "-b", "main")
	mustGit(t, dir, "config", "user.email", "test@kaji.dev")
	mustGit(t, dir, "config", "user.name", "Kaji Test")
	writeFolderFile(t, dir, "a.txt", "one\n")
	writeFolderFile(t, dir, "b.txt", "one\n")
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-q", "-m", "first")
	return dir
}

func writeFolderFile(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func folderPaths(t *testing.T, s *Service, dir string) ([]string, bool) {
	t.Helper()
	res, err := s.FolderRepositories(context.Background(), dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Repositories == nil {
		t.Fatal("the list is null for a client that reads it as an array")
	}
	paths := []string{}
	for _, r := range res.Repositories {
		paths = append(paths, r.Path)
	}
	return paths, res.Incomplete
}

func TestFolderRepositories(t *testing.T) {
	root := t.TempDir()
	web := folderRepo(t, root, "web")
	folderRepo(t, root, "services/billing")
	folderRepo(t, root, "a/b/deep")
	folderRepo(t, root, "a/b/c/too-deep")
	folderRepo(t, root, "node_modules/clone")
	folderRepo(t, root, "vendor/clone")
	folderRepo(t, root, ".cache/clone")
	folderRepo(t, root, "web/tools")
	outside := folderRepo(t, t.TempDir(), "elsewhere")
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	// A linked worktree has a file for its .git.
	mustGit(t, web, "worktree", "add", "-q", "-b", "feature", filepath.Join(root, "web-feature"))

	// One file staged and then changed again counts once.
	writeFolderFile(t, web, "a.txt", "two\n")
	mustGit(t, web, "add", "a.txt")
	writeFolderFile(t, web, "a.txt", "three\n")
	writeFolderFile(t, web, "new.txt", "new\n")

	s := NewService()
	res, err := s.FolderRepositories(context.Background(), root, true)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, r := range res.Repositories {
		paths = append(paths, r.Path)
	}
	if want := []string{"a/b/deep", "services/billing", "web", "web-feature"}; !slices.Equal(paths, want) || res.Incomplete {
		t.Fatalf("repositories %v (incomplete %v), want %v", paths, res.Incomplete, want)
	}
	st := res.Repositories[2].Status
	// web/tools is a repository of its own inside web, which git reports as one untracked entry.
	if !st.IsGitRepo || st.Branch != "main" || st.ChangedFiles != 3 || st.Cwd != web {
		t.Fatalf("status of web = %+v", st)
	}
	if b := res.Repositories[3].Status.Branch; b != "feature" {
		t.Fatalf("branch of the worktree = %q", b)
	}
}

func TestFolderRepositoriesCountsUpstream(t *testing.T) {
	root := t.TempDir()
	origin := folderRepo(t, t.TempDir(), "origin")
	mustGit(t, root, "clone", "-q", origin, "app")
	app := filepath.Join(root, "app")
	mustGit(t, app, "config", "user.email", "test@kaji.dev")
	mustGit(t, app, "config", "user.name", "Kaji Test")
	writeFolderFile(t, app, "a.txt", "mine\n")
	mustGit(t, app, "commit", "-qam", "mine")
	writeFolderFile(t, origin, "b.txt", "theirs\n")
	mustGit(t, origin, "commit", "-qam", "theirs")
	writeFolderFile(t, origin, "b.txt", "theirs again\n")
	mustGit(t, origin, "commit", "-qam", "theirs again")
	mustGit(t, app, "fetch", "-q")
	res, err := NewService().FolderRepositories(context.Background(), root, true)
	if err != nil || len(res.Repositories) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	if st := res.Repositories[0].Status; st.Ahead != 1 || st.Behind != 2 || st.Dirty {
		t.Fatalf("status = %+v", st)
	}
}

// A folder inside a repository belongs to it, so the app shows that one.
func TestFolderRepositoriesInsideRepository(t *testing.T) {
	root := t.TempDir()
	repo := folderRepo(t, root, "repo")
	folderRepo(t, repo, "packages/nested")
	for _, dir := range []string{repo, filepath.Join(repo, "packages")} {
		if paths, _ := folderPaths(t, NewService(), dir); len(paths) != 0 {
			t.Fatalf("%s lists %v", dir, paths)
		}
	}
}

func TestFolderRepositoriesLimits(t *testing.T) {
	root := t.TempDir()
	for i := range folderRepositoriesMax + 2 {
		if err := os.MkdirAll(filepath.Join(root, fmt.Sprintf("r%02d", i), ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	found, incomplete, err := foldersWithGit(context.Background(), root, time.Minute, os.ReadDir)
	if err != nil || len(found) != folderRepositoriesMax || !incomplete {
		t.Fatalf("%d found, incomplete %v, %v", len(found), incomplete, err)
	}
	if paths, _ := folderPaths(t, NewService(), t.TempDir()); len(paths) != 0 {
		t.Fatalf("an empty folder lists %v", paths)
	}
	if _, err := NewService().FolderRepositories(context.Background(), filepath.Join(root, "gone"), true); err == nil {
		t.Fatal("a folder that is not there gave no error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewService().FolderRepositories(ctx, root, true); err == nil {
		t.Fatal("a search that was called off gave no error")
	}
}

// Reading the home folder or one around it would ask for the user's documents and for the data of other apps.
func TestFolderRepositoriesNotAroundHome(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "users", "ann")
	folderRepo(t, home, "work/web")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, dir := range []string{home, home + string(filepath.Separator), filepath.Dir(home), root} {
		if paths, incomplete := folderPaths(t, NewService(), dir); len(paths) != 0 || incomplete {
			t.Errorf("%s lists %v (incomplete %v)", dir, paths, incomplete)
		}
	}
	if paths, _ := folderPaths(t, NewService(), filepath.Join(home, "work")); !slices.Equal(paths, []string{"web"}) {
		t.Errorf("a folder below home lists %v", paths)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(home, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	if paths, _ := folderPaths(t, NewService(), link); len(paths) != 0 {
		t.Errorf("a link to the home folder lists %v", paths)
	}
	t.Setenv("HOME", link)
	t.Setenv("USERPROFILE", link)
	if paths, _ := folderPaths(t, NewService(), filepath.Dir(home)); len(paths) != 0 {
		t.Errorf("the folder around a linked home lists %v", paths)
	}
}

func TestFolderRepositoriesRemembersWhereTheyAre(t *testing.T) {
	root := t.TempDir()
	web := folderRepo(t, root, "web")
	s := NewService()
	list := func(fresh bool) (out []string) {
		t.Helper()
		res, err := s.FolderRepositories(context.Background(), root, fresh)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res.Repositories {
			out = append(out, fmt.Sprintf("%s %d", r.Path, r.Status.ChangedFiles))
		}
		return out
	}
	list(false)
	folderRepo(t, root, "api")
	writeFolderFile(t, web, "a.txt", "two\n")
	if got := list(false); !slices.Equal(got, []string{"web 1"}) {
		t.Fatalf("soon after the search: %v, want where they were with how they are now", got)
	}
	if got := list(true); !slices.Equal(got, []string{"api 0", "web 1"}) {
		t.Fatalf("a new search: %v", got)
	}
	if err := os.RemoveAll(web); err != nil {
		t.Fatal(err)
	}
	if got := list(false); !slices.Equal(got, []string{"api 0"}) {
		t.Fatalf("after one was deleted: %v", got)
	}
	last := s.folderSearches.done[root]
	last.at = last.at.Add(-folderSearchKept)
	s.folderSearches.put(root, last)
	folderRepo(t, root, "docs")
	if got := list(false); !slices.Equal(got, []string{"api 0", "docs 0"}) {
		t.Fatalf("a minute later: %v", got)
	}
}

// A folder of a network drive that does not answer must not hold up what was found before it.
func TestFolderSearchEndsInTime(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"api/.git", "slow", "web/.git"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	answer := make(chan struct{})
	defer close(answer)
	found, incomplete, err := foldersWithGit(context.Background(), root, 200*time.Millisecond, func(dir string) ([]os.DirEntry, error) {
		if strings.HasSuffix(dir, "slow") {
			<-answer
		}
		return os.ReadDir(dir)
	})
	if err != nil || !slices.Equal(found, []string{"api"}) || !incomplete {
		t.Fatalf("found %v, incomplete %v, %v", found, incomplete, err)
	}
}

// The further folders of a workspace are repositories, parts of one, hold some, or are gone.
func TestRepositoriesOf(t *testing.T) {
	root := t.TempDir()
	money := folderRepo(t, root, "money")
	folderRepo(t, root, "libs/colors")
	docs := folderRepo(t, root, "site/docs")
	guide := filepath.Join(docs, "guide")
	if err := os.MkdirAll(guide, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(root, "notes")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	s := NewService()
	found, incomplete := s.RepositoriesOf(context.Background(), []string{money, filepath.Join(root, "libs"), guide, plain, filepath.Join(root, "gone")}, true)
	var paths []string
	for _, r := range found {
		if !r.Status.IsGitRepo || r.Status.Branch != "main" {
			t.Errorf("%s: %+v", r.Path, r.Status)
		}
		paths = append(paths, r.Path)
	}
	want := []string{filepath.ToSlash(money), filepath.ToSlash(filepath.Join(root, "libs", "colors")), filepath.ToSlash(guide)}
	if !slices.Equal(paths, want) || incomplete {
		t.Fatalf("%v, incomplete %v", paths, incomplete)
	}
	if list, err := s.FolderRepositories(context.Background(), money, true); err != nil || !list.Inside {
		t.Fatalf("%+v %v", list, err)
	}
	if list, err := s.FolderRepositories(context.Background(), root, true); err != nil || list.Inside {
		t.Fatalf("%+v %v", list, err)
	}
}
