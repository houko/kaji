//go:build !js

package files

import (
	"errors"
	"path/filepath"
	"sync"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/trash"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxTrashed is how many entries can be taken back out of the trash; the oldest is forgotten first and stays in the trash.
const maxTrashed = 200

// trashedEntries are the entries this daemon moved to the trash, oldest first.
type trashedEntries struct {
	mu   sync.Mutex
	list []trashedEntry
}

type trashedEntry struct {
	id, root string
	full     string // where it was
	item     trash.Item
}

// Trash moves a file or a folder to the trash of this computer. An entry that cannot go there stays, and the result says why.
func (s *Service) Trash(root, rel string) (protocol.FileDeleteResult, error) {
	defer s.changed(root, rel)
	full, err := s.deletable(root, rel)
	if err != nil {
		return protocol.FileDeleteResult{}, err
	}
	item, err := trash.Move(full)
	if err != nil {
		return protocol.FileDeleteResult{NoTrash: err.Error()}, nil
	}
	res := protocol.FileDeleteResult{Deleted: true}
	absRoot, err := filepath.Abs(root)
	if err != nil || item.Path == "" {
		return res, nil
	}
	res.UndoID = uuid.NewString()
	t := &s.trashed
	t.mu.Lock()
	defer t.mu.Unlock()
	t.list = append(t.list, trashedEntry{id: res.UndoID, root: absRoot, full: full, item: item})
	if n := len(t.list) - maxTrashed; n > 0 {
		t.list = append([]trashedEntry(nil), t.list[n:]...)
	}
	return res, nil
}

// RestoreTrashed puts the entry id that Trash took out of root back where it was. When that fails it can be tried again.
func (s *Service) RestoreTrashed(root, id string) error {
	defer s.InvalidateGitStatus(root)
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	t := &s.trashed
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, e := range t.list {
		if e.id != id || e.root != absRoot {
			continue
		}
		if err := e.item.Restore(); err != nil {
			return err
		}
		s.changed(root, e.full)
		t.list = append(t.list[:i:i], t.list[i+1:]...)
		return nil
	}
	return errors.New("this deletion can no longer be undone here; the trash of the computer still has it")
}
