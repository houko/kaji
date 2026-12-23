//go:build !js

package bots

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (s *Service) StudioPackage(ctx context.Context, req protocol.StudioControl) (protocol.StudioPackage, error) {
	var out protocol.StudioPackage
	it, ok, err := s.deps.Store.GetBotItem(req.ItemID)
	if err != nil {
		return out, err
	}
	m := it.Studio
	if ok && m != nil && (m.Cycle == "" || m.Stage != 5) {
		return out, errors.New("only the release stage of a company cycle can be packaged")
	}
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
	if test := m.Evidence.ReleaseTest; test != nil {
		digest, err := releaseDigest(f.Name())
		if err != nil {
			return out, err
		}
		if digest != test.SHA256 {
			return out, errors.New("release ZIP differs from the playtested archive")
		}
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

func releaseDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Run the owner's playtest against the files Git actually ships, without the checkout or ignored build dependencies.
func (r *studioRun) checkReleaseArchive() (*protocol.StudioReleaseTest, error) {
	m := r.item.Studio
	ctx, cancel := context.WithTimeout(r.ctx, m.CheckLimit())
	defer cancel()
	dir, err := os.MkdirTemp("", "kaji-release-test-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "release.zip")
	if err := git.ArchiveCheckpoint(ctx, r.ws.Cwd, m.Evidence.Checkpoint, m.Evidence.Tree, path); err != nil {
		return nil, err
	}
	test, err := r.playReleaseZIP(ctx, path, dir)
	if err != nil {
		return nil, err
	}
	if err := r.s.validateStudioTree(r.item); err != nil {
		return nil, err
	}
	return test, nil
}

func (r *studioRun) playReleaseZIP(ctx context.Context, path, dir string) (*protocol.StudioReleaseTest, error) {
	hash, err := releaseDigest(path)
	if err != nil {
		return nil, err
	}
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	for _, entry := range reader.File {
		if mode := entry.Mode(); !mode.IsRegular() && !mode.IsDir() {
			return nil, errors.New("playtest requires regular release files")
		}
	}
	cwd := filepath.Join(dir, "unpacked")
	if err := os.CopyFS(cwd, reader); err != nil {
		return nil, err
	}
	output := filepath.Join(dir, "evidence")
	if err := os.Mkdir(output, 0700); err != nil {
		return nil, err
	}
	var q protocol.StudioQualityRound
	if _, err := r.runPlaytest(ctx, cwd, output, &q); err != nil {
		return nil, err
	}
	return &protocol.StudioReleaseTest{SHA256: hash, Playtest: q.Playtest, Frames: q.Frames}, nil
}
