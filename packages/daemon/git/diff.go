//go:build !js

package git

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Size caps mirror Paseo's checkout-git.ts (PER_FILE_DIFF_MAX_BYTES / TOTAL_DIFF_MAX_BYTES).
const (
	perFileDiffMaxBytes  = 1 << 20
	totalDiffMaxBytes    = 2 << 20
	fileContentMaxBytes  = 512 * 1024
	binarySniffBytes     = 8000
	emptyTreeObjectID    = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	diffRefWorktree      = ""
	diffRefIndex         = ":0"
	diffStatusUntracked  = "untracked"
	diffStatusModified   = "modified"
	diffStatusAdded      = "added"
	diffStatusDeleted    = "deleted"
	diffStatusRenamed    = "renamed"
	diffNumstatBinaryTag = "-"
)

// DiffOptions selects what Diff compares.
type DiffOptions struct {
	Mode             protocol.CheckoutDiffMode
	BaseRef          string
	IgnoreWhitespace bool
	// FromRef and ToRef are a DiffModeTurn diff's checkpoints; ToRef empty compares with the working tree.
	FromRef, ToRef string
	// Paths narrows the diff to these files; LoadGenerated loads large generated files' contents instead of leaving them Deferred, and with Paths also the files a full diff has no room for.
	Paths         []string
	LoadGenerated bool
	// StatOnly skips loading patches, file contents, blobs, and generated-file attributes, returning only file paths, status, and line counts.
	StatOnly bool
}

// diffSpec is one tracked comparison: args are the git diff arguments that select both sides, oldRef/newRef read file contents (newRef "" is the working tree, ":0" the index).
type diffSpec struct {
	args   []string
	oldRef string
	newRef string
	staged bool
	paths  []string
	// loadGenerated keeps the contents of generated files above generatedDiffMaxLines changed lines.
	loadGenerated bool
	statOnly      bool
	// keepBlobs preserves OldBlob/NewBlob on all entries so parallel diff phases can reconcile a shared budget before stripping them.
	keepBlobs bool
}

type numstatEntry struct {
	add, del int
	binary   bool
}

// diffBudget enforces the total size cap across all files of one diff.
type diffBudget struct {
	remaining int
	exhausted bool
}

// newDiffBudget is the cap for one diff. Files asked for by path always fit: a path has two entries at most, such as a staged and an unstaged one, and the caps per file keep each of them within totalDiffMaxBytes.
func newDiffBudget(paths []string, load bool) *diffBudget {
	n := totalDiffMaxBytes
	if load && len(paths) > 0 {
		n *= 2 * len(paths)
	}
	return &diffBudget{remaining: n}
}

func (b *diffBudget) take(n int) bool {
	if b.exhausted || n > b.remaining {
		b.exhausted = true
		return false
	}
	b.remaining -= n
	return true
}

// give returns bytes a file took but no longer holds.
func (b *diffBudget) give(n int) {
	b.remaining += n
}

func diffOptionsFlightKey(topLevel string, mode protocol.CheckoutDiffMode, opts DiffOptions) string {
	var b strings.Builder
	b.Grow(len(topLevel) + len(mode) + len(opts.BaseRef) + len(opts.FromRef) + len(opts.ToRef) + 32)
	b.WriteString(topLevel)
	b.WriteByte(0)
	b.WriteString(string(mode))
	b.WriteByte(0)
	b.WriteString(opts.BaseRef)
	b.WriteByte(0)
	b.WriteString(opts.FromRef)
	b.WriteByte(0)
	b.WriteString(opts.ToRef)
	b.WriteByte(0)
	if opts.IgnoreWhitespace {
		b.WriteByte('w')
	}
	if opts.LoadGenerated {
		b.WriteByte('g')
	}
	if opts.StatOnly {
		b.WriteByte('s')
	}
	for _, p := range opts.Paths {
		b.WriteByte(0)
		b.WriteString(p)
	}
	return b.String()
}

// reconcilePhaseBudget enforces the shared diff budget across a phase that ran in parallel with its own
// tentative budget, deferring any tail entries that exceed the remaining shared budget and stripping
// blob IDs from finalized non-deferred entries.
func reconcilePhaseBudget(cwd string, files []protocol.CheckoutDiffFile, isWorktree bool, initCap int, phaseBudget, shared *diffBudget) []protocol.CheckoutDiffFile {
	if len(files) == 0 {
		return files
	}
	phaseUsed := initCap - phaseBudget.remaining
	if !shared.exhausted && !phaseBudget.exhausted && phaseUsed <= shared.remaining {
		shared.remaining -= phaseUsed
		for i := range files {
			f := &files[i]
			if !f.Deferred && !f.TooLarge && !isBinaryImage(f) {
				f.OldBlob, f.NewBlob = "", ""
			}
		}
		return files
	}
	for i := range files {
		f := &files[i]
		if f.Binary || f.TooLarge {
			if !f.TooLarge && !isBinaryImage(f) {
				f.OldBlob, f.NewBlob = "", ""
			}
			continue
		}
		if f.Deferred {
			if !f.Generated {
				shared.exhausted = true
			}
			continue
		}
		cost := len(f.Patch) + len(f.OldContent) + len(f.NewContent)
		if !shared.take(cost) {
			f.Deferred = true
			f.Patch, f.OldContent, f.NewContent = "", "", ""
			if isWorktree && f.Status != diffStatusDeleted && f.NewBlob == "" {
				if raw, err := readWorkingFile(filepath.Join(cwd, f.Path)); err == nil {
					f.NewBlob = blobID(raw)
				}
			}
			continue
		}
		if !isBinaryImage(f) {
			f.OldBlob, f.NewBlob = "", ""
		}
	}
	return files
}

// DiffWithOptions names files from the repository root, wherever cwd is in it. It returns per-file diffs (old/new contents and unified patch) for the requested compare mode, honoring ignore-whitespace, binary detection, and per-file and total size caps.
func (s *Service) DiffWithOptions(ctx context.Context, cwd string, opts DiffOptions) (protocol.CheckoutDiffResponse, error) {
	mode := opts.Mode
	if mode == "" {
		mode = protocol.DiffModeWorkingTree
	}
	resp := protocol.CheckoutDiffResponse{Cwd: cwd, Mode: mode}
	layout, headID, ok := s.repoLayoutWithHeadID(ctx, cwd)
	if !ok {
		resp.Problem = cwd + " is not a git repository"
		return resp, nil
	}
	topLevel := layout.topLevel
	if len(opts.Paths) > 0 {
		opts.Paths = slices.Clone(opts.Paths)
		for i, p := range opts.Paths {
			opts.Paths[i] = rootName(p)
		}
	} else if mode == protocol.DiffModeBranchBase && ctx.Err() == nil {
		if base, found := s.comparisonBase(ctx, topLevel, opts.BaseRef); found && isHexOID(base) {
			if headOID, ok := readDirectCommitOIDWithHeadID(layout, "HEAD", headID); ok {
				bkey := branchDiffKey{
					commonDir:        layout.commonDir,
					baseOID:          strings.ToLower(base),
					headOID:          headOID,
					ignoreWhitespace: opts.IgnoreWhitespace,
					loadGenerated:    opts.LoadGenerated,
					statOnly:         opts.StatOnly,
				}
				if cachedFiles, cachedTrunc, hit := s.branchDiffs.get(bkey, layout); hit {
					resp.Files = cachedFiles
					resp.Truncated = cachedTrunc
					return resp, nil
				}
			}
		}
	}
	if ctx.Err() != nil {
		return s.diffWithOptionsUncached(ctx, cwd, topLevel, mode, opts)
	}
	key := diffOptionsFlightKey(topLevel, mode, opts)
	val, err := s.diffFlight.do(ctx, key, func(ctx context.Context) (any, error) {
		return s.diffWithOptionsUncached(ctx, topLevel, topLevel, mode, opts)
	})
	out, ok := val.(protocol.CheckoutDiffResponse)
	if !ok {
		return resp, err
	}
	out.Cwd = cwd
	out.Files = slices.Clone(out.Files)
	return out, err
}

