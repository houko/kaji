//go:build !js

package session

import (
	"log"
	"os"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
)

// SetPictureDir names the folder that keeps the pictures tools return, with a folder for each session, and clears out those of sessions that no longer exist.
func (m *Manager) SetPictureDir(dir string) {
	m.pictureDir = dir
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if _, ok, err := m.store.GetSession(e.Name()); err == nil && !ok {
			m.deletePictures(e.Name())
		}
	}
}

// Pictures is the store of the pictures that tools returned in a session.
func (m *Manager) Pictures(sessionID string) providers.PictureStore {
	if m.pictureDir == "" || sessionID == "" || sessionID == "." || sessionID == ".." || filepath.Base(sessionID) != sessionID {
		return ""
	}
	return providers.PictureStore(filepath.Join(m.pictureDir, sessionID))
}

func (m *Manager) deletePictures(sessionID string) {
	dir := m.Pictures(sessionID)
	if dir == "" {
		return
	}
	if err := os.RemoveAll(string(dir)); err != nil {
		log.Printf("session %s: delete its pictures: %v", sessionID, err)
	}
}
