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
	if len(files) == 0 {
		return nil
	}
	// Allocate nodes in chunks instead of one heap allocation per file and directory.
	nodeSlab := make([]DiffTreeNode, 0, len(files)+len(files)/2+2)
	allocNode := func(n DiffTreeNode) *DiffTreeNode {
		if len(nodeSlab) == cap(nodeSlab) {
			nodeSlab = make([]DiffTreeNode, 0, cap(nodeSlab))
		}
		nodeSlab = append(nodeSlab, n)
		return &nodeSlab[len(nodeSlab)-1]
	}
	root := allocNode(DiffTreeNode{Dir: true})
	dirs := make(map[string]*DiffTreeNode, len(files)/2+2)
	dirs[""] = root
	var dirOf func(p string) *DiffTreeNode
	dirOf = func(p string) *DiffTreeNode {
		if d, ok := dirs[p]; ok {
			return d
		}
		parent, name := path.Split(p)
		d := allocNode(DiffTreeNode{Key: "d:" + p, Name: name, Path: p, Dir: true})
		dirs[p] = d
		up := dirOf(strings.TrimSuffix(parent, "/"))
		up.Children = append(up.Children, d)
		return d
	}
	seen := make(map[string]struct{}, len(files))
	for i := range files {
		f := &files[i]
		p := strings.Trim(f.Path, "/")
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		parent, name := path.Split(p)
		dir := dirOf(strings.TrimSuffix(parent, "/"))
		dir.Children = append(dir.Children, allocNode(DiffTreeNode{Key: "f:" + p, Name: name, Path: p, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions, Generated: f.Generated}))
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
			if cmp := compareFoldASCII(a.Name, b.Name); cmp != 0 {
				return cmp < 0
			}
			return a.Name < b.Name
		})
	}
	finish(root)
	return root.Children
}

// compareFoldASCII compares a and b case-insensitively like strings.Compare(strings.ToLower(a), strings.ToLower(b)), with zero allocations for ASCII strings.
func compareFoldASCII(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		ca, cb := a[i], b[i]
		if ca >= 0x80 || cb >= 0x80 {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
	}
	for i := n; i < len(a); i++ {
		if a[i] >= 0x80 {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
	}
	for i := n; i < len(b); i++ {
		if b[i] >= 0x80 {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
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