func (s *Service) diffWithOptionsUncached(ctx context.Context, respCwd, cwd string, mode protocol.CheckoutDiffMode, opts DiffOptions) (protocol.CheckoutDiffResponse, error) {
	resp := protocol.CheckoutDiffResponse{Cwd: respCwd, Mode: mode}
	budget := newDiffBudget(opts.Paths, opts.LoadGenerated)
	ws := opts.IgnoreWhitespace
	// narrow applies the requested paths and generated-file loading to one comparison.
	narrow := func(spec diffSpec) diffSpec {
		spec.paths, spec.loadGenerated, spec.statOnly = opts.Paths, opts.LoadGenerated, opts.StatOnly
		return spec
	}

	// branchBase is where a branch comparison starts, noting a base that does not exist.
	branchBase := func() string {
		base, found := s.comparisonBase(ctx, cwd, opts.BaseRef)
		if !found && strings.TrimSpace(opts.BaseRef) != "" {
			resp.Problem = "base branch not found: " + opts.BaseRef
		}
		return base
	}

	var files []protocol.CheckoutDiffFile
	switch mode {
	case protocol.DiffModeStaged:
		staged, err := s.trackedDiff(ctx, cwd, narrow(diffSpec{args: []string{"diff", "--cached"}, oldRef: s.headOrEmptyTree(ctx, cwd), newRef: diffRefIndex, staged: true}), ws, budget)
		if err != nil {
			return resp, err
		}
		files = staged

	case protocol.DiffModeBranchBase:
		base := branchBase()
		layout, headID, hasLayout := s.repoLayoutWithHeadID(ctx, cwd)
		var (
			bkey     branchDiffKey
			canCache bool
			attrSt   gitAttrStamp
		)
		if hasLayout && isHexOID(base) {
			if headOID, ok := readDirectCommitOIDWithHeadID(layout, "HEAD", headID); ok {
				bkey = branchDiffKey{
					commonDir:        layout.commonDir,
					baseOID:          strings.ToLower(base),
					headOID:          headOID,
					pathsKey:         strings.Join(opts.Paths, "\x00"),
					ignoreWhitespace: ws,
					loadGenerated:    opts.LoadGenerated,
					statOnly:         opts.StatOnly,
				}
				canCache = true
				if cachedFiles, cachedTrunc, hit := s.branchDiffs.get(bkey, layout); hit {
					files = cachedFiles
					budget.exhausted = cachedTrunc
					break
				}
				if !opts.StatOnly {
					attrSt = readGitAttrStampLayout(layout)
				}
			}
		}
		tracked, err := s.trackedDiff(ctx, cwd, narrow(diffSpec{args: []string{"diff", base, "HEAD"}, oldRef: base, newRef: "HEAD"}), ws, budget)
		if err != nil {
			if ctx.Err() == nil && s.headOrEmptyTree(ctx, cwd) == emptyTreeObjectID {
				// Nothing has been committed yet.
				break
			}
			return resp, err
		}
		if canCache && ctx.Err() == nil {
			s.branchDiffs.set(bkey, attrSt, tracked, budget.exhausted)
		}
		files = tracked

	case protocol.DiffModeTurn:
		turn, typed, err := s.turnDiff(ctx, cwd, opts, budget)
		if err != nil {
			return resp, err
		}
		resp.Error = typed
		files = turn

	case protocol.DiffModeAll:
		base := branchBase()
		initCap := budget.remaining
		trackedBudget := &diffBudget{remaining: initCap}
		untrackedBudget := &diffBudget{remaining: initCap}
		var (
			tracked    []protocol.CheckoutDiffFile
			trackedErr error
			untracked  []protocol.CheckoutDiffFile
			wg         sync.WaitGroup
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			spec := narrow(diffSpec{args: []string{"diff", base}, oldRef: base, newRef: diffRefWorktree, keepBlobs: true})
			tracked, trackedErr = s.trackedDiff(ctx, cwd, spec, ws, trackedBudget)
		}()
		go func() {
			defer wg.Done()
			untracked = s.untrackedFiles(ctx, cwd, opts, untrackedBudget)
		}()
		wg.Wait()
		if trackedErr != nil {
			return resp, trackedErr
		}
		tracked = reconcilePhaseBudget(cwd, tracked, true, initCap, trackedBudget, budget)
		untracked = reconcilePhaseBudget(cwd, untracked, true, initCap, untrackedBudget, budget)
		files = mergeUntrackedIntoAll(tracked, untracked)

	default:
		return resp, fmt.Errorf("unknown diff mode %q: want %s, %s, %s, %s or %s", mode, protocol.DiffModeWorkingTree, protocol.DiffModeStaged, protocol.DiffModeBranchBase, protocol.DiffModeAll, protocol.DiffModeTurn)

	case protocol.DiffModeWorkingTree: // staged + unstaged + untracked
		head := s.headOrEmptyTree(ctx, cwd)
		initCap := budget.remaining
		stagedBudget := &diffBudget{remaining: initCap}
		unstagedBudget := &diffBudget{remaining: initCap}
		untrackedBudget := &diffBudget{remaining: initCap}
		var (
			staged    []protocol.CheckoutDiffFile
			stagedErr error
			unstaged  []protocol.CheckoutDiffFile
			unstErr   error
			untracked []protocol.CheckoutDiffFile
			wg        sync.WaitGroup
		)
		wg.Add(3)
		go func() {
			defer wg.Done()
			spec := narrow(diffSpec{args: []string{"diff", "--cached"}, oldRef: head, newRef: diffRefIndex, staged: true, keepBlobs: true})
			staged, stagedErr = s.trackedDiff(ctx, cwd, spec, ws, stagedBudget)
		}()
		go func() {
			defer wg.Done()
			// The index holds no single version of a conflicted file. --ours compares with the version of this branch, instead of a combined diff of both sides.
			spec := narrow(diffSpec{args: []string{"diff", "--ours"}, oldRef: diffRefIndex, newRef: diffRefWorktree, keepBlobs: true})
			unstaged, unstErr = s.trackedDiff(ctx, cwd, spec, ws, unstagedBudget)
		}()
		go func() {
			defer wg.Done()
			untracked = s.untrackedFiles(ctx, cwd, opts, untrackedBudget)
		}()
		wg.Wait()
		if err := cmp.Or(stagedErr, unstErr); err != nil {
			return resp, err
		}
		if len(staged) > 0 {
			staged = reconcilePhaseBudget(cwd, staged, false, initCap, stagedBudget, budget)
			files = append(files, staged...)
		}
		if len(unstaged) > 0 {
			unstaged = reconcilePhaseBudget(cwd, unstaged, true, initCap, unstagedBudget, budget)
			files = append(files, unstaged...)
		}
		if len(untracked) > 0 {
			untracked = reconcilePhaseBudget(cwd, untracked, true, initCap, untrackedBudget, budget)
			files = append(files, untracked...)
		}
	}
	resp.Files = files
	resp.Truncated = budget.exhausted
	if missing := s.missingPaths(ctx, cwd, opts.Paths, files); len(missing) > 0 && resp.Problem == "" {
		resp.Problem = "no such file: " + strings.Join(missing, ", ")
	}
	return resp, nil
}

