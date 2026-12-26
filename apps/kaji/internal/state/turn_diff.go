package state

import (
	"crypto/sha1"
	"encoding/hex"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnDiff is one session turn the diff pane can scope to: the checkpoints taken when it started and ended (t3code's turn diff summaries).
type TurnDiff struct {
	TurnID string
	// Number counts the session's turns with a checkpoint from 1, oldest first, among the rows loaded.
	Number int
	// PromptSeq is the sequence of the row that opened the turn and holds its checkpoints.
	PromptSeq int64
	Prompt    string
	FromRef   string
	// ToRef is empty while the turn runs: the diff then compares with the working tree.
	ToRef string
	Stat  *protocol.TurnDiffStat
}

// Running reports that the turn has no end checkpoint yet.
func (t TurnDiff) Running() bool { return t.ToRef == "" }

func sameTurnDiffs(a, b []TurnDiff) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 || unsafe.SliceData(a) == unsafe.SliceData(b) {
		return true
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.TurnID != y.TurnID || x.Number != y.Number || x.PromptSeq != y.PromptSeq ||
			x.Prompt != y.Prompt || x.FromRef != y.FromRef || x.ToRef != y.ToRef {
			return false
		}
		if (x.Stat == nil) != (y.Stat == nil) || (x.Stat != nil && *x.Stat != *y.Stat) {
			return false
		}
	}
	return true
}

// TurnDiffs lists the turns of a session's timeline that have a start checkpoint, newest first. A turn without an end checkpoint is listed only when it is the latest, since only the running turn can still be compared with the working tree.
func TurnDiffs(rows []protocol.TimelineRow) []TurnDiff {
	var out []TurnDiff
	for i := range rows {
		r := &rows[i]
		if r.Retired || r.Item.CheckpointRef == "" || r.Item.TurnID == "" {
			continue
		}
		prompt := strings.TrimSpace(r.Item.Text)
		if nl := strings.IndexByte(prompt, '\n'); nl >= 0 {
			prompt = prompt[:nl]
		}
		out = append(out, TurnDiff{TurnID: r.Item.TurnID, PromptSeq: r.Sequence, Prompt: prompt, FromRef: r.Item.CheckpointRef, ToRef: r.Item.EndCheckpointRef, Stat: r.Item.TurnDiff})
	}
	kept := out[:0]
	for i, t := range out {
		if t.ToRef == "" && i != len(out)-1 {
			continue
		}
		kept = append(kept, t)
	}
	for i := range kept {
		kept[i].Number = i + 1
	}
	slices.Reverse(kept)
	return kept
}

// ReconcileTurnSelection keeps a selected turn while the session still has it and falls back to the latest turn ("") once it is gone, such as after a rewind (t3code diffPanelStore reconcileTurnSelection).
func ReconcileTurnSelection(selected string, turns []TurnDiff) string {
	if selected == "" {
		return ""
	}
	for _, t := range turns {
		if t.TurnID == selected {
			return selected
		}
	}
	return ""
}

// DiffFileFingerprint identifies a changed file's current content: git's blob id of its new text, or of the text a deleted file had, whether the diff carries that text or only its id, else a hash of its patch and counts. Marking a file viewed remembers it, so a later change reopens the file, while loading its diff does not.
func DiffFileFingerprint(f protocol.CheckoutDiffFile) string {
	switch {
	case f.NewBlob != "":
		return f.NewBlob
	case f.NewContent != "" || (f.Patch == "" && f.Status != "deleted" && !f.Binary && !f.TooLarge && !f.Deferred):
		return gitBlobSHA1Hex(f.NewContent)
	case f.Status == "deleted" && f.OldBlob != "":
		return "deleted " + f.OldBlob
	case f.Status == "deleted" && f.OldContent != "":
		return "deleted " + gitBlobSHA1Hex(f.OldContent)
	}
	// A new file is untracked in the working tree and added once a turn's snapshot or the index has it; the content is the same, so is the fingerprint.
	status := f.Status
	if status == "untracked" {
		status = "added"
	}
	h := sha1.New()
	var hdr [64]byte
	b := hdr[:0]
	b = append(b, status...)
	b = append(b, 0)
	b = strconv.AppendInt(b, int64(f.Additions), 10)
	b = append(b, 0)
	b = strconv.AppendInt(b, int64(f.Deletions), 10)
	b = append(b, 0)
	h.Write(b)
	if len(f.Patch) > 0 {
		h.Write(unsafe.Slice(unsafe.StringData(f.Patch), len(f.Patch)))
	}
	var sum [sha1.Size]byte
	var dst [sha1.Size * 2]byte
	hex.Encode(dst[:], h.Sum(sum[:0]))
	return string(dst[:])
}

func gitBlobSHA1Hex(content string) string {
	h := sha1.New()
	var hdr [32]byte
	b := append(hdr[:0], "blob "...)
	b = strconv.AppendInt(b, int64(len(content)), 10)
	b = append(b, 0)
	h.Write(b)
	if len(content) > 0 {
		h.Write(unsafe.Slice(unsafe.StringData(content), len(content)))
	}
	var sum [sha1.Size]byte
	var dst [sha1.Size * 2]byte
	hex.Encode(dst[:], h.Sum(sum[:0]))
	return string(dst[:])
}

// diffReviewMaxEntries bounds the remembered collapsed scopes and viewed files; the oldest go first.
const diffReviewMaxEntries = 400

// DiffCollapsedScope is the files collapsed in one workspace's diff scope.
type DiffCollapsedScope struct {
	Paths []string `json:"paths"`
	At    int64    `json:"at"`
}

// DiffViewedMark is a file marked viewed, at the content it had then.
type DiffViewedMark struct {
	Fingerprint string `json:"fingerprint"`
	At          int64  `json:"at"`
}

// DiffReviewState holds the diff pane's review state: the turn it is scoped to, files collapsed per workspace and scope, files marked viewed per workspace, the Hide tests toggle, and the file order with its importance rankings.
type DiffReviewState struct {
	app *AppState
	// TurnID is the turn a DiffModeTurn diff shows, "" for the latest.
	TurnID *core.Signal[string]
	// Error is the typed failure of the last diff, such as CHECKPOINT_MISSING; nil when it loaded.
	Error *core.Signal[*protocol.CheckoutError]
	// Loading is true from the selection of a workspace until its diff has been read.
	Loading *core.Signal[bool]
	// of is the request DiffFiles answers.
	of protocol.CheckoutDiffRequest
	// HideTests leaves test files out of the tree and the stacked diffs.
	HideTests *core.Persisted[bool]
	// WrapLines wraps the long lines of the desktop's diffs and file editor instead of scrolling them sideways.
	WrapLines *core.Persisted[bool]
	// Turns are the selected session's turns with checkpoints, newest first.
	Turns *core.Memo[[]TurnDiff]
	// Order is how the pane stacks the files: DiffOrderTree or DiffOrderImportance.
	Order *core.Persisted[string]
	// keys runs a Review key (shortcuts_review.go) in the Review pane on screen, nil while none shows; pendingKey is a key run from the command center that waits for the pane it opened.
	keys       func(id string) bool
	keysGen    int
	pendingKey string

	// drafts are the review notes being written, by host and checkout.
	drafts *core.Signal[map[string]protocol.ReviewNote]

	// modes is the compare mode the user last picked per workspace (ChooseMode), which the pane shows again when the workspace is selected.
	modes *core.Persisted[map[string]protocol.CheckoutDiffMode]

	collapsed *core.Persisted[map[string]DiffCollapsedScope]
	viewed    *core.Persisted[map[string]DiffViewedMark]
	// ranked is the latest importance ranking per RankScope, and applied the one the pane shows there.
	ranked  *core.Persisted[map[string]DiffRankedOrder]
	applied *core.Persisted[map[string]DiffRankedOrder]
}

func newDiffReviewState(cx *core.Scope, s *AppState) *DiffReviewState {
	d := &DiffReviewState{
		app:       s,
		TurnID:    core.NewSignal(cx, ""),
		Error:     core.NewSignal[*protocol.CheckoutError](cx, nil),
		Loading:   core.NewSignal(cx, false),
		drafts:    core.NewSignalFunc(cx, map[string]protocol.ReviewNote{}, nil),
		HideTests: core.NewPersisted(cx, "kaji.diffHideTests", false, core.PersistOptions{}),
		WrapLines: core.NewPersisted(cx, "kaji.wrapLongLines", false, core.PersistOptions{}),
		collapsed: core.NewPersisted(cx, "kaji.diffCollapsed", map[string]DiffCollapsedScope{}, core.PersistOptions{}),
		viewed:    core.NewPersisted(cx, "kaji.diffViewed", map[string]DiffViewedMark{}, core.PersistOptions{}),
		Order:     core.NewPersisted(cx, "kaji.diffFileOrder", DiffOrderTree, core.PersistOptions{}),
		ranked:    core.NewPersisted(cx, "kaji.diffRankedOrder", map[string]DiffRankedOrder{}, core.PersistOptions{}),
		applied:   core.NewPersisted(cx, "kaji.diffAppliedOrder", map[string]DiffRankedOrder{}, core.PersistOptions{}),
		modes:     core.NewPersisted(cx, "kaji.diffModeByWorkspace", map[string]protocol.CheckoutDiffMode{}, core.PersistOptions{}),
	}
	// Selecting a workspace shows the compare mode last picked there, Branch vs base where none was.
	cx.Effect(func() {
		wsID := s.SelectedWorkspaceID.Get()
		cx.Untrack(func() {
			mode := RememberedDiffMode(d.modes.Get(), wsID)
			if mode == protocol.DiffModeTurn {
				d.TurnID.Set("")
			}
			s.DiffMode.Set(mode)
		})
	})
	var (
		cachedSession       string
		cachedApplySeq      uint64
		cachedCheckpointSeq uint64
		cachedTurns         []TurnDiff
	)
	d.Turns = core.NewMemoFunc(cx, func() []TurnDiff {
		sessionID := s.SelectedSessionID.Get()
		if sessionID == "" {
			cachedSession = ""
			cachedTurns = nil
			return nil
		}
		rows := s.TimelineSignal(sessionID).Get()
		if meta := s.timelineMeta[sessionID]; meta != nil && sessionID == cachedSession &&
			meta.applySeq != cachedApplySeq && meta.checkpointSeq == cachedCheckpointSeq &&
			meta.slicePtr == sliceDataPtr(rows) && meta.sliceLen == len(rows) {
			cachedApplySeq = meta.applySeq
			return cachedTurns
		}
		turns := TurnDiffs(rows)
		cachedSession = sessionID
		cachedTurns = turns
		if meta := s.timelineMeta[sessionID]; meta != nil {
			cachedApplySeq = meta.applySeq
			cachedCheckpointSeq = meta.checkpointSeq
		} else {
			cachedApplySeq = 0
			cachedCheckpointSeq = 0
		}
		return turns
	}, sameTurnDiffs)
	// A turn that disappears, by a rewind or a switch to another session, hands the scope back to the latest turn.
	cx.Effect(func() {
		turns := d.Turns.Get()
		cur := core.Untracked(cx, d.TurnID.Get)
		if next := ReconcileTurnSelection(cur, turns); next != cur {
			d.TurnID.Set(next)
		}
	})
	return d
}

// SelectedTurn is the turn the diff pane's turn scope shows: TurnID's, else the latest; nil when the session has no turn with a checkpoint.
func (d *DiffReviewState) SelectedTurn() *TurnDiff {
	turns := d.Turns.Get()
	if len(turns) == 0 {
		return nil
	}
	id := d.TurnID.Get()
	for i := range turns {
		if turns[i].TurnID == id {
			t := turns[i]
			return &t
		}
	}
	t := turns[0]
	return &t
}

// TurnByID finds one of the selected session's turns.
func (d *DiffReviewState) TurnByID(turnID string) *TurnDiff {
	for _, t := range d.Turns.Get() {
		if t.TurnID == turnID {
			return &t
		}
	}
	return nil
}

// ScopeKey names the diff the pane shows, for remembering collapsed files: the compare mode, or the turn for a turn diff. It tracks the selection.
func (d *DiffReviewState) ScopeKey() string {
	mode := d.app.DiffMode.Get()
	if mode != protocol.DiffModeTurn {
		return string(mode)
	}
	if t := d.SelectedTurn(); t != nil {
		return "turn:" + t.TurnID
	}
	return string(mode)
}

// Request fills a diff request's mode and turn checkpoints from the pane's scope, without tracking. ok is false for a turn scope with no turn to show.
func (d *DiffReviewState) Request(req protocol.CheckoutDiffRequest) (protocol.CheckoutDiffRequest, bool) {
	req.Mode = d.app.DiffMode.GetUntracked()
	if req.Mode != protocol.DiffModeTurn {
		return req, true
	}
	t := core.Untracked(d.app.Scope, d.SelectedTurn)
	if t == nil {
		return req, false
	}
	req.FromRef, req.ToRef = t.FromRef, t.ToRef
	return req, true
}

// Show puts the answer to req on screen.
func (d *DiffReviewState) Show(req protocol.CheckoutDiffRequest, resp protocol.CheckoutDiffResponse) {
	d.of = req
	d.Loading.Set(false)
	d.app.DiffFiles.Set(resp.Files)
	d.Error.Set(resp.Error)
}

// Shows reports whether the answer to req is on screen.
func (d *DiffReviewState) Shows(req protocol.CheckoutDiffRequest) bool {
	return reflect.DeepEqual(d.of, req)
}

// ReadFailed records that req could not be answered. An answer it had before stays on screen; without one, the pane says why instead of that nothing changed.
func (d *DiffReviewState) ReadFailed(req protocol.CheckoutDiffRequest, err error) {
	d.Loading.Set(false)
	if d.Shows(req) {
		return
	}
	d.of = protocol.CheckoutDiffRequest{}
	d.app.DiffFiles.Set(nil)
	d.Error.Set(&protocol.CheckoutError{Code: protocol.CheckoutErrUnknown, Message: locales.DiffReadFailed(d.app.Scope, d.app.failureReason(err))})
}

// Retry reads the diff again after it failed.
func (d *DiffReviewState) Retry() {
	d.clear()
	if ws := core.Untracked(d.app.Scope, d.app.SelectedWorkspace); ws != nil {
		d.app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
	}
}

// clear forgets the diff shown, which another one is about to replace.
func (d *DiffReviewState) clear() {
	d.of = protocol.CheckoutDiffRequest{}
	if len(d.app.DiffFiles.GetUntracked()) > 0 {
		d.app.DiffFiles.Set(nil)
	}
	if d.Error.GetUntracked() != nil {
		d.Error.Set(nil)
	}
	d.Loading.Set(true)
}

// Draft is the review note being written in the checkout shown, with what was typed as its body; ok is false when there is none (tracked). It stays while another pane, workspace or host is on screen.
func (d *DiffReviewState) Draft() (n protocol.ReviewNote, ok bool) {
	n, ok = d.drafts.Get()[d.draftKey()]
	return n, ok
}

// SetDraft keeps n as the review note being written in the checkout shown.
func (d *DiffReviewState) SetDraft(n protocol.ReviewNote) {
	d.app.Scope.Untrack(func() {
		next := maps.Clone(d.drafts.Get())
		next[d.draftKey()] = n
		d.drafts.Set(next)
	})
}

// DropDraft forgets the review note being written in the checkout shown, once it is saved or cancelled.
func (d *DiffReviewState) DropDraft() {
	d.app.Scope.Untrack(func() {
		next := maps.Clone(d.drafts.Get())
		delete(next, d.draftKey())
		d.drafts.Set(next)
	})
}

func (d *DiffReviewState) draftKey() string {
	return d.app.ActiveHostID.Get() + "/" + d.app.CheckoutID()
}

// OpenTurn shows one turn's changes in the diff pane, as the chat's turn chip does; "" opens the latest turn.
func (d *DiffReviewState) OpenTurn(turnID string) {
	d.TurnID.Set(turnID)
	d.app.DiffMode.Set(protocol.DiffModeTurn)
	d.app.SelectedDiffPath.Set("")
	if d.app.SplitPane.GetUntracked() != PaneDiff {
		d.app.ActivePane.Set(PaneDiff)
	}
}

// ChooseMode shows mode, the latest turn for DiffModeTurn or turnID's, and remembers it as the selected workspace's choice.
func (d *DiffReviewState) ChooseMode(mode protocol.CheckoutDiffMode, turnID string) {
	if mode == protocol.DiffModeTurn {
		d.TurnID.Set(turnID)
	}
	d.app.DiffMode.Set(mode)
	wsID := d.app.SelectedWorkspaceID.GetUntracked()
	if wsID == "" {
		return
	}
	_ = d.modes.Update(func(cur map[string]protocol.CheckoutDiffMode) map[string]protocol.CheckoutDiffMode {
		next := make(map[string]protocol.CheckoutDiffMode, len(cur)+1)
		for k, v := range cur {
			next[k] = v
		}
		next[wsID] = mode
		return next
	})
}

// RememberedDiffMode is the compare mode the Review pane opens a workspace on: the one last picked there, else Branch vs base (DiffModeAll), the branch's whole change, uncommitted edits included. Workspaces from before modes were remembered, and modes this version no longer knows, get the default.
func RememberedDiffMode(modes map[string]protocol.CheckoutDiffMode, wsID string) protocol.CheckoutDiffMode {
	switch mode := modes[wsID]; mode {
	case protocol.DiffModeAll, protocol.DiffModeWorkingTree, protocol.DiffModeStaged, protocol.DiffModeBranchBase, protocol.DiffModeTurn:
		return mode
	}
	return protocol.DiffModeAll
}

func collapsedKey(wsID, scope string) string { return wsID + "\x00" + scope }

func viewedKey(wsID, path string) string { return wsID + "\x00" + path }

// Collapsed reports whether a file is collapsed in the workspace's current diff scope. A file marked viewed whose content changed since shows again.
func (d *DiffReviewState) Collapsed(wsID string, f protocol.CheckoutDiffFile) bool {
	if d.ViewedChanged(wsID, f) {
		return false
	}
	collapsed := d.collapsed.Get()
	if len(collapsed) == 0 {
		return false
	}
	scope := collapsed[collapsedKey(wsID, d.ScopeKey())]
	return slices.Contains(scope.Paths, f.Path)
}

// SetCollapsed collapses or expands a file in the workspace's current diff scope.
func (d *DiffReviewState) SetCollapsed(wsID, path string, collapsed bool) {
	key := collapsedKey(wsID, core.Untracked(d.app.Scope, d.ScopeKey))
	cur := core.Untracked(d.app.Scope, d.collapsed.Get)
	paths := slices.DeleteFunc(slices.Clone(cur[key].Paths), func(p string) bool { return p == path })
	if collapsed {
		paths = append(paths, path)
	}
	next := make(map[string]DiffCollapsedScope, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	if len(paths) == 0 {
		delete(next, key)
	} else {
		next[key] = DiffCollapsedScope{Paths: paths, At: time.Now().UnixMilli()}
	}
	_ = d.collapsed.Set(pruneOldest(next, func(v DiffCollapsedScope) int64 { return v.At }))
}

// Viewed reports whether a file is marked viewed at its current content.
func (d *DiffReviewState) Viewed(wsID string, f protocol.CheckoutDiffFile) bool {
	viewed := d.viewed.Get()
	if len(viewed) == 0 {
		return false
	}
	m, ok := viewed[viewedKey(wsID, f.Path)]
	return ok && m.Fingerprint == DiffFileFingerprint(f)
}

// ViewedChanged reports a file marked viewed whose content changed since (t3code's "Changed" state).
func (d *DiffReviewState) ViewedChanged(wsID string, f protocol.CheckoutDiffFile) bool {
	viewed := d.viewed.Get()
	if len(viewed) == 0 {
		return false
	}
	m, ok := viewed[viewedKey(wsID, f.Path)]
	return ok && m.Fingerprint != DiffFileFingerprint(f)
}

// SetViewed marks a file viewed at its current content and collapses it, or clears the mark and expands it.
func (d *DiffReviewState) SetViewed(wsID string, f protocol.CheckoutDiffFile, viewed bool) {
	cur := core.Untracked(d.app.Scope, d.viewed.Get)
	next := make(map[string]DiffViewedMark, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	key := viewedKey(wsID, f.Path)
	if viewed {
		next[key] = DiffViewedMark{Fingerprint: DiffFileFingerprint(f), At: time.Now().UnixMilli()}
	} else {
		delete(next, key)
	}
	_ = d.viewed.Set(pruneOldest(next, func(v DiffViewedMark) int64 { return v.At }))
	d.SetCollapsed(wsID, f.Path, viewed)
}

// pruneOldest drops the oldest entries beyond diffReviewMaxEntries.
func pruneOldest[V any](m map[string]V, at func(V) int64) map[string]V {
	return pruneOldestTo(m, diffReviewMaxEntries, at)
}

// pruneOldestTo drops the oldest entries beyond maxEntries.
func pruneOldestTo[V any](m map[string]V, maxEntries int, at func(V) int64) map[string]V {
	if len(m) <= maxEntries {
		return m
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return at(m[keys[i]]) < at(m[keys[j]]) })
	for _, k := range keys[:len(m)-maxEntries] {
		delete(m, k)
	}
	return m
}
