//go:build !js

package session

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxSessionFiles bounds the files SessionFiles lists.
const maxSessionFiles = 1000

// SessionFiles lists the files session sessionID wrote or edited, the last changed first, each once: those of its edit and write tool calls, which need no git repository, and those of its turns' diffs.
func (m *Manager) SessionFiles(sessionID string) (protocol.SessionFilesResponse, error) {
	resp := protocol.SessionFilesResponse{Files: []protocol.SessionFile{}}
	snap, ok := m.Get(sessionID)
	if !ok {
		return resp, errors.New("session not found: " + sessionID)
	}
	touches, err := m.store.SessionFiles(store.SessionFilesQuery{SessionIDs: []string{sessionID}, Patterns: []string{"**"}})
	if err != nil {
		return resp, err
	}
	if len(touches) > 0 {
		resp.Files = make([]protocol.SessionFile, 0, min(len(touches), maxSessionFiles))
	}
	cwdPrefix := ""
	if root := protocol.CleanSearchPath(snap.Cwd); root != "" {
		cwdPrefix = strings.TrimSuffix(root, "/") + "/"
	}
	seen := make(map[string]bool, len(touches))
	for _, t := range touches {
		p := relativeToCwdPrefix(t.Path, cwdPrefix)
		if seen[p] {
			continue
		}
		seen[p] = true
		if len(resp.Files) == maxSessionFiles {
			resp.Truncated = true
			break
		}
		f := protocol.SessionFile{Path: p, Timestamp: t.Timestamp, TurnSeq: t.TurnSeq}
		if snap.Cwd != "" {
			localPath := filepath.FromSlash(p)
			if filepath.IsLocal(localPath) {
				_, err := os.Lstat(filepath.Join(snap.Cwd, localPath))
				f.Deleted = errors.Is(err, fs.ErrNotExist)
			}
		}
		resp.Files = append(resp.Files, f)
	}
	return resp, nil
}

// relativeToCwd is p, a path of the files index, relative to cwd when it is inside.
func relativeToCwd(p, cwd string) string {
	root := protocol.CleanSearchPath(cwd)
	if root == "" {
		return p
	}
	return relativeToCwdPrefix(p, strings.TrimSuffix(root, "/")+"/")
}

func relativeToCwdPrefix(p, prefix string) string {
	if prefix == "" {
		return p
	}
	if rest, ok := strings.CutPrefix(p, prefix); ok && rest != "" {
		return path.Clean(rest)
	}
	return p
}
