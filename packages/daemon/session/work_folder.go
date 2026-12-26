//go:build !js

package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// SetWorktreeLister installs how the manager lists the worktrees of the repository a folder is in, by which it tells when a session works in another one than its own (SessionSnapshot.WorkFolder).
func (m *Manager) SetWorktreeLister(fn func(ctx context.Context, cwd string) ([]protocol.WorktreeEntry, error)) {
	m.worktrees.Store(&fn)
}

// gitWork are the git commands that change a checkout. One that only looks, such as status or diff, does not say that the session works there.
var gitWork = set("add am apply cherry-pick commit merge mv rebase restore revert rm")

// followFolder notes which worktree of its repository a session works in, from a finished call that wrote a file or changed a checkout. Going into a folder, reading there and adding a worktree do not count, since a session does so in passing and for others.
func (m *Manager) followFolder(la *liveSession, item protocol.TimelineItem) {
	list := m.worktrees.Load()
	if list == nil || item.ToolStatus != protocol.ToolCallCompleted || item.Detail == nil {
		return
	}
	la.mu.Lock()
	cwd, now := la.snap.Cwd, la.snap.WorkFolder
	la.folderSeq++
	seq := la.folderSeq
	la.mu.Unlock()
	dir := workedIn(item.Detail, cwd)
	if dir == "" && (now == "" || item.Detail.Type != protocol.ToolDetailShell) {
		return
	}
	// Git and the disk are asked outside the turn, which goes on meanwhile.
	go func() {
		if dir == "" {
			// The command may have removed the worktree.
			if _, err := os.Stat(now); os.IsNotExist(err) {
				m.setWorkFolder(la, seq, "")
			}
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		entries, err := (*list)(ctx, cwd)
		if err != nil {
			return
		}
		if folder, ok := worktreeWith(entries, dir, cwd); ok {
			m.setWorkFolder(la, seq, folder)
		}
	}()
}

// setWorkFolder records what call seq says about the session's folder, unless a later one has said something already.
func (m *Manager) setWorkFolder(la *liveSession, seq int, folder string) {
	la.mu.Lock()
	if la.deleted || seq < la.folderSetBy {
		la.mu.Unlock()
		return
	}
	la.folderSetBy = seq
	if la.snap.WorkFolder == folder {
		la.mu.Unlock()
		return
	}
	la.snap.WorkFolder = folder
	if saved, err := m.store.SaveSession(la.snap); err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
}

// worktreeWith is the worktree among entries that dir is in, "" for the one cwd is in. ok is false when dir is in none of them, which says nothing about where the session works, as for a plan kept in the home folder.
func worktreeWith(entries []protocol.WorktreeEntry, dir, cwd string) (folder string, ok bool) {
	// The innermost one, as worktrees can be inside the main checkout.
	in := func(dir string) string {
		dir = realPath(dir)
		best, bestReal := "", ""
		for _, e := range entries {
			if e.Bare {
				continue
			}
			real := realPath(e.Path)
			if rel, err := filepath.Rel(real, dir); err == nil && filepath.IsLocal(rel) && len(real) > len(bestReal) {
				best, bestReal = e.Path, real
			}
		}
		return best
	}
	folder = in(dir)
	if folder == "" {
		return "", false
	}
	if folder == in(cwd) {
		return "", true
	}
	return folder, true
}

// realPath is path without symbolic links, as far as it exists.
func realPath(path string) string {
	rest := ""
	for dir := filepath.Clean(path); ; {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Clean(path)
		}
		dir, rest = parent, filepath.Join(filepath.Base(dir), rest)
	}
}

// workedIn is the folder a call of a session in cwd wrote to, "" when it wrote nothing or does not say where.
func workedIn(d *protocol.ToolCallDetail, cwd string) string {
	base := cwd
	if d.Cwd != "" {
		base = pathFrom(d.Cwd, cwd)
	}
	switch d.Type {
	case protocol.ToolDetailEdit, protocol.ToolDetailWrite:
		if d.FilePath != "" {
			return filepath.Dir(pathFrom(d.FilePath, base))
		}
	case protocol.ToolDetailShell:
		if d.ExitCode == nil || *d.ExitCode == 0 {
			return scriptWorkedIn(d.Command, base)
		}
	}
	return ""
}

func pathFrom(path, base string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}

// scriptWorkedIn is the folder of the last git command in a shell script run in dir that changes a checkout, "" when there is none or its folder is not written out.
func scriptWorkedIn(script, dir string) string {
	if len(script) > maxActivityCommand {
		return ""
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		return ""
	}
	worked := ""
	var walk func(n syntax.Node, dir *string)
	walk = func(n syntax.Node, dir *string) {
		syntax.Walk(n, func(c syntax.Node) bool {
			switch c := c.(type) {
			case *syntax.Subshell, *syntax.CmdSubst:
				if c == n {
					return true
				}
				// It goes into folders of its own.
				inner := *dir
				walk(c, &inner)
				return false
			case *syntax.CallExpr:
				if len(c.Args) == 0 {
					return true
				}
				switch name, _ := literalWordIn(c.Args[0]); name {
				case "cd", "pushd":
					to, ok := "", false
					if len(c.Args) == 2 {
						to, ok = literalWordIn(c.Args[1])
					}
					if *dir = into(*dir, to); !ok || to == "-" {
						*dir = ""
					}
				case "git":
					if at := gitFolder(c.Args[1:], *dir); at != "" {
						worked = at
					}
				}
			}
			return true
		})
	}
	walk(f, &dir)
	return worked
}

// gitFolder is the folder that a git command with args, run in dir, changes the checkout of, "" when it only looks or its folder is not known.
func gitFolder(args []*syntax.Word, dir string) string {
	for i := 0; i < len(args); i++ {
		arg, ok := literalWordIn(args[i])
		switch {
		case !ok || arg == "":
			return ""
		case arg == "-C" && i+1 < len(args):
			i++
			to, ok := literalWordIn(args[i])
			if !ok {
				return ""
			}
			dir = into(dir, to)
		case arg == "-c" || arg == "--git-dir" || arg == "--work-tree":
			i++
		case arg[0] == '-':
		case gitWork[arg]:
			return dir
		default:
			return ""
		}
	}
	return ""
}

// into is where a relative or absolute path to leads from dir, "" when dir is not known and it matters.
func into(dir, to string) string {
	if dir == "" && !filepath.IsAbs(to) {
		return ""
	}
	return pathFrom(to, dir)
}

// literalWordIn is a word of a script without its quotes, ok false when only running the script would tell what it is.
func literalWordIn(w *syntax.Word) (string, bool) {
	s, err := expand.Literal(&expand.Config{NoUnset: true, Env: expand.FuncEnviron(func(name string) string {
		if name == "HOME" {
			home, _ := os.UserHomeDir()
			return home
		}
		return ""
	})}, w)
	return s, err == nil
}