// missingPaths are the paths that neither the diff, the checkout nor its last commit has, as a mistyped one.
func (s *Service) missingPaths(ctx context.Context, cwd string, paths []string, files []protocol.CheckoutDiffFile) []string {
	var missing []string
	for _, p := range paths {
		if slices.ContainsFunc(files, func(f protocol.CheckoutDiffFile) bool { return f.Path == p || f.OldPath == p }) {
			continue
		}
		if p != "" && !filepath.IsLocal(filepath.FromSlash(p)) {
			missing = append(missing, p)
			continue
		}
		if _, err := os.Lstat(filepath.Join(cwd, p)); err == nil {
			continue
		}
		if runGitOut(ctx, cwd, "ls-files", "-z", "--", rootPath(p)) != "" {
			continue
		}
		if _, err := runGit(ctx, cwd, "cat-file", "-e", "HEAD:"+p); err != nil {
			missing = append(missing, p)
		}
	}
	return missing
}

// rootPath is the pathspec of one file named from the repository root, as diffs name them.
func rootPath(p string) string { return ":(top,literal)" + p }

// rootName is p the way git names files, "" for the root itself. git does not clean the paths given to rootPath, such as ./main.go.
func rootName(p string) string {
	if p = path.Clean(filepath.ToSlash(p)); p == "." {
		return ""
	}
	return p
}

// comparisonBase resolves the commit the branch comparisons start from: the branch point from baseRef (default branch when empty), or baseRef itself, the local branch before origin's, without a common history. A base that resolves nowhere, as a renamed or deleted base branch, compares against HEAD, so the branch comparisons still show the uncommitted changes instead of failing; found is then false.
func (s *Service) comparisonBase(ctx context.Context, cwd, baseRef string) (base string, found bool) {
	if strings.TrimSpace(baseRef) == "" {
		baseRef = s.DefaultBranch(ctx, cwd)
	}
	if point, err := s.branchPoint(ctx, cwd, baseRef); err == nil {
		return point, true
	}
	for _, ref := range []string{s.branchRef(ctx, cwd, baseRef), "refs/remotes/origin/" + baseRef} {
		if s.resolvesToCommit(ctx, cwd, ref) {
			return ref, true
		}
	}
	return s.headOrEmptyTree(ctx, cwd), false
}

// branchPoint returns the commit where HEAD left base: its merge base with the local base or with origin's copy of it, whichever is newer. The local base is often behind origin, and the commits HEAD took from origin in the meantime are not its own.
func (s *Service) branchPoint(ctx context.Context, cwd, base string) (string, error) {
	localRef := s.branchRef(ctx, cwd, base)
	remoteRef := "refs/remotes/origin/" + base
	layout, hasLayout := s.repoLayout(ctx, cwd)
	if hasLayout {
		if exists, directOK := readDirectRefExists(layout, remoteRef); directOK && !exists {
			return s.mergeBaseCached(ctx, cwd, layout, hasLayout, localRef)
		}
	}
	var (
		local, remote  string
		err, remoteErr error
		wg             sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		local, err = s.mergeBaseCached(ctx, cwd, layout, hasLayout, localRef)
	}()
	go func() {
		defer wg.Done()
		remote, remoteErr = s.mergeBaseCached(ctx, cwd, layout, hasLayout, remoteRef)
	}()
	wg.Wait()
	if remoteErr != nil {
		return local, err
	}
	if err == nil {
		if local == remote || !s.IsAncestor(ctx, cwd, local, remote) {
			return local, nil
		}
	}
	return remote, nil
}

func (s *Service) mergeBaseCached(ctx context.Context, cwd string, layout repoLayout, hasLayout bool, ref string) (string, error) {
	if hasLayout {
		if headOID, ok1 := readDirectCommitOID(layout, "HEAD"); ok1 {
			if refOID, ok2 := readDirectCommitOID(layout, ref); ok2 {
				if headOID == refOID {
					return headOID, nil
				}
				if val, valid, hit := s.mergeBases.get(layout.commonDir, headOID, refOID); hit {
					if valid {
						return val, nil
					}
					return "", errors.New("no merge base")
				}
				mb, err := mergeBase(ctx, cwd, ref)
				if err == nil && isHexOID(mb) {
					s.mergeBases.set(layout.commonDir, headOID, refOID, mb, true)
				} else if finalNo(layout, err) {
					s.mergeBases.set(layout.commonDir, headOID, refOID, "", false)
				}
				return mb, err
			}
		}
	}
	return mergeBase(ctx, cwd, ref)
}

// finalNo reports whether err is git merge-base saying no for good. Anything else, such as a timeout or a commit that is not here yet, can turn out differently next time, and so can every no of a shallow clone, once more of its history is fetched.
func finalNo(layout repoLayout, err error) bool {
	if !isExitCode(err, 1) {
		return false
	}
	_, statErr := os.Stat(filepath.Join(layout.commonDir, "shallow"))
	return errors.Is(statErr, fs.ErrNotExist)
}

// mergeBase returns the merge base of ref and HEAD, or an error when they share no history or ref does not exist.
func mergeBase(ctx context.Context, cwd, ref string) (string, error) {
	out, err := runGit(ctx, cwd, "merge-base", ref, "HEAD")
	return strings.TrimSpace(out), err
}

