//go:build !js

package bots

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/yldm/kaji/packages/daemon/git"
	"github.com/yldm/kaji/packages/protocol"
)

func (s *Service) StudioPackage(ctx context.Context, req protocol.StudioControl) (protocol.StudioPackage, error) {
	var out protocol.StudioPackage
	it, ok, err := s.deps.Store.GetBotItem(req.ItemID)
	if err != nil {
		return out, err
	}
	m := it.Studio
	if !ok || !req.UpdatedAt.Equal(it.UpdatedAt) || it.Status != protocol.BotItemClosed || m == nil || m.Phase != "review" || m.Stage != 5 || m.Cycle == "" || !m.QualityApproved() || !m.Evidence.Passed() {
		return out, errors.New("approve a verified release candidate first")
	}
	commit := m.Evidence.Checkpoint
	if _, err := hex.DecodeString(commit); err != nil || len(commit) != 40 && len(commit) != 64 {
		return out, errors.New("invalid checkpoint")
	}
	ws, ok, err := s.deps.Store.GetWorkspace(it.WorkspaceID)
	if err != nil {
		return out, err
	}
	if !ok || ws.ProjectID != m.ProjectID || ws.Archived {
		return out, errors.New("release workspace unavailable")
	}
	dir := filepath.Join(s.deps.HomeDir, "studio-releases")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return out, err
	}
	f, err := os.CreateTemp(dir, ".release-")
	if err != nil {
		return out, err
	}
	defer os.Remove(f.Name())
	if err = f.Close(); err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err := git.ArchiveCheckpoint(ctx, ws.Cwd, commit, m.Evidence.Tree, f.Name()); err != nil {
		return out, err
	}
	stat, err := os.Stat(f.Name())
	if err != nil {
		return out, err
	}
	path := filepath.Join(dir, commit+".zip")
	if err = os.Rename(f.Name(), path); err != nil {
		return out, err
	}
	return protocol.StudioPackage{Path: path, Commit: commit, Bytes: stat.Size()}, nil
}
