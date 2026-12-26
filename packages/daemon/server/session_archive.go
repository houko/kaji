//go:build !js

package server

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/workflows"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// sessionArchiveInterval spaces the passes; sessionArchiveStartupDelay keeps the first one off the daemon's busy start.
	sessionArchiveInterval     = 15 * time.Minute
	sessionArchiveStartupDelay = 10 * time.Minute
)

// startSessionArchive archives finished sessions from time to time until the returned function is called, which waits for a pass that is running.
func (d *Daemon) startSessionArchive() func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTimer(sessionArchiveStartupDelay)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if err := d.archiveFinishedSessions(ctx, time.Now()); err != nil && ctx.Err() == nil {
				d.logger().Warn("archive finished sessions", "error", err)
			}
			t.Reset(sessionArchiveInterval)
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// archiveFinishedSessions archives the sessions that are done or closed for longer than archive_finished_after, and notes on the others whose time has passed which work keeps them.
func (d *Daemon) archiveFinishedSessions(ctx context.Context, now time.Time) error {
	delay, err := d.cfgMgr.Config().ArchiveFinishedDelay()
	if err != nil {
		return err
	}
	sessions := d.sessions.List("", false)
	if delay == 0 {
		for _, a := range sessions {
			if a.Finish != nil && a.Finish.Kept != nil {
				if err := d.sessions.KeepFinished(a.ID, a.Finish.At, nil); err != nil {
					return err
				}
			}
		}
		return nil
	}
	needed, err := d.sessionsInUse(sessions, now.Add(-delay))
	if err != nil {
		return err
	}
	list, err := d.store.ListWorkspaces(true)
	if err != nil {
		return err
	}
	workspaces := make(map[string]protocol.Workspace, len(list))
	for _, ws := range list {
		workspaces[ws.ID] = ws
	}
	pulls := map[string]int{}
	for _, w := range d.cr.watches.List("") {
		number, _ := strconv.Atoi(path.Base(w.URL))
		pulls[w.SessionID] = number
	}
	seen := map[string]*protocol.SessionKept{}
	for _, a := range sessions {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if a.Finish == nil || now.Sub(a.Finish.At) < delay {
			continue
		}
		ws, known := workspaces[a.WorkspaceID]
		var kept *protocol.SessionKept
		skip := needed[a.ID] || !archivableSession(a) || known && !ws.Archived && (ws.Pinned || ws.SnoozedUntil != nil)
		if !skip {
			if number, watched := pulls[a.ID]; watched {
				kept = &protocol.SessionKept{Cause: protocol.KeepOpenPR, PullRequest: number}
			} else {
				kept = d.sessionKept(ctx, a, ws, seen)
			}
			if ctx.Err() != nil {
				// Git was interrupted, which says nothing about the work.
				return ctx.Err()
			}
		}
		if skip || kept != nil {
			err = d.sessions.KeepFinished(a.ID, a.Finish.At, kept)
		} else {
			_, err = d.sessions.ArchiveFinished(a.ID, a.Finish.At)
		}
		if err != nil {
			d.logger().Warn("archive finished session", "session", a.ID, "error", err)
		}
	}
	return nil
}

// archivableSession reports whether a finished session is one that is over once it is done. A side chat goes with the session it is beside, a goal is the user's to close, and bots, their groups and Studio hold on to their sessions between two pieces of work and would start a new one without its memory.
func archivableSession(a protocol.SessionSnapshot) bool {
	return a.SideChatOf == "" && a.Goal == nil && len(a.BackgroundWork) == 0 && a.Labels["kaji.bot_id"] == "" && a.Labels["kaji.bot_role"] == ""
}

// sessionsInUse are the sessions something will come back to: another session, a schedule, a workflow run or a side chat that was used after since.
func (d *Daemon) sessionsInUse(sessions []protocol.SessionSnapshot, since time.Time) (map[string]bool, error) {
	out, err := d.sessions.NeededSessions()
	if err != nil {
		return nil, err
	}
	schedules, err := d.store.ListSchedules()
	if err != nil {
		return nil, err
	}
	for _, sc := range schedules {
		if !sc.Completed {
			out[sc.TargetSessionID] = true
		}
	}
	unfinished, err := d.store.ListUnfinishedWorkflowRuns("")
	if err != nil {
		return nil, err
	}
	runs := make(map[string]bool, len(unfinished))
	for _, r := range unfinished {
		runs[r.ID] = true
	}
	for _, a := range sessions {
		if runs[a.Labels[workflows.LabelWorkflowRun]] {
			out[a.ID] = true
		}
		// A side chat nobody wrote to does not count.
		if a.SideChatOf != "" && a.LastSequence > 0 && (a.Finish == nil || a.Finish.At.After(since)) {
			out[a.SideChatOf] = true
		}
	}
	return out, nil
}