// resolvesToCommit reports whether ref names a commit in cwd.
func (s *Service) resolvesToCommit(ctx context.Context, cwd, ref string) bool {
	_, err := runGit(ctx, cwd, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	return err == nil
}

// headOrEmptyTree returns HEAD, or git's empty tree in a repository without commits.
func (s *Service) headOrEmptyTree(ctx context.Context, cwd string) string {
	if layout, ok := s.repoLayout(ctx, cwd); ok {
		if h, ok := readDirectHeadOrEmptyTree(layout); ok {
			return h
		}
	}
	if _, err := runGit(ctx, cwd, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return emptyTreeObjectID
	}
	return "HEAD"
}

// patchFlags keep patches in git's own format, whatever the user has git show them, such as the output of difftastic.
var patchFlags = []string{"--no-ext-diff", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", "--submodule=short"}

func (s *Service) trackedDiff(ctx context.Context, cwd string, spec diffSpec, ignoreWhitespace bool, budget *diffBudget) ([]protocol.CheckoutDiffFile, error) {
	layout, _ := s.repoLayout(ctx, cwd)
	withPaths := func(args []string) []string {
		if len(spec.paths) == 0 {
			return args
		}
		args = append(args, "--")
		for _, p := range spec.paths {
			args = append(args, rootPath(p))
		}
		return args
	}
	var (
		files            []protocol.CheckoutDiffFile
		stats            map[string]numstatEntry
		preloadedPatches map[string]string
		numOK            bool
		gen              *generatedIndex
	)
	if !ignoreWhitespace && !spec.statOnly {
		// Combine --raw, --numstat, and -p into a single git invocation (bounded to maxCombinedDiffBytes).
		// If the combined output exceeds the cap, fall back cleanly to 2-phase metadata + chunked patches.
		combPatchArgs := append(append([]string{"--no-optional-locks"}, spec.args...), "--raw", "--numstat", "-p", "--no-abbrev", "-z", "-M")
		combPatchArgs = append(combPatchArgs, patchFlags...)
		out, truncated, err := runGitBounded(ctx, cwd, maxCombinedDiffBytes, withPaths(combPatchArgs)...)
		if err == nil && !truncated {
			files, stats, preloadedPatches = parseRawNumstatAndPatchZ(out, spec.staged)
			if len(files) == 0 {
				return nil, nil
			}
			numOK = true
		} else if !truncated && err != nil {
			return nil, err
		}
	}
	if !numOK && !ignoreWhitespace {
		// Combine --raw and --numstat into a single git invocation.
		combArgs := append(append([]string{"--no-optional-locks"}, spec.args...), "--raw", "--numstat", "--no-abbrev", "-z", "-M")
		out, err := runGit(ctx, cwd, withPaths(combArgs)...)
		if err != nil {
			return nil, err
		}
		files, stats = parseRawAndNumstatZ(out, spec.staged)
		if len(files) == 0 {
			return nil, nil
		}
		numOK = true
	} else if !numOK {
		nameArgs := append(append([]string{"--no-optional-locks"}, spec.args...), "--raw", "--no-abbrev", "-z", "-M")
		out, err := runGit(ctx, cwd, withPaths(nameArgs)...)
		if err != nil {
			return nil, err
		}
		files = parseRawZ(out, spec.staged)
		if len(files) == 0 {
			return nil, nil
		}
		numArgs := append(append([]string{"--no-optional-locks"}, spec.args...), "--numstat", "-z", "-M", "-w")
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			if numOut, err := runGit(ctx, cwd, withPaths(numArgs)...); err == nil {
				stats = parseNumstatZ(numOut)
				numOK = true
			}
		}()
		if !spec.statOnly {
			wg.Add(1)
			go func() {
				defer wg.Done()
				gen = newGeneratedIndexWithLayout(ctx, cwd, layout, files, spec.loadGenerated)
			}()
		}
		wg.Wait()
	}
	if stats == nil {
		stats = map[string]numstatEntry{}
	}

	// Check whether any file could be deferred by generated-file rules before loading contents.
	needGenEarly := false
	if !spec.statOnly && gen == nil {
		if !spec.loadGenerated {
			for _, f := range files {
				if st, ok := stats[f.Path]; ok && !st.binary && st.add+st.del > generatedDiffMaxLines {
					needGenEarly = true
					break
				}
			}
		}
		if needGenEarly {
			gen = newGeneratedIndexWithLayout(ctx, cwd, layout, files, spec.loadGenerated)
		}
	}

	// If gen is not needed to defer before fetching contents, run check-attr concurrently with the first batch!
	var genWg sync.WaitGroup
	if !spec.statOnly && gen == nil {
		genPaths := make([]string, len(files))
		for i, f := range files {
			genPaths[i] = f.Path
		}
		genWg.Add(1)
		go func() {
			defer genWg.Done()
			gen = newGeneratedIndexFromPathsWithLayout(ctx, cwd, layout, genPaths, spec.loadGenerated)
		}()
	}

	kept := files[:0]
	var activeIdx []int
	for _, f := range files {
		if needGenEarly && gen != nil {
			gen.markByPath(&f)
		}
		st, ok := stats[f.Path]
		if ok && st.binary {
			f.Binary = true
			kept = append(kept, f)
			continue
		}
		// A modification whose only changes are whitespace reports 0/0, or no numstat line at all, under -w; drop it, as Paseo's isWhitespaceOnlyTrackedChange does.
		if ignoreWhitespace && numOK && st.add == 0 && st.del == 0 && f.Status == diffStatusModified {
			continue
		}
		if ok {
			f.Additions, f.Deletions = st.add, st.del
		}
		if needGenEarly && gen != nil && gen.defers(&f) {
			f.Deferred = true
			kept = append(kept, f)
			continue
		}
		if !spec.statOnly {
			activeIdx = append(activeIdx, len(kept))
		}
		kept = append(kept, f)
	}

	if spec.statOnly {
		for i := range kept {
			kept[i].OldBlob, kept[i].NewBlob = "", ""
		}
		return kept, nil
	}

	// Process active files in chunks, batching git diff and git cat-file --batch in parallel.
	worktreeRaw := map[int][]byte{}
	for start := 0; start < len(activeIdx); start += diffBatchChunkSize {
		end := min(start+diffBatchChunkSize, len(activeIdx))
		chunk := activeIdx[start:end]
		if budget.exhausted {
			for _, idx := range chunk {
				kept[idx].Deferred = true
			}
			continue
		}

		// Collect blob specs and batchable patch files for this chunk.
		blobSpecs := make([]string, 0, len(chunk)*2)
		oldSpecs := make([]string, len(chunk))
		newSpecs := make([]string, len(chunk))
		var patchBatch []protocol.CheckoutDiffFile
		for ci, idx := range chunk {
			f := &kept[idx]
			oldPath := f.Path
			if f.OldPath != "" {
				oldPath = f.OldPath
			}
			if f.Status != diffStatusAdded && spec.oldRef != "" && spec.oldRef != emptyTreeObjectID {
				sp := f.OldBlob
				if sp == "" {
					sp = refObjectSpec(spec.oldRef, oldPath)
				}
				oldSpecs[ci] = sp
				blobSpecs = append(blobSpecs, sp)
			}
			if f.Status != diffStatusDeleted && spec.newRef != diffRefWorktree {
				sp := f.NewBlob
				if sp == "" {
					sp = refObjectSpec(spec.newRef, f.Path)
				}
				newSpecs[ci] = sp
				blobSpecs = append(blobSpecs, sp)
			}
			if _, ok := preloadedPatches[f.Path]; !ok && f.Additions+f.Deletions <= diffBatchMaxLineChange && canBatchDiffPath(oldPath) && canBatchDiffPath(f.Path) {
				patchBatch = append(patchBatch, *f)
			}
		}

		var (
			blobs   map[string]batchedBlob
			patches map[string]string
			wtBytes [][]byte
			cwg     sync.WaitGroup
		)
		if len(blobSpecs) > 0 {
			cwg.Add(1)
			go func() {
				defer cwg.Done()
				blobs = batchReadBlobsWithCache(ctx, cwd, layout.commonDir, &s.blobs, blobSpecs, nil)
			}()
		}
		if len(patchBatch) > 1 {
			cwg.Add(1)
			go func() {
				defer cwg.Done()
				patches = batchReadPatches(ctx, cwd, spec, ignoreWhitespace, patchBatch)
			}()
		}
		if spec.newRef == diffRefWorktree {
			wtBytes = make([][]byte, len(chunk))
			cwg.Add(1)
			go func() {
				defer cwg.Done()
				for ci, idx := range chunk {
					f := &kept[idx]
					if f.Status != diffStatusDeleted {
						if raw, err := readWorkingFile(filepath.Join(cwd, f.Path)); err == nil {
							wtBytes[ci] = raw
						}
					}
				}
			}()
		}
		cwg.Wait()
		if start == 0 {
			genWg.Wait()
			if !needGenEarly && gen != nil {
				for i := range kept {
					gen.markByPath(&kept[i])
				}
			}
		}

		for ci, idx := range chunk {
			f := &kept[idx]
			if budget.exhausted {
				f.Deferred = true
				continue
			}
			patch, hasPatch := preloadedPatches[f.Path]
			if !hasPatch {
				patch, hasPatch = patches[f.Path]
			}
			if !hasPatch {
				patch = s.readSingleFilePatch(ctx, cwd, f, spec, ignoreWhitespace)
			}
			if len(patch) > perFileDiffMaxBytes {
				f.TooLarge = true
				if spec.newRef == diffRefWorktree && wtBytes[ci] != nil {
					worktreeRaw[idx] = wtBytes[ci]
				}
				continue
			}

			oldPath := f.Path
			if f.OldPath != "" {
				oldPath = f.OldPath
			}
			var oldContent, newContent, headerCheckContent string
			var tooLarge bool

			if oldSpecs[ci] != "" {
				if b, ok := blobs[oldSpecs[ci]]; ok {
					if b.tooLarge {
						tooLarge = true
					} else if b.found {
						oldContent = b.content
					}
				} else {
					oldContent = s.readRefFile(ctx, cwd, spec.oldRef, oldPath)
					if len(oldContent) > fileContentMaxBytes {
						tooLarge = true
					}
				}
			}
			if f.Status != diffStatusDeleted {
				if spec.newRef == diffRefWorktree {
					if raw := wtBytes[ci]; raw != nil {
						worktreeRaw[idx] = raw
						if len(raw) > fileContentMaxBytes {
							tooLarge = true
							headerCheckContent = string(raw[:min(len(raw), generatedHeaderSniff)])
						} else {
							newContent = string(raw)
							headerCheckContent = newContent
						}
					}
				} else if newSpecs[ci] != "" {
					if b, ok := blobs[newSpecs[ci]]; ok {
						if b.tooLarge {
							tooLarge = true
							headerCheckContent = b.headerSample
						} else if b.found {
							newContent = b.content
							headerCheckContent = newContent
						}
					} else {
						newContent = s.readRefFile(ctx, cwd, spec.newRef, f.Path)
						headerCheckContent = newContent
						if len(newContent) > fileContentMaxBytes {
							tooLarge = true
						}
					}
				}
			}

			carriedOld, carriedNew := oldContent, newContent
			if tooLarge || max(len(oldContent), len(newContent)) > fileContentMaxBytes {
				tooLarge = true
				carriedOld, carriedNew = "", ""
			}
			if !budget.take(len(patch) + len(carriedOld) + len(carriedNew)) {
				f.Deferred = true
				gen.markByHeader(f, headerCheckContent, budget)
				continue
			}
			f.TooLarge = tooLarge
			f.Patch, f.OldContent, f.NewContent = patch, carriedOld, carriedNew
			if f.Additions == 0 && f.Deletions == 0 {
				f.Additions, f.Deletions = countPatchLines(patch)
			}
			gen.markByHeader(f, headerCheckContent, budget)
		}
	}

	genWg.Wait()
	if !needGenEarly && gen != nil && len(activeIdx) == 0 {
		for i := range kept {
			gen.markByPath(&kept[i])
		}
	}

	// The blob ids stand in for contents left out. git's own id of a working tree file is not used: it is missing for a file changed since it was staged, and names the content after line ending conversion.
	for i := range kept {
		f := &kept[i]
		if !f.Deferred && !f.TooLarge && !isBinaryImage(f) {
			if !spec.keepBlobs {
				f.OldBlob, f.NewBlob = "", ""
			} else if spec.newRef == diffRefWorktree {
				f.NewBlob = ""
			}
		} else if spec.newRef == diffRefWorktree && f.Status != diffStatusDeleted {
			f.NewBlob = ""
			if raw, ok := worktreeRaw[i]; ok {
				f.NewBlob = blobID(raw)
			} else if raw, err := readWorkingFile(filepath.Join(cwd, f.Path)); err == nil {
				f.NewBlob = blobID(raw)
			}
		}
	}
	return kept, nil
}

func refObjectSpec(ref, path string) string {
	if ref == diffRefIndex {
		return ":0:" + path
	}
	return ref + ":" + path
}

func (s *Service) readSingleFilePatch(ctx context.Context, cwd string, f *protocol.CheckoutDiffFile, spec diffSpec, ignoreWhitespace bool) string {
	patchArgs := append([]string{"--no-optional-locks"}, spec.args...)
	if ignoreWhitespace {
		patchArgs = append(patchArgs, "-w")
	}
	patchArgs = append(append(patchArgs, patchFlags...), "-M", "--")
	if f.OldPath != "" {
		patchArgs = append(patchArgs, rootPath(f.OldPath))
	}
	patchArgs = append(patchArgs, rootPath(f.Path))
	patch, _ := runGit(ctx, cwd, patchArgs...)
	return patch
}

func (s *Service) readRefFile(ctx context.Context, cwd, ref, path string) string {
	spec := ref + ":" + path
	if ref == diffRefIndex {
		spec = ":0:" + path
	}
	content, err := runGit(ctx, cwd, "show", spec)
	if err != nil {
		return ""
	}
	return content
}

// BlobText reads a blob by the id a CheckoutDiffFile without contents carries. It fails for the content of a working tree file git has not stored.
func (s *Service) BlobText(ctx context.Context, cwd, id string) (string, error) {
	return runGit(ctx, cwd, "cat-file", "blob", id)
}

// FileVersion reads the version of path, named from the repository root as in a diff, with the given blob id, of at most limit bytes: from the repository, or from the file itself when that is the version and git has not stored it.
func (s *Service) FileVersion(ctx context.Context, cwd, path, blob string, limit int64) ([]byte, error) {
	if !isLowerHexOID(blob) {
		return nil, errors.New("invalid blob id")
	}
	tooLarge := fmt.Errorf("file exceeds %s transfer limit", protocol.FormatBytes(uint64(limit)))
	if size, err := runGit(ctx, cwd, "cat-file", "-s", blob); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(size), 10, 64); err != nil || n > limit {
			return nil, tooLarge
		}
		content, err := s.BlobText(ctx, cwd, blob)
		if strings.HasPrefix(content, "version https://git-lfs.github.com/spec/") {
			return nil, errors.New("this version is in Git LFS")
		}
		return []byte(content), err
	}
	cwd, err := s.RepoRoot(ctx, cwd)
	if err != nil {
		return nil, err
	}
	if s.ownFile(cwd, filepath.Join(cwd, path)) {
		return nil, errOwnFile
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, tooLarge
	}
	content, err := root.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if blobID(content) != blob {
		return nil, errors.New("the file has changed since")
	}
	return content, nil
}

