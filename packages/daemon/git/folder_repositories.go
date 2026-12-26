package git

import (
	"context"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/sync/errgroup"
)

const (
	// folderRepositoriesDepth is how many folders deep a repository is looked for: folder/group/repository, and one level to spare.
	folderRepositoriesDepth   = 3
	folderRepositoriesMax     = 50
	folderRepositoriesVisited = 4000
	folderRepositoriesReads   = 8
	// folderSearchLimit ends the search of a slow or network folder with what it has found, and folderStatusLimit the reading of those repositories.
	folderSearchLimit = 3 * time.Second
	folderStatusLimit = 3 * time.Second
	// folderSearchKept is how long a search is remembered. A session that creates files has the list read again every few seconds, and where the repositories are changes far less often than what is in them.
	folderSearchKept = time.Minute
)

// folderRepositoriesSkipped are folders of dependencies and build output, whose clones are nobody's work.
var folderRepositoriesSkipped = map[string]bool{"venv": true, "virtualenv": true, "bower_components": true, "build": true, "target": true, "__pycache__": true}

// folderSearches remembers which folders hold repositories, by the folder that was searched.
type folderSearches struct {
	mu   sync.Mutex
	done map[string]folderSearch
}

type folderSearch struct {
	found      []string
	incomplete bool
	at         time.Time
}

func (f *folderSearches) get(dir string) (folderSearch, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	last, ok := f.done[dir]
	return last, ok && time.Since(last.at) < folderSearchKept
}

func (f *folderSearches) put(dir string, search folderSearch) {
	f.mu.Lock()
	defer f.mu.Unlock()
	maps.DeleteFunc(f.done, func(_ string, old folderSearch) bool { return time.Since(old.at) >= folderSearchKept })
	if f.done == nil {
		f.done = map[string]folderSearch{}
	}
	f.done[dir] = search
}

// FolderRepositories lists the git repositories below dir with what git knows of each, or none when dir is inside a repository itself. It follows no links, leaves out hidden folders and folders of dependencies, and does not look into a repository for more: what lies there is its own business. Where the repositories are it may know from a search of the last minute, unless fresh is set.
//
// The home folder and the folders around it have no list: nobody keeps one project there, and on macOS each of Desktop, Documents, Downloads and the data of other apps would raise a question of the system.
func (s *Service) FolderRepositories(ctx context.Context, dir string, fresh bool) (protocol.FolderRepositories, error) {
	out := protocol.FolderRepositories{Cwd: dir, Repositories: []protocol.FolderRepository{}}
	if _, ok := s.repoLayout(ctx, dir); ok || holdsHome(dir) {
		out.Inside = ok
		return out, nil
	}
	key := filepath.Clean(dir)
	search, known := s.folderSearches.get(key)
	if fresh || !known {
		found, incomplete, err := foldersWithGit(ctx, dir, folderSearchLimit, os.ReadDir)
		if err != nil {
			return out, err
		}
		search = folderSearch{found: found, incomplete: incomplete, at: time.Now()}
		s.folderSearches.put(key, search)
	}
	out.Incomplete = search.incomplete
	reads, cancel := context.WithTimeout(ctx, folderStatusLimit)
	defer cancel()
	statuses := make([]protocol.CheckoutStatus, len(search.found))
	var g errgroup.Group
	g.SetLimit(folderRepositoriesReads)
	for i, rel := range search.found {
		g.Go(func() error {
			// A repository whose changes could not all be read is still one, but one that there was no time for would look unchanged.
			if st, _ := s.localStatus(reads, filepath.Join(dir, filepath.FromSlash(rel)), ""); reads.Err() == nil {
				statuses[i] = st
			}
			return nil
		})
	}
	_ = g.Wait()
	if err := ctx.Err(); err != nil {
		return out, err
	}
	for i, st := range statuses {
		if st.IsGitRepo {
			out.Repositories = append(out.Repositories, protocol.FolderRepository{Path: search.found[i], Status: st})
		} else if st.Cwd == "" {
			out.Incomplete = true
		}
	}
	return out, nil
}

