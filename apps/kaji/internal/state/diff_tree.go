package state

import (
	"path"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/protocol/diffrank"
)

// DiffTreeNode is a folder or a changed file in the diff pane's file tree (t3code DiffFileTree).
type DiffTreeNode struct {
	// Key is unique in the tree: "d:" before a folder's path, "f:" before a file's, so a file and a folder at the same path stay apart.
	Key string
	// Name is what the row shows: a file's base name, or a folder's name with the single-child folders below it joined by "/".
	Name string
	// Path is the folder's or file's path from the checkout root.
	Path string
	Dir  bool
	// Status is a file's diff status; folders have none.
	Status string
	// Additions and Deletions are a file's line counts, summed over a folder's files.
	Additions, Deletions int
	// Generated marks a generated file, or a folder holding only generated files, which the tree greys and sorts after its siblings.
	Generated bool
	Children  []*DiffTreeNode
}

// BuildDiffTree arranges changed files into a folder tree: generated entries after the others, then folders before files, each sorted by name, and a chain of folders that each hold only one folder compacted into one row ("internal/ui/workspace"), as t3code's diff file tree shows them.
func BuildDiffTree(files []protocol.CheckoutDiffFile) []*DiffTreeNode {
	root := &DiffTreeNode{Dir: true}
	dirs := map[string]*DiffTreeNode{"": root}
	var dirOf func(p string) *DiffTreeNode
	dirOf = func(p string) *DiffTreeNode {
		if d, ok := dirs[p]; ok {
			return d
		}
		parent, name := path.Split(p)
		d := &DiffTreeNode{Key: "d:" + p, Name: name, Path: p, Dir: true}
		dirs[p] = d
		up := dirOf(strings.TrimSuffix(parent, "/"))
		up.Children = append(up.Children, d)
		return d
	}
	seen := map[string]bool{}
	for _, f := range files {
		p := strings.Trim(f.Path, "/")
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		parent, name := path.Split(p)
		dir := dirOf(strings.TrimSuffix(parent, "/"))
		dir.Children = append(dir.Children, &DiffTreeNode{Key: "f:" + p, Name: name, Path: p, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions, Generated: f.Generated})
	}
	var finish func(n *DiffTreeNode)
	finish = func(n *DiffTreeNode) {
		n.Generated = n.Dir && len(n.Children) > 0
		for _, c := range n.Children {
			if c.Dir {
				finish(c)
				// A folder whose only child is a folder becomes one row named by both.
				for len(c.Children) == 1 && c.Children[0].Dir {
					only := c.Children[0]
					c.Name += "/" + only.Name
					c.Key, c.Path, c.Children = only.Key, only.Path, only.Children
				}
				n.Additions += c.Additions
				n.Deletions += c.Deletions
			} else {
				n.Additions += c.Additions
				n.Deletions += c.Deletions
			}
			n.Generated = n.Generated && c.Generated
		}
		sort.SliceStable(n.Children, func(i, j int) bool {
			a, b := n.Children[i], n.Children[j]
			if a.Generated != b.Generated {
				return b.Generated
			}
			if a.Dir != b.Dir {
				return a.Dir
			}
			if la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name); la != lb {
				return la < lb
			}
			return a.Name < b.Name
		})
	}
	finish(root)
	return root.Children
}

// DiffTreeFiles lists the tree's files in the order the tree shows them, which is the order the pane stacks their diffs in.
func DiffTreeFiles(nodes []*DiffTreeNode) []string {
	var out []string
	var walk func(ns []*DiffTreeNode)
	walk = func(ns []*DiffTreeNode) {
		for _, n := range ns {
			if n.Dir {
				walk(n.Children)
			} else {
				out = append(out, n.Path)
			}
		}
	}
	walk(nodes)
	return out
}

// IsTestPath reports whether a changed file is a test the diff pane's Hide tests toggle leaves out (diffrank.IsTestPath, which the daemon's file ordering pairs tests with their sources by).
func IsTestPath(p string) bool { return diffrank.IsTestPath(p) }