// isLowerHexOID reports whether s is a full lowercase SHA-1 (40) or SHA-256 (64) hex object id.
func isLowerHexOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// isBinaryImage reports an image whose two versions a client can ask for, by the blob ids the entry carries.
func isBinaryImage(f *protocol.CheckoutDiffFile) bool {
	return f.Binary && protocol.IsImagePath(f.Path)
}

// blobID is the id git gives content as a blob.
func blobID(content []byte) string {
	var hdrBuf [32]byte
	hdr := append(hdrBuf[:0], "blob "...)
	hdr = strconv.AppendInt(hdr, int64(len(content)), 10)
	hdr = append(hdr, 0)
	h := sha1.New()
	_, _ = h.Write(hdr)
	_, _ = h.Write(content)
	var sumBuf [sha1.Size]byte
	var hexBuf [sha1.Size * 2]byte
	hex.Encode(hexBuf[:], h.Sum(sumBuf[:0]))
	return string(hexBuf[:])
}

// untrackedFiles lists the files git does not track and .gitignore does not exclude, narrowed to opts.Paths when set, with their contents as additions.
func (s *Service) untrackedFiles(ctx context.Context, cwd string, opts DiffOptions, budget *diffBudget) []protocol.CheckoutDiffFile {
	layout, _ := s.repoLayout(ctx, cwd)
	args := []string{"--no-optional-locks", "ls-files", "--others", "--exclude-standard", "-z", "--"}
	for _, p := range opts.Paths {
		args = append(args, rootPath(p))
	}
	out, err := runGit(ctx, cwd, args...)
	if err != nil {
		return nil
	}
	paths := nulList(out)
	if len(paths) == 0 {
		return nil
	}
	listed := make([]protocol.CheckoutDiffFile, len(paths))
	for i, rel := range paths {
		listed[i] = protocol.CheckoutDiffFile{Path: rel, Status: diffStatusUntracked}
	}
	if opts.StatOnly {
		for i := range listed {
			f := &listed[i]
			raw, err := s.readUntracked(cwd, f.Path)
			if err != nil {
				continue
			}
			if isBinaryContent(raw) {
				f.Binary = true
				continue
			}
			if len(raw) > perFileDiffMaxBytes {
				f.TooLarge = true
				continue
			}
			f.Additions = countLines(raw)
		}
		return listed
	}
	var (
		gen      *generatedIndex
		rawFiles = make([][]byte, len(listed))
		readErrs = make([]error, len(listed))
		uwg      sync.WaitGroup
	)
	uwg.Add(2)
	go func() {
		defer uwg.Done()
		gen = newGeneratedIndexWithLayout(ctx, cwd, layout, listed, opts.LoadGenerated)
	}()
	go func() {
		defer uwg.Done()
		for i := range listed {
			rawFiles[i], readErrs[i] = s.readUntracked(cwd, listed[i].Path)
		}
	}()
	uwg.Wait()
	var files []protocol.CheckoutDiffFile
	for i, f := range listed {
		gen.markByPath(&f)
		raw, err := rawFiles[i], readErrs[i]
		if err != nil {
			files = append(files, f)
			continue
		}
		if isBinaryContent(raw) {
			f.Binary = true
			if isBinaryImage(&f) {
				f.NewBlob = blobID(raw)
			}
			files = append(files, f)
			continue
		}
		if len(raw) > perFileDiffMaxBytes {
			f.TooLarge, f.NewBlob = true, blobID(raw)
			files = append(files, f)
			continue
		}
		content := string(raw)
		f.Additions = countLines(raw)
		if gen.defers(&f) {
			f.Deferred, f.NewBlob = true, blobID(raw)
			files = append(files, f)
			continue
		}
		if budget.take(len(content)) {
			f.NewContent = content
		} else {
			f.Deferred = true
		}
		gen.markByHeader(&f, content, budget)
		if f.Deferred {
			f.NewBlob = blobID(raw)
		}
		files = append(files, f)
	}
	return files
}