// sessionKept returns the work in the session's folders that is easy to forget once the session is archived, or nil. ws is its workspace, if it still exists; seen holds what was found in a folder already.
func (d *Daemon) sessionKept(ctx context.Context, a protocol.SessionSnapshot, ws protocol.Workspace, seen map[string]*protocol.SessionKept) *protocol.SessionKept {
	dirs := []string{a.Cwd}
	if a.WorkFolder != "" && !samePath(a.WorkFolder, a.Cwd) {
		dirs = append(dirs, a.WorkFolder)
	}
	own := ws.ID != "" && samePath(a.Cwd, ws.Cwd)
	if own {
		for _, rel := range ws.RepositoryWorktrees {
			dirs = append(dirs, filepath.Join(ws.Cwd, filepath.FromSlash(rel)))
		}
	}
	for i, dir := range dirs {
		if dir == "" {
			continue
		}
		key := ws.ID + "\x00" + dir
		kept, ok := seen[key]
		if !ok {
			var base string
			var pr *protocol.PullRequestInfo
			if i == 0 && own {
				base, pr = ws.BaseBranch, cleanupStoredPR(ws)
			}
			// A folder that went with its workspace has nothing left to look after.
			gone := !isDir(dir) && (ws.ID == "" || ws.Archived)
			if !gone {
				kept = d.unfinishedWork(ctx, dir, base, pr)
			}
			seen[key] = kept
		}
		if kept != nil {
			return kept
		}
	}
	return nil
}

// unfinishedWork returns what the checkout in dir has that is not in its base branch, or nil. Outside a repository nothing says what is finished, so nothing is kept.
func (d *Daemon) unfinishedWork(ctx context.Context, dir, base string, pr *protocol.PullRequestInfo) *protocol.SessionKept {
	if !isDir(dir) {
		return &protocol.SessionKept{Cause: protocol.KeepGitUnknown}
	}
	if !d.git.IsGitRepo(ctx, dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return &protocol.SessionKept{Cause: protocol.KeepGitUnknown}
		}
		return nil
	}
	st := d.cleanupGitState(ctx, dir, base, pr)
	prState := ""
	if pr != nil {
		prState = strings.ToLower(pr.State)
	}
	unpushed := st.Unpushed
	if st.Known && !st.Status.Dirty && (prState != "merged" || pr.HeadSHA != st.Status.HeadSHA) {
		// Cleanup counts what is on the local base branch as safe. A session that committed there, or merged into it, has still pushed nothing.
		n, err := d.git.UnpublishedCommits(ctx, dir, base)
		if err != nil {
			return &protocol.SessionKept{Cause: protocol.KeepGitUnknown}
		}
		unpushed = max(unpushed, n)
	}
	switch {
	case !st.Known:
		return &protocol.SessionKept{Cause: protocol.KeepGitUnknown}
	case st.Status.Dirty:
		return &protocol.SessionKept{Cause: protocol.KeepUncommitted}
	case unpushed > 0:
		return &protocol.SessionKept{Cause: protocol.KeepUnpushed, Commits: unpushed}
	case prState == "open", prState == "draft":
		return &protocol.SessionKept{Cause: protocol.KeepOpenPR, PullRequest: pr.Number}
	case prState == "closed", prState == "merged" && (pr.HeadSHA == "" || pr.HeadSHA == st.Status.HeadSHA):
		return nil
	}
	branch, head := st.Status.Branch, st.Status.HeadSHA
	if base == "" {
		base = d.git.DefaultBranch(ctx, dir)
	}
	if branch == "" || branch == "(detached)" || branch == base || head == "" || d.git.BranchContains(ctx, dir, base, head) || d.git.LandedIn(ctx, dir, head, base) {
		return nil
	}
	return &protocol.SessionKept{Cause: protocol.KeepUnmerged, Branch: branch}
}
