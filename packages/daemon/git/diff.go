//go:build !js

package git

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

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

// DiffWithOptions names files from the repository root, wherever cwd is in it. It returns per-file diffs (old/new contents and unified patch) for the requested compare mode, honoring ignore-whitespace, binary detection, and per-file and total size caps.
func (s *Service) DiffWithOptions(ctx context.Context, cwd string, opts DiffOptions) (protocol.CheckoutDiffResponse, error) {
	mode := opts.Mode
	if mode == "" {
		mode = protocol.DiffModeWorkingTree
	}
	resp := protocol.CheckoutDiffResponse{Cwd: cwd, Mode: mode}
	if !s.IsGitRepo(ctx, cwd) {
		resp.Problem = cwd + " is not a git repository"
		return resp, nil
	}
	cwd, err := s.RepoRoot(ctx, cwd)
	if err != nil {
		return resp, err
	}
	opts.Paths = slices.Clone(opts.Paths)
	for i, p := range opts.Paths {
		opts.Paths[i] = rootName(p)
	}
	budget := newDiffBudget(opts.Paths, opts.LoadGenerated)
	ws := opts.IgnoreWhitespace
	// narrow applies the requested paths and generated-file loading to one comparison.
	narrow := func(spec diffSpec) diffSpec {
		spec.paths, spec.loadGenerated = opts.Paths, opts.LoadGenerated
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
		tracked, err := s.trackedDiff(ctx, cwd, narrow(diffSpec{args: []string{"diff", base, "HEAD"}, oldRef: base, newRef: "HEAD"}), ws, budget)
		if err != nil {
			if ctx.Err() == nil && s.headOrEmptyTree(ctx, cwd) == emptyTreeObjectID {
				// Nothing has been committed yet.
				break
			}
			return resp, err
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
		tracked, err := s.trackedDiff(ctx, cwd, narrow(diffSpec{args: []string{"diff", base}, oldRef: base, newRef: diffRefWorktree}), ws, budget)
		if err != nil {
			return resp, err
		}
		untracked := s.untrackedFiles(ctx, cwd, opts, budget)
		files = mergeUntrackedIntoAll(tracked, untracked)

	default:
		return resp, fmt.Errorf("unknown diff mode %q: want %s, %s, %s, %s or %s", mode, protocol.DiffModeWorkingTree, protocol.DiffModeStaged, protocol.DiffModeBranchBase, protocol.DiffModeAll, protocol.DiffModeTurn)

	case protocol.DiffModeWorkingTree: // staged + unstaged + untracked
		head := s.headOrEmptyTree(ctx, cwd)
		if staged, err := s.trackedDiff(ctx, cwd, narrow(diffSpec{args: []string{"diff", "--cached"}, oldRef: head, newRef: diffRefIndex, staged: true}), ws, budget); err == nil {
			files = append(files, staged...)
		}
		unstaged, err := s.trackedDiff(ctx, cwd, narrow(diffSpec{args: []string{"diff"}, oldRef: diffRefIndex, newRef: diffRefWorktree}), ws, budget)
		if err == nil {
			files = append(files, unstaged...)
		}
		files = append(files, s.untrackedFiles(ctx, cwd, opts, budget)...)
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
	local, err := mergeBase(ctx, cwd, s.branchRef(ctx, cwd, base))
	remote, remoteErr := mergeBase(ctx, cwd, "refs/remotes/origin/"+base)
	if remoteErr != nil || (err == nil && !s.IsAncestor(ctx, cwd, local, remote)) {
		return local, err
	}
	return remote, nil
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
	if _, err := runGit(ctx, cwd, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return emptyTreeObjectID
	}
	return "HEAD"
}

func (s *Service) trackedDiff(ctx context.Context, cwd string, spec diffSpec, ignoreWhitespace bool, budget *diffBudget) ([]protocol.CheckoutDiffFile, error) {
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
	nameArgs := append(append([]string{"--no-optional-locks"}, spec.args...), "--raw", "--no-abbrev", "-z", "-M")
	out, err := runGit(ctx, cwd, withPaths(nameArgs)...)
	if err != nil {
		return nil, err
	}
	files := parseRawZ(out, spec.staged)
	if len(files) == 0 {
		return nil, nil
	}
	numArgs := append(append([]string{"--no-optional-locks"}, spec.args...), "--numstat", "-z", "-M")
	if ignoreWhitespace {
		numArgs = append(numArgs, "-w")
	}
	stats := map[string]numstatEntry{}
	numOK := false
	if numOut, err := runGit(ctx, cwd, withPaths(numArgs)...); err == nil {
		stats = parseNumstatZ(numOut)
		numOK = true
	}

	gen := newGeneratedIndex(ctx, cwd, files, spec.loadGenerated)
	kept := files[:0]
	for _, f := range files {
		gen.markByPath(&f)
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
		if gen.defers(&f) {
			f.Deferred = true
			kept = append(kept, f)
			continue
		}
		content := s.populateDiffContents(ctx, cwd, &f, spec, ignoreWhitespace, budget)
		gen.markByHeader(&f, content, budget)
		kept = append(kept, f)
	}
	// The blob ids stand in for contents left out. git's own id of a working tree file is not used: it is missing for a file changed since it was staged, and names the content after line ending conversion.
	for i := range kept {
		f := &kept[i]
		if !f.Deferred && !f.TooLarge && !isBinaryImage(f) {
			f.OldBlob, f.NewBlob = "", ""
		} else if spec.newRef == diffRefWorktree && f.Status != diffStatusDeleted {
			f.NewBlob = ""
			if raw, err := readWorkingFile(filepath.Join(cwd, f.Path)); err == nil {
				f.NewBlob = blobID(raw)
			}
		}
	}
	return kept, nil
}

// populateDiffContents loads f's patch and contents, and returns its whole new content. A file with a side over fileContentMaxBytes is TooLarge and carries its patch alone, and one the budget has no room for is Deferred.
func (s *Service) populateDiffContents(ctx context.Context, cwd string, f *protocol.CheckoutDiffFile, spec diffSpec, ignoreWhitespace bool, budget *diffBudget) string {
	if budget.exhausted {
		f.Deferred = true
		return ""
	}
	patchArgs := append([]string{"--no-optional-locks"}, spec.args...)
	if ignoreWhitespace {
		patchArgs = append(patchArgs, "-w")
	}
	patchArgs = append(patchArgs, "-M", "--")
	if f.OldPath != "" {
		patchArgs = append(patchArgs, rootPath(f.OldPath))
	}
	patchArgs = append(patchArgs, rootPath(f.Path))
	patch, _ := runGit(ctx, cwd, patchArgs...)
	if len(patch) > perFileDiffMaxBytes {
		f.TooLarge = true
		return ""
	}
	oldPath := f.Path
	if f.OldPath != "" {
		oldPath = f.OldPath
	}
	var oldContent, newContent string
	if f.Status != diffStatusAdded && spec.oldRef != "" && spec.oldRef != emptyTreeObjectID {
		oldContent = s.readRefFile(ctx, cwd, spec.oldRef, oldPath)
	}
	if f.Status != diffStatusDeleted {
		if spec.newRef == diffRefWorktree {
			newContent = readWorktreeFile(filepath.Join(cwd, f.Path))
		} else {
			newContent = s.readRefFile(ctx, cwd, spec.newRef, f.Path)
		}
	}
	carriedOld, carriedNew := oldContent, newContent
	tooLarge := max(len(oldContent), len(newContent)) > fileContentMaxBytes
	if tooLarge {
		carriedOld, carriedNew = "", ""
	}
	if !budget.take(len(patch) + len(carriedOld) + len(carriedNew)) {
		f.Deferred = true
		return newContent
	}
	f.TooLarge = tooLarge
	f.Patch, f.OldContent, f.NewContent = patch, carriedOld, carriedNew
	if f.Additions == 0 && f.Deletions == 0 {
		f.Additions, f.Deletions = countPatchLines(patch)
	}
	return newContent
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
	if !blobIDPattern.MatchString(blob) {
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

// blobIDPattern matches a full SHA-1 or SHA-256 object id.
var blobIDPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// isBinaryImage reports an image whose two versions a client can ask for, by the blob ids the entry carries.
func isBinaryImage(f *protocol.CheckoutDiffFile) bool {
	return f.Binary && protocol.IsImagePath(f.Path)
}

// blobID is the id git gives content as a blob.
func blobID(content []byte) string {
	h := sha1.New()
	h.Write([]byte("blob " + strconv.Itoa(len(content)) + "\x00"))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

// untrackedFiles lists the files git does not track and .gitignore does not exclude, narrowed to opts.Paths when set, with their contents as additions.
func (s *Service) untrackedFiles(ctx context.Context, cwd string, opts DiffOptions, budget *diffBudget) []protocol.CheckoutDiffFile {
	args := []string{"ls-files", "--others", "--exclude-standard", "-z", "--"}
	for _, p := range opts.Paths {
		args = append(args, rootPath(p))
	}
	out, err := runGit(ctx, cwd, args...)
	if err != nil {
		return nil
	}
	paths := nulList(out)
	listed := make([]protocol.CheckoutDiffFile, len(paths))
	for i, rel := range paths {
		listed[i] = protocol.CheckoutDiffFile{Path: rel, Status: diffStatusUntracked}
	}
	gen := newGeneratedIndex(ctx, cwd, listed, opts.LoadGenerated)
	var files []protocol.CheckoutDiffFile
	for _, f := range listed {
		gen.markByPath(&f)
		raw, err := s.readUntracked(cwd, f.Path)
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

// parseRawZ parses `git diff --raw --no-abbrev -z`: ":<old mode> <new mode> <old blob> <new blob> <code>\0<path>\0" or, for renames and copies, "...<code>\0<old>\0<new>\0". A blob id of zeros, a side without the file or one git has not hashed, is left empty.
func parseRawZ(out string, staged bool) []protocol.CheckoutDiffFile {
	parts := strings.Split(out, "\x00")
	var files []protocol.CheckoutDiffFile
	for i := 0; i < len(parts); {
		if parts[i] == "" {
			i++
			continue
		}
		fields := strings.Fields(parts[i])
		if len(fields) != 5 {
			return files
		}
		f := protocol.CheckoutDiffFile{Staged: staged}
		if strings.Trim(fields[2], "0") != "" {
			f.OldBlob = fields[2]
		}
		if strings.Trim(fields[3], "0") != "" {
			f.NewBlob = fields[3]
		}
		code := fields[4]
		switch code[0] {
		case 'R', 'C':
			if i+2 >= len(parts) {
				return files
			}
			f.OldPath, f.Path = parts[i+1], parts[i+2]
			f.Status = diffStatusRenamed
			if code[0] == 'C' {
				f.OldPath = ""
				f.Status = diffStatusAdded
			}
			i += 3
		default:
			if i+1 >= len(parts) {
				return files
			}
			f.Path = parts[i+1]
			switch code[0] {
			case 'A':
				f.Status = diffStatusAdded
			case 'D':
				f.Status = diffStatusDeleted
			default:
				f.Status = diffStatusModified
			}
			i += 2
		}
		files = append(files, f)
	}
	return files
}

// parseNumstatZ parses `git diff --numstat -z`, keyed by the new path: "<add>\t<del>\t<path>\0" or, for renames, "<add>\t<del>\t\0<old>\0<new>\0". Binary files report "-" for both counts.
func parseNumstatZ(out string) map[string]numstatEntry {
	res := map[string]numstatEntry{}
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		rec := parts[i]
		if rec == "" {
			continue
		}
		fields := strings.SplitN(rec, "\t", 3)
		if len(fields) < 3 {
			continue
		}
		path := fields[2]
		if path == "" && i+2 < len(parts) {
			path = parts[i+2]
			i += 2
		}
		var e numstatEntry
		if fields[0] == diffNumstatBinaryTag && fields[1] == diffNumstatBinaryTag {
			e.binary = true
		} else {
			e.add, _ = strconv.Atoi(fields[0])
			e.del, _ = strconv.Atoi(fields[1])
		}
		res[path] = e
	}
	return res
}

func countPatchLines(patch string) (int, int) {
	var add, del int
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			add++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			del++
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