// mergeUntrackedIntoAll folds untracked files into an "all" diff. A path that is deleted in the tracked diff but exists on disk untracked (removed from the index only) is a modification, the case Paseo's prepareAllChangesIndex restores with a private index.
func mergeUntrackedIntoAll(tracked, untracked []protocol.CheckoutDiffFile) []protocol.CheckoutDiffFile {
	deleted := map[string]int{}
	for i, f := range tracked {
		if f.Status == diffStatusDeleted {
			deleted[f.Path] = i
		}
	}
	out := tracked
	for _, u := range untracked {
		if i, ok := deleted[u.Path]; ok {
			t := tracked[i]
			t.Status = diffStatusModified
			t.NewContent = u.NewContent
			t.Binary = t.Binary || u.Binary
			t.TooLarge = t.TooLarge || u.TooLarge
			if u.Generated && !t.Generated {
				t.Generated, t.GeneratedReason = true, u.GeneratedReason
			}
			t.Deferred = t.Deferred || u.Deferred
			// The tracked entry's patch deletes the file, so it does not stand in for contents either side leaves out.
			if t.Deferred || t.TooLarge {
				if t.NewBlob = u.NewBlob; t.NewBlob == "" {
					t.NewBlob = blobID([]byte(u.NewContent))
				}
				t.Patch, t.OldContent, t.NewContent = "", "", ""
			} else if isBinaryImage(&t) {
				t.NewBlob = u.NewBlob
			}
			out[i] = t
			continue
		}
		u.Status = diffStatusAdded
		out = append(out, u)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Path < out[b].Path })
	return out
}