// RepositoriesOf lists what dirs, further folders of a workspace, hold in git, by absolute slash paths: a folder that is inside a repository itself, and of another the repositories below it. incomplete is as in FolderRepositories.
func (s *Service) RepositoriesOf(ctx context.Context, dirs []string, fresh bool) (found []protocol.FolderRepository, incomplete bool) {
	for _, dir := range dirs {
		at := filepath.ToSlash(dir)
		reads, cancel := context.WithTimeout(ctx, folderStatusLimit)
		st, _ := s.localStatus(reads, dir, "")
		cancel()
		if st.IsGitRepo {
			found = append(found, protocol.FolderRepository{Path: at, Status: st})
			continue
		}
		list, err := s.FolderRepositories(ctx, dir, fresh)
		if err != nil {
			// Such as a folder that is gone.
			continue
		}
		incomplete = incomplete || list.Incomplete
		for _, repository := range list.Repositories {
			repository.Path = path.Join(at, repository.Path)
			found = append(found, repository)
		}
	}
	return found, incomplete
}

// holdsHome reports whether dir is the user's home folder or one that contains it, such as /Users.
func holdsHome(dir string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	want, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for at := filepath.Clean(home); ; at = filepath.Dir(at) {
		if info, err := os.Stat(at); err == nil && os.SameFile(want, info) {
			return true
		}
		if at == filepath.Dir(at) {
			return false
		}
	}
}

// foldersWithGit returns the folders below dir that hold a .git, sorted, and whether it stopped before it had seen all of them. It looks level by level, so that a limit cuts off what lies deepest. A folder that cannot be read is passed over, except dir itself. Reading a folder of a network drive that is gone cannot be called off, so the search does not wait for it.
func foldersWithGit(ctx context.Context, dir string, limit time.Duration, readDir func(string) ([]os.DirEntry, error)) (found []string, incomplete bool, err error) {
	search, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	type outcome struct {
		incomplete bool
		err        error
	}
	var mu sync.Mutex
	var seen []string
	done := make(chan outcome, 1)
	go func() {
		incomplete, err := walkForGit(search, dir, readDir, func(rel string) {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, rel)
		})
		done <- outcome{incomplete, err}
	}()
	end := outcome{incomplete: true}
	select {
	case end = <-done:
	case <-search.Done():
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if end.err != nil {
		return nil, false, end.err
	}
	mu.Lock()
	defer mu.Unlock()
	return slices.Sorted(slices.Values(seen)), end.incomplete, nil
}

// walkForGit calls add for each folder below dir that holds a .git, and says whether it stopped at a limit.
func walkForGit(ctx context.Context, dir string, readDir func(string) ([]os.DirEntry, error), add func(rel string)) (incomplete bool, err error) {
	level := []string{""}
	visited, found := 0, 0
	for depth := 0; depth <= folderRepositoriesDepth && len(level) > 0; depth++ {
		var next []string
		for _, rel := range level {
			if ctx.Err() != nil || visited == folderRepositoriesVisited {
				return true, nil
			}
			visited++
			target := dir
			if rel != "" {
				target = filepath.Join(dir, filepath.FromSlash(rel))
			}
			entries, err := readDir(target)
			if err != nil {
				if rel == "" {
					return false, err
				}
				continue
			}
			if rel != "" && slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == ".git" }) {
				if found == folderRepositoriesMax {
					return true, nil
				}
				found++
				add(rel)
				continue
			}
			if depth == folderRepositoriesDepth {
				continue
			}
			for _, e := range entries {
				name := e.Name()
				if !e.IsDir() || isLinkMode(e.Type()) || strings.HasPrefix(name, ".") || generatedDirs[name] != "" || folderRepositoriesSkipped[name] {
					continue
				}
				if rel == "" {
					next = append(next, name)
				} else {
					next = append(next, rel+"/"+name)
				}
			}
		}
		level = next
	}
	return false, nil
}
