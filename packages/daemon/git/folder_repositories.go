package git

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/sync/errgroup"
)

const (
	// folderRepositoriesDepth is how many folders deep a repository is looked for: folder/group/repository, and one level to spare.
	folderRepositoriesDepth = 3
	folderRepositoriesMax   = 50
	// folderRepositoriesVisited bounds the folders read, so that a home folder answers too.
	folderRepositoriesVisited = 4000
	folderRepositoriesReads   = 8
)

// folderRepositoriesSkipped are folders of dependencies and build output, whose clones are nobody's work.
var folderRepositoriesSkipped = map[string]bool{"venv": true, "virtualenv": true, "bower_components": true, "build": true, "target": true, "__pycache__": true}

// FolderRepositories lists the git repositories below dir with what git knows of each, or none when dir is inside a repository itself. It follows no links, leaves out hidden folders and folders of dependencies, and does not look into a repository for more: what lies there is its own business.
func (s *Service) FolderRepositories(ctx context.Context, dir string) (protocol.FolderRepositories, error) {
	out := protocol.FolderRepositories{Cwd: dir, Repositories: []protocol.FolderRepository{}}
	if _, ok := s.repoLayout(ctx, dir); ok {
		return out, nil
	}
	found, incomplete, err := foldersWithGit(ctx, dir)
	if err != nil {
		return out, err
	}
	out.Incomplete = incomplete
	repositories := make([]protocol.FolderRepository, len(found))
	var g errgroup.Group
	g.SetLimit(folderRepositoriesReads)
	for i, rel := range found {
		g.Go(func() error {
			// A repository whose changes could not all be read is still one.
			st, _ := s.localStatus(ctx, filepath.Join(dir, filepath.FromSlash(rel)), "")
			repositories[i] = protocol.FolderRepository{Path: rel, Status: st}
			return nil
		})
	}
	_ = g.Wait()
	if err := ctx.Err(); err != nil {
		return out, err
	}
	for _, r := range repositories {
		if r.Status.IsGitRepo {
			out.Repositories = append(out.Repositories, r)
		}
	}
	return out, nil
}

// foldersWithGit returns the folders below dir that hold a .git, sorted, and whether it stopped before it had seen all of them. It looks level by level, so that a limit cuts off what lies deepest. A folder that cannot be read is passed over, except dir itself.
func foldersWithGit(ctx context.Context, dir string) (found []string, incomplete bool, err error) {
	level := []string{""}
	visited := 0
	for depth := 0; depth <= folderRepositoriesDepth && len(level) > 0; depth++ {
		var next []string
		for _, rel := range level {
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			if visited == folderRepositoriesVisited {
				slices.Sort(found)
				return found, true, nil
			}
			visited++
			entries, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(rel)))
			if err != nil {
				if rel == "" {
					return nil, false, err
				}
				continue
			}
			if rel != "" && slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == ".git" }) {
				if len(found) == folderRepositoriesMax {
					slices.Sort(found)
					return found, true, nil
				}
				found = append(found, rel)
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
				next = append(next, path.Join(rel, name))
			}
		}
		level = next
	}
	slices.Sort(found)
	return found, false, nil
}