// appendChange adds f to files. git lists a conflicted file twice, as unmerged and then with its changes, which take the place of the first.
func appendChange(files []protocol.CheckoutDiffFile, f protocol.CheckoutDiffFile) []protocol.CheckoutDiffFile {
	if n := len(files); n > 0 && files[n-1].Path == f.Path {
		files[n-1] = f
		return files
	}
	return append(files, f)
}

func isAllZeroBytes(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}

func nextNulField(out string, pos int) (field string, next int, ok bool) {
	if pos >= len(out) {
		return "", pos, false
	}
	idx := strings.IndexByte(out[pos:], 0)
	if idx < 0 {
		return out[pos:], len(out), true
	}
	return out[pos : pos+idx], pos + idx + 1, true
}

func nextWSField(rec string, i int) (field string, next int, ok bool) {
	n := len(rec)
	for i < n && (rec[i] == ' ' || rec[i] == '\t' || rec[i] == '\n' || rec[i] == '\r') {
		i++
	}
	if i >= n {
		return "", i, false
	}
	start := i
	for i < n && rec[i] != ' ' && rec[i] != '\t' && rec[i] != '\n' && rec[i] != '\r' {
		i++
	}
	return rec[start:i], i, true
}

// parseRawRecordHeader extracts the 3rd, 4th, and 5th whitespace-separated fields from a
// `git diff --raw --no-abbrev` record without allocating a slice.
func parseRawRecordHeader(rec string) (oldBlob, newBlob, code string, ok bool) {
	// Fast path for standard single-space git raw format: ":100644 100644 <old> <new> <code>".
	if len(rec) > 16 && rec[0] == ':' {
		if s1 := strings.IndexByte(rec, ' '); s1 > 0 {
			r1 := rec[s1+1:]
			if s2 := strings.IndexByte(r1, ' '); s2 > 0 {
				r2 := r1[s2+1:]
				if s3 := strings.IndexByte(r2, ' '); s3 > 0 {
					r3 := r2[s3+1:]
					if s4 := strings.IndexByte(r3, ' '); s4 > 0 {
						c := r3[s4+1:]
						if len(c) > 0 && strings.IndexByte(c, ' ') < 0 && strings.IndexByte(c, '\t') < 0 {
							return r2[:s3], r3[:s4], c, true
						}
					}
				}
			}
		}
	}
	var i int
	if _, i, ok = nextWSField(rec, 0); !ok {
		return "", "", "", false
	}
	if _, i, ok = nextWSField(rec, i); !ok {
		return "", "", "", false
	}
	if oldBlob, i, ok = nextWSField(rec, i); !ok {
		return "", "", "", false
	}
	if newBlob, i, ok = nextWSField(rec, i); !ok {
		return "", "", "", false
	}
	if code, i, ok = nextWSField(rec, i); !ok {
		return "", "", "", false
	}
	n := len(rec)
	for i < n && (rec[i] == ' ' || rec[i] == '\t' || rec[i] == '\n' || rec[i] == '\r') {
		i++
	}
	if i != n || len(code) == 0 {
		return "", "", "", false
	}
	return oldBlob, newBlob, code, true
}

// parseNumstatRecord splits "<add>\t<del>\t<path>" without allocating a slice.
func parseNumstatRecord(rec string) (addStr, delStr, pathStr string, ok bool) {
	t1 := strings.IndexByte(rec, '\t')
	if t1 < 0 {
		return "", "", "", false
	}
	rest := rec[t1+1:]
	t2 := strings.IndexByte(rest, '\t')
	if t2 < 0 {
		return "", "", "", false
	}
	return rec[:t1], rest[:t2], rest[t2+1:], true
}

func parseNumstatValue(addStr, delStr string) numstatEntry {
	var e numstatEntry
	if addStr == diffNumstatBinaryTag && delStr == diffNumstatBinaryTag {
		e.binary = true
		return e
	}
	e.add, _ = strconv.Atoi(addStr)
	e.del, _ = strconv.Atoi(delStr)
	return e
}

// parseRawNumstatAndPatchZ parses combined `git diff --raw --numstat -p --no-abbrev -z` output
// in a single pass without splitting the unified patch body on NUL bytes.
func parseRawNumstatAndPatchZ(out string, staged bool) ([]protocol.CheckoutDiffFile, map[string]numstatEntry, map[string]string) {
	pos := 0
	var files []protocol.CheckoutDiffFile
	if len(out) >= 256 {
		files = make([]protocol.CheckoutDiffFile, 0, min(len(out)/512+1, 128))
	}
	records := 0
	for pos < len(out) {
		if out[pos] == 0 {
			pos++
			continue
		}
		if out[pos] != ':' {
			break
		}
		var rec string
		var ok bool
		rec, pos, ok = nextNulField(out, pos)
		if !ok {
			break
		}
		oldBlob, newBlob, code, ok := parseRawRecordHeader(rec)
		if !ok {
			break
		}
		f := protocol.CheckoutDiffFile{Staged: staged}
		if !isAllZeroBytes(oldBlob) {
			f.OldBlob = oldBlob
		}
		if !isAllZeroBytes(newBlob) {
			f.NewBlob = newBlob
		}
		switch code[0] {
		case 'R', 'C':
			var oldP, newP string
			var ok1, ok2 bool
			oldP, pos, ok1 = nextNulField(out, pos)
			newP, pos, ok2 = nextNulField(out, pos)
			if !ok1 || !ok2 {
				return files, map[string]numstatEntry{}, nil
			}
			f.OldPath, f.Path = oldP, newP
			f.Status = diffStatusRenamed
			if code[0] == 'C' {
				f.OldPath = ""
				f.Status = diffStatusAdded
			}
		default:
			var p string
			var ok1 bool
			p, pos, ok1 = nextNulField(out, pos)
			if !ok1 {
				return files, map[string]numstatEntry{}, nil
			}
			f.Path = p
			switch code[0] {
			case 'A':
				f.Status = diffStatusAdded
			case 'D':
				f.Status = diffStatusDeleted
			default:
				f.Status = diffStatusModified
			}
		}
		files = appendChange(files, f)
		records++
	}

	stats := make(map[string]numstatEntry, len(files))
	for parsed := 0; parsed < records && pos < len(out); {
		if out[pos] == 0 {
			// Empty NUL marks the separator before unified patches.
			break
		}
		var rec string
		var ok bool
		rec, pos, ok = nextNulField(out, pos)
		if !ok || rec == "" {
			break
		}
		addStr, delStr, p, ok := parseNumstatRecord(rec)
		if !ok {
			continue
		}
		if p == "" {
			var newP string
			var ok1, ok2 bool
			_, pos, ok1 = nextNulField(out, pos)
			newP, pos, ok2 = nextNulField(out, pos)
			if !ok1 || !ok2 {
				break
			}
			p = newP
		}
		stats[p] = parseNumstatValue(addStr, delStr)
		parsed++
	}

	if pos < len(out) && out[pos] == 0 {
		pos++
	}
	var patches map[string]string
	if pos < len(out) && len(files) > 0 {
		headerToPath := make(map[string]string, len(files)*2)
		for i := range files {
			f := &files[i]
			oldP := f.Path
			if f.OldPath != "" {
				oldP = f.OldPath
			}
			if canBatchDiffPath(oldP) && canBatchDiffPath(f.Path) {
				headerToPath["diff --git a/"+oldP+" b/"+f.Path] = f.Path
				headerToPath["diff --git "+oldP+" "+f.Path] = f.Path
			}
		}
		if len(headerToPath) > 0 {
			patches = splitUnifiedPatches(out[pos:], headerToPath)
		}
	}
	return files, stats, patches
}

