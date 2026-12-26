package state

import (
	"crypto/sha1"
	"encoding/hex"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The diff pane's file orders: the path tree, or the importance order the daemon ranks once a turn ends.
const (
	DiffOrderTree       = "tree"
	DiffOrderImportance = "importance"
)

// diffOrderMaxEntries bounds the remembered rankings and applied orders, which hold up to protocol.DiffRankMaxFiles paths each; the oldest go first.
const diffOrderMaxEntries = 40

// DiffRankedOrder is a file order for one diff scope, ranked for the diff whose files hash to Hash.
type DiffRankedOrder struct {
	Hash  string   `json:"hash"`
	Paths []string `json:"paths"`
	At    int64    `json:"at"`
}

// DiffOrderHash identifies a diff's set of changed files and their stats, so a ranking is only offered for the diff it was made from.
func DiffOrderHash(files []protocol.CheckoutDiffFile) string {
	n := len(files)
	if n == 0 {
		sum := sha1.Sum(nil)
		return hex.EncodeToString(sum[:])
	}
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	slices.SortFunc(idx, func(i, j int) int {
		a, b := &files[i], &files[j]
		if a.Path != b.Path {
			if a.Path < b.Path {
				return -1
			}
			return 1
		}
		if a.Status != b.Status {
			if a.Status < b.Status {
				return -1
			}
			return 1
		}
		// Match lexicographical ordering of strconv.Itoa(Additions)+"\x00"+strconv.Itoa(Deletions).
		if a.Additions != b.Additions {
			var ba, bb [24]byte
			sa := string(strconv.AppendInt(ba[:0], int64(a.Additions), 10))
			sb := string(strconv.AppendInt(bb[:0], int64(b.Additions), 10))
			if sa < sb {
				return -1
			}
			return 1
		}
		if a.Deletions != b.Deletions {
			var ba, bb [24]byte
			sa := string(strconv.AppendInt(ba[:0], int64(a.Deletions), 10))
			sb := string(strconv.AppendInt(bb[:0], int64(b.Deletions), 10))
			if sa < sb {
				return -1
			}
			return 1
		}
		return 0
	})
	h := sha1.New()
	var buf [128]byte
	for _, i := range idx {
		f := &files[i]
		b := buf[:0]
		b = append(b, f.Path...)
		b = append(b, 0)
		b = append(b, f.Status...)
		b = append(b, 0)
		b = strconv.AppendInt(b, int64(f.Additions), 10)
		b = append(b, 0)
		b = strconv.AppendInt(b, int64(f.Deletions), 10)
		b = append(b, '\n')
		h.Write(b)
	}
	var sum [sha1.Size]byte
	return hex.EncodeToString(h.Sum(sum[:0]))
}

// DiffRankFiles is the ranking request's view of a diff: each path once with its stats, a path's staged and unstaged entries summed.
func DiffRankFiles(files []protocol.CheckoutDiffFile) []protocol.CheckoutDiffRankFile {
	out := make([]protocol.CheckoutDiffRankFile, 0, len(files))
	at := map[string]int{}
	for _, f := range files {
		if i, ok := at[f.Path]; ok {
			out[i].Additions += f.Additions
			out[i].Deletions += f.Deletions
			out[i].Generated = out[i].Generated || f.Generated
			continue
		}
		at[f.Path] = len(out)
		out = append(out, protocol.CheckoutDiffRankFile{Path: f.Path, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions, Generated: f.Generated})
	}
	return out
}

// RankScope names the diff the pane shows for remembering its file order: the checkout and ScopeKey, and for a diff that is not a turn's, the HEAD it was read at. It tracks the selection.
func (d *DiffReviewState) RankScope() string {
	if d.app.SelectedWorkspace() == nil {
		return ""
	}
	scope := d.app.CheckoutID() + "\x00" + d.ScopeKey()
	if d.app.DiffMode.Get() != protocol.DiffModeTurn {
		if st := d.app.CheckoutStatus.Get(); st != nil {
			scope += "@" + st.HeadSHA
		}
	}
	return scope
}

// RankSettled reports whether the diff the pane shows has stopped changing for now, which is when ranking it is worth asking for: a turn diff once the turn ended, any other diff while the session on screen is not running a turn. It tracks the selection.
func (d *DiffReviewState) RankSettled() bool {
	if d.app.DiffMode.Get() == protocol.DiffModeTurn {
		t := d.SelectedTurn()
		return t != nil && !t.Running()
	}
	return !d.app.SelectedSessionRunning()
}

// Ranked is the ranking stored for a scope, if any.
func (d *DiffReviewState) Ranked(scope string) (DiffRankedOrder, bool) {
	r, ok := d.ranked.Get()[scope]
	return r, ok
}

// AppliedOrder is the importance order the pane shows for the current scope; nil until one was applied.
func (d *DiffReviewState) AppliedOrder() []string {
	return d.applied.Get()[d.RankScope()].Paths
}

// StoreRanking keeps a scope's ranking for the diff with the given hash. apply also shows it at once, which the pane asks for only while the reader has not started on the scope; otherwise the order waits behind PendingOrder's button.
func (d *DiffReviewState) StoreRanking(scope, hash string, paths []string, apply bool) {
	if scope == "" {
		return
	}
	order := DiffRankedOrder{Hash: hash, Paths: slices.Clone(paths), At: time.Now().UnixMilli()}
	_ = d.ranked.Set(withEntry(core.Untracked(d.app.Scope, d.ranked.Get), scope, order))
	if apply {
		d.applyOrder(scope, order)
	}
}

// PendingOrder is the ranking of the shown diff when it orders its files differently from what the pane shows, which the "Apply updated file order" button offers; nil otherwise. It tracks.
func (d *DiffReviewState) PendingOrder(files []protocol.CheckoutDiffFile) []string {
	scope := d.RankScope()
	r, ok := d.ranked.Get()[scope]
	if !ok || r.Hash != DiffOrderHash(files) {
		return nil
	}
	if slices.Equal(OrderedPaths(files, r.Paths), OrderedPaths(files, d.applied.Get()[scope].Paths)) {
		return nil
	}
	return r.Paths
}

// ApplyPending shows the pending ranking of the current scope.
func (d *DiffReviewState) ApplyPending() {
	scope := core.Untracked(d.app.Scope, d.RankScope)
	if r, ok := core.Untracked(d.app.Scope, d.ranked.Get)[scope]; ok {
		d.applyOrder(scope, r)
	}
}

func (d *DiffReviewState) applyOrder(scope string, order DiffRankedOrder) {
	order.At = time.Now().UnixMilli()
	_ = d.applied.Set(withEntry(core.Untracked(d.app.Scope, d.applied.Get), scope, order))
}

// withEntry copies m with key set to v, the oldest entries pruned.
func withEntry(m map[string]DiffRankedOrder, key string, v DiffRankedOrder) map[string]DiffRankedOrder {
	next := make(map[string]DiffRankedOrder, len(m)+1)
	for k, e := range m {
		next[k] = e
	}
	next[key] = v
	return pruneOldestTo(next, diffOrderMaxEntries, func(e DiffRankedOrder) int64 { return e.At })
}

// OrderedPaths lists the distinct paths of files in the order the pane stacks them: the paths order names first, in its order, then the rest in file tree order, and generated files after all the others.
func OrderedPaths(files []protocol.CheckoutDiffFile, order []string) []string {
	if len(files) == 0 {
		return nil
	}
	generated := make(map[string]bool, len(files))
	hasGenerated := false
	for i := range files {
		f := &files[i]
		if f.Generated {
			hasGenerated = true
			generated[f.Path] = true
		} else if _, ok := generated[f.Path]; !ok {
			generated[f.Path] = false
		}
	}
	out := make([]string, 0, len(generated))
	listed := make(map[string]bool, len(generated))
	add := func(p string) {
		if _, ok := generated[p]; ok && !listed[p] {
			listed[p] = true
			out = append(out, p)
		}
	}
	for _, p := range order {
		add(p)
	}
	for _, p := range DiffTreeFiles(BuildDiffTree(files)) {
		add(p)
	}
	if hasGenerated {
		sort.SliceStable(out, func(i, j int) bool { return !generated[out[i]] && generated[out[j]] })
	}
	return out
}
