//go:build !js

package git

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// maxSnapshotBytes bounds the packed files of a snapshot, which are held in memory.
const maxSnapshotBytes = 64 << 20

// Snapshot is one commit of a remote repository. Its files were read without a checkout, so no hook of it ran and no link in it was followed.
type Snapshot struct {
	Commit      string
	CommittedAt time.Time
	Files       *zip.Reader
}

// RemoteSnapshot reads the commit ref of repo, which RemoteAddress understands: a branch, a tag or a whole commit ID, and the default branch when empty.
func (s *Service) RemoteSnapshot(ctx context.Context, repo, ref string) (Snapshot, error) {
	address, remote, err := RemoteAddress(repo, "https")
	if err != nil {
		return Snapshot{}, err
	}
	if u, err := url.Parse(address); err == nil && u.User != nil && (u.Scheme == "https" || u.Scheme == "http") {
		return Snapshot{}, errors.New("leave the login out of the address; git on this host signs in with what it is set up with")
	}
	if ref == "" {
		ref = "HEAD"
	}
	if strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, "+:^~?*[\\ \t\n") {
		return Snapshot{}, fmt.Errorf("%q is not a branch, a tag or a commit", ref)
	}
	dir, err := os.MkdirTemp("", "kaji-snapshot-")
	if err != nil {
		return Snapshot{}, err
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			s.Log.Warn("a temporary repository was not removed", "dir", dir, "err", err)
		}
	}()
	// Without a template the user's own hooks stay out as well.
	if _, err := runGit(ctx, dir, "init", "--quiet", "--bare", "--template="); err != nil {
		return Snapshot{}, err
	}
	args := []string{"fetch", "--quiet", "--depth=1", "--no-tags", "--no-recurse-submodules", "--", address, ref}
	err = s.withGitHubToken(ctx, dir, func() string { return address }, func(tokenEnv []string) error {
		return fetchOnce(ctx, dir, append(unattendedGitEnv(ctx, dir), tokenEnv...), args)
	})
	if err != nil {
		name := strings.TrimPrefix(remote.Host+"/"+remote.Path, "/")
		switch {
		case ctx.Err() != nil:
			return Snapshot{}, fmt.Errorf("reading %s was stopped before it finished: %w", name, ctx.Err())
		case cloneRefused(err.Error()):
			return Snapshot{}, fmt.Errorf("the host has no access to %s, or it does not exist: %w", name, err)
		}
		return Snapshot{}, fmt.Errorf("read %s: %w", name, err)
	}
	out, err := runGit(ctx, dir, "log", "-1", "--format=%H %cI", "FETCH_HEAD^{commit}")
	if err != nil {
		return Snapshot{}, err
	}
	commit, when, _ := strings.Cut(strings.TrimSpace(out), " ")
	at, err := time.Parse(time.RFC3339, when)
	if err != nil {
		return Snapshot{}, err
	}
	// The attributes of a repository can ask for a filter of the user's git, such as the one of git-lfs, which would download from where the repository says. Without the user's and the system's settings no filter is defined, and the pointer of git-lfs stays what it is.
	alone := gitEnv("GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_COUNT=0", "GIT_CONFIG_PARAMETERS=", "HOME="+dir, "XDG_CONFIG_HOME="+dir)
	packed, tooLarge, gitErr := execGitBounded(ctx, dir, alone, maxSnapshotBytes, "archive", "--format=zip", commit)
	if gitErr != nil {
		return Snapshot{}, gitErr
	}
	if tooLarge {
		return Snapshot{}, fmt.Errorf("the repository is larger than %d MB", maxSnapshotBytes>>20)
	}
	files, err := zip.NewReader(strings.NewReader(packed), int64(len(packed)))
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Commit: commit, CommittedAt: at.UTC(), Files: files}, nil
}
