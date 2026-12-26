//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (d *Daemon) handleWorkspaceFoldersRPC(client *wsClient, sm protocol.SessionMessage) bool {
	if sm.Type != protocol.MsgWorkspaceFoldersSetReq {
		return false
	}
	var req protocol.WorkspaceFoldersRequest
	err := json.Unmarshal(sm.Data, &req)
	var ws protocol.Workspace
	if err == nil {
		ws, err = d.setWorkspaceFolders(req)
	}
	d.sendSessionReply(client, protocol.MsgWorkspaceFoldersSetResp, sm.RequestID, ws, err)
	return true
}

// setWorkspaceFolders gives an active workspace the further folders it spans. A folder it has already may be gone by now, so only new ones have to be there.
func (d *Daemon) setWorkspaceFolders(req protocol.WorkspaceFoldersRequest) (protocol.Workspace, error) {
	ws, err := d.requireActiveWorkspace(req.WorkspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	dirs, err := workspaceFolders(ws, req.Folders)
	if err != nil {
		return ws, err
	}
	if slices.Equal(dirs, ws.ExtraDirs) {
		return ws, nil
	}
	saved, err := d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.ExtraDirs = dirs })
	if err == nil {
		d.watchExtraDirs(saved)
	}
	return saved, err
}

// watchExtraDirs lets clients hear of changes in the further folders of ws, as they do of its own.
func (d *Daemon) watchExtraDirs(ws protocol.Workspace) {
	if d.watcher == nil {
		return
	}
	for _, dir := range ws.ExtraDirs {
		d.watcher.Watch(dir)
	}
}

func workspaceFolders(ws protocol.Workspace, folders []string) ([]string, error) {
	var dirs []string
	for _, folder := range folders {
		folder = strings.TrimSpace(folder)
		if folder == "" {
			return nil, errors.New("a folder needs a path")
		}
		dir := filepath.Clean(expandHome(folder))
		if !filepath.IsAbs(dir) {
			return nil, fmt.Errorf("%q is not an absolute path on the daemon's computer", folder)
		}
		if slices.Contains(dirs, dir) {
			continue
		}
		if !slices.Contains(ws.ExtraDirs, dir) {
			info, err := os.Stat(dir)
			if err != nil {
				return nil, err
			}
			if !info.IsDir() {
				return nil, fmt.Errorf("%s is not a folder", dir)
			}
			for _, other := range append([]string{ws.Cwd}, dirs...) {
				switch {
				case folderHolds(other, dir):
					return nil, fmt.Errorf("%s is in %s, which the workspace has already", dir, other)
				case folderHolds(dir, other):
					return nil, fmt.Errorf("%s holds %s, which the workspace has already; choose a folder beside it", dir, other)
				}
			}
		}
		dirs = append(dirs, dir)
	}
	if len(dirs) > protocol.MaxWorkspaceFolders {
		return nil, fmt.Errorf("a workspace may have at most %d further folders", protocol.MaxWorkspaceFolders)
	}
	return dirs, nil
}

// folderHolds reports whether inner is outer or below it, whatever links lead to either.
func folderHolds(outer, inner string) bool {
	if real, err := filepath.EvalSymlinks(outer); err == nil {
		outer = real
	}
	if real, err := filepath.EvalSymlinks(inner); err == nil {
		inner = real
	}
	rel, err := filepath.Rel(outer, inner)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// workspaceFolders are the further folders a workspace's sessions work in.
func (d *Daemon) workspaceFolders(workspaceID string) []string {
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil || !ok {
		return nil
	}
	return ws.ExtraDirs
}

// extraDirsOf are the further folders of the workspaces at root.
func (d *Daemon) extraDirsOf(root string) []string {
	workspaces, err := d.store.ListWorkspaces(false)
	if err != nil {
		return nil
	}
	root = filepath.Clean(root)
	var dirs []string
	for _, ws := range workspaces {
		if len(ws.ExtraDirs) == 0 || filepath.Clean(ws.Cwd) != root {
			continue
		}
		for _, dir := range ws.ExtraDirs {
			if !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
	}
	return dirs
}
