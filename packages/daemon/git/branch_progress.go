//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ErrNotRepository says that a directory is not in a git repository, or gone.
var ErrNotRepository = errors.New("not a git repository")

// BranchProgress compares the checkout in cwd with the point where its branch left baseBranch, the default branch when empty: its commits, and its files whether committed or not. It returns the name of the branch too, empty on none, and does not ask the forge.
func (s *Service) BranchProgress(ctx context.Context, cwd, baseBranch string) (branch string, out protocol.ControlSessionGit, err error) {
	st, err := s.localStatus(ctx, cwd, baseBranch)
	if err != nil {
		return "", out, err
	}
	if !st.IsGitRepo {
		return "", out, ErrNotRepository
	}
	if !strings.HasPrefix(st.Branch, "(") {
		branch = st.Branch
	}
	out = protocol.ControlSessionGit{Uncommitted: st.ChangedFiles, FilesChanged: st.Untracked, ReadAt: time.Now().UTC()}
	if st.HeadSHA == "" {
		// Nothing is committed yet, so there is nothing to compare with.
		out.FilesChanged, out.Additions, out.Deletions = st.ChangedFiles, st.Additions, st.Deletions
		return branch, out, nil
	}
	base, _ := s.comparisonBase(ctx, cwd, baseBranch)
	count, err := runGit(ctx, cwd, "--no-optional-locks", "rev-list", "--count", base+"..HEAD")
	if err != nil {
		return branch, out, err
	}
	if out.CommitsAhead, err = strconv.Atoi(strings.TrimSpace(count)); err != nil {
		return branch, out, fmt.Errorf("git rev-list: %w", err)
	}
	// Against the working tree, so that what is not committed yet counts as well.
	stat, err := runGit(ctx, cwd, "--no-optional-locks", "diff", "--numstat", base)
	if err != nil {
		return branch, out, err
	}
	out.FilesChanged += strings.Count(stat, "\n")
	if stat != "" && !strings.HasSuffix(stat, "\n") {
		out.FilesChanged++
	}
	out.Additions, out.Deletions = parseNumstatTotals(stat)
	return branch, out, nil
}
