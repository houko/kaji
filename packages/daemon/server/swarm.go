//go:build !js

package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fetchSwarmBranch brings the commits of a finished swarm worker from its host into the repository of the session that started it, over the host link and without a push. It uses the package a workspace mirror downloads and takes only its commits.
func (d *Daemon) fetchSwarmBranch(ctx context.Context, child store.RemoteChild, branch string) (string, error) {
	cli, _, err := d.conn.links.Client(child.ServerID)
	if err != nil {
		return "", err
	}
	pkg, err := cli.WorkspaceMirrorPackage(ctx, protocol.WorkspaceMirrorPackageRequest{WorkspaceID: child.WorkspaceID, Have: child.BaseSHA})
	if err != nil {
		return "", err
	}
	if len(pkg.Blockers) > 0 {
		return "", mirrorBlockerError(pkg.Blockers[0])
	}
	left := ""
	if pkg.Files > 0 {
		left = fmt.Sprintf(" It left %d uncommitted files in its worktree on %s.", pkg.Files, child.HostName)
	}
	if pkg.Git.HeadSHA == child.BaseSHA {
		return "It made no commits." + left, nil
	}
	bundle := ""
	if i := slices.IndexFunc(pkg.Parts, func(p protocol.SessionMovePart) bool { return p.Name == protocol.SessionMovePartBundle }); i >= 0 {
		dir, err := os.MkdirTemp("", "kaji-swarm-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(dir)
		bundle = filepath.Join(dir, protocol.SessionMovePartBundle)
		if err := downloadMirrorPart(ctx, cli, pkg.PackageID, pkg.Parts[i], bundle); err != nil {
			return "", err
		}
	}
	got, err := d.git.TakeSwarmBranch(ctx, child.RepoDir, pkg.Git, bundle, branch)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Its work is on branch %s of your repository, fetched from %s.%s", got, child.HostName, left), nil
}