// parseRawAndNumstatZ parses combined `git diff --raw --numstat --no-abbrev -z` output in a single pass.
func parseRawAndNumstatZ(out string, staged bool) ([]protocol.CheckoutDiffFile, map[string]numstatEntry) {
	pos := 0
	var files []protocol.CheckoutDiffFile
	if len(out) >= 160 {
		files = make([]protocol.CheckoutDiffFile, 0, min(len(out)/160+1, 256))
	}
	for pos < len(out) {
		if out[pos] == 0 {
			pos++
			continue
		}
		if out[pos] != ':' {
			break
		}
		var rec string
		var ok bool
		rec, pos, ok = nextNulField(out, pos)
		if !ok {
			break
		}
		oldBlob, newBlob, code, ok := parseRawRecordHeader(rec)
		if !ok {
			break
		}
		f := protocol.CheckoutDiffFile{Staged: staged}
		if !isAllZeroBytes(oldBlob) {
			f.OldBlob = oldBlob
		}
		if !isAllZeroBytes(newBlob) {
			f.NewBlob = newBlob
		}
		switch code[0] {
		case 'R', 'C':
			var oldP, newP string
			var ok1, ok2 bool
			oldP, pos, ok1 = nextNulField(out, pos)
			newP, pos, ok2 = nextNulField(out, pos)
			if !ok1 || !ok2 {
				return files, map[string]numstatEntry{}
			}
			f.OldPath, f.Path = oldP, newP
			f.Status = diffStatusRenamed
			if code[0] == 'C' {
				f.OldPath = ""
				f.Status = diffStatusAdded
			}
		default:
			var p string
			var ok1 bool
			p, pos, ok1 = nextNulField(out, pos)
			if !ok1 {
				return files, map[string]numstatEntry{}
			}
			f.Path = p
			switch code[0] {
			case 'A':
				f.Status = diffStatusAdded
			case 'D':
				f.Status = diffStatusDeleted
			default:
				f.Status = diffStatusModified
			}
		}
		files = appendChange(files, f)
	}
	stats := make(map[string]numstatEntry, len(files))
	for pos < len(out) {
		var rec string
		var ok bool
		rec, pos, ok = nextNulField(out, pos)
		if !ok {
			break
		}
		if rec == "" {
			continue
		}
		addStr, delStr, p, ok := parseNumstatRecord(rec)
		if !ok {
			continue
		}
		if p == "" {
			var newP string
			var ok1, ok2 bool
			_, pos, ok1 = nextNulField(out, pos)
			newP, pos, ok2 = nextNulField(out, pos)
			if ok1 && ok2 {
				p = newP
			}
		}
		stats[p] = parseNumstatValue(addStr, delStr)
	}
	return files, stats
}

// parseRawZ parses `git diff --raw --no-abbrev -z`: ":<old mode> <new mode> <old blob> <new blob> <code>\0<path>\0" or, for renames and copies, "...<code>\0<old>\0<new>\0". A blob id of zeros, a side without the file or one git has not hashed, is left empty.
func parseRawZ(out string, staged bool) []protocol.CheckoutDiffFile {
	pos := 0
	var files []protocol.CheckoutDiffFile
	if len(out) >= 120 {
		files = make([]protocol.CheckoutDiffFile, 0, min(len(out)/120+1, 256))
	}
	for pos < len(out) {
		if out[pos] == 0 {
			pos++
			continue
		}
		var rec string
		var ok bool
		rec, pos, ok = nextNulField(out, pos)
		if !ok {
			return files
		}
		oldBlob, newBlob, code, ok := parseRawRecordHeader(rec)
		if !ok {
			return files
		}
		f := protocol.CheckoutDiffFile{Staged: staged}
		if !isAllZeroBytes(oldBlob) {
			f.OldBlob = oldBlob
		}
		if !isAllZeroBytes(newBlob) {
			f.NewBlob = newBlob
		}
		switch code[0] {
		case 'R', 'C':
			var oldP, newP string
			var ok1, ok2 bool
			oldP, pos, ok1 = nextNulField(out, pos)
			newP, pos, ok2 = nextNulField(out, pos)
			if !ok1 || !ok2 {
				return files
			}
			f.OldPath, f.Path = oldP, newP
			f.Status = diffStatusRenamed
			if code[0] == 'C' {
				f.OldPath = ""
				f.Status = diffStatusAdded
			}
		default:
			var p string
			var ok1 bool
			p, pos, ok1 = nextNulField(out, pos)
			if !ok1 {
				return files
			}
			f.Path = p
			switch code[0] {
			case 'A':
				f.Status = diffStatusAdded
			case 'D':
				f.Status = diffStatusDeleted
			default:
				f.Status = diffStatusModified
			}
		}
		files = appendChange(files, f)
	}
	return files
}

// parseNumstatZ parses `git diff --numstat -z`, keyed by the new path: "<add>\t<del>\t<path>\0" or, for renames, "<add>\t<del>\t\0<old>\0<new>\0". Binary files report "-" for both counts.
func parseNumstatZ(out string) map[string]numstatEntry {
	res := map[string]numstatEntry{}
	pos := 0
	for pos < len(out) {
		var rec string
		var ok bool
		rec, pos, ok = nextNulField(out, pos)
		if !ok {
			break
		}
		if rec == "" {
			continue
		}
		addStr, delStr, p, ok := parseNumstatRecord(rec)
		if !ok {
			continue
		}
		if p == "" {
			var newP string
			var ok1, ok2 bool
			_, pos, ok1 = nextNulField(out, pos)
			newP, pos, ok2 = nextNulField(out, pos)
			if ok1 && ok2 {
				p = newP
			}
		}
		res[p] = parseNumstatValue(addStr, delStr)
	}
	return res
}

func countPatchLines(patch string) (int, int) {
	var add, del int
	for len(patch) > 0 {
		var line string
		if i := strings.IndexByte(patch, '\n'); i >= 0 {
			line, patch = patch[:i], patch[i+1:]
		} else {
			line, patch = patch, ""
		}
		if len(line) > 0 {
			if line[0] == '+' && !strings.HasPrefix(line, "+++") {
				add++
			} else if line[0] == '-' && !strings.HasPrefix(line, "---") {
				del++
			}
		}
	}
	return add, del
}

func isBinaryContent(b []byte) bool {
	if len(b) > binarySniffBytes {
		b = b[:binarySniffBytes]
	}
	return bytes.IndexByte(b, 0) >= 0
}
