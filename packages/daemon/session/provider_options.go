//go:build !js

package session

import (
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// patchProviderOptions applies an UpdateSessionRequest.ProviderOptions patch: a nil value removes the key, anything else is deep-merged over the session's current options.
func patchProviderOptions(current, patch map[string]any) map[string]any {
	next := providers.MergeProviderOptions(current, nil)
	if next == nil {
		next = make(map[string]any, len(patch))
	}
	set := make(map[string]any, len(patch))
	for k, v := range patch {
		if v == nil {
			delete(next, k)
			continue
		}
		set[k] = v
	}
	merged := providers.MergeProviderOptions(next, set)
	if len(merged) == 0 {
		return nil
	}
	return merged
}

// OnSessionInfo applies provider-reported session changes (a session-initiated mode switch or a generated title) to the session snapshot.
func (s *managerSink) OnSessionInfo(info providers.SessionInfo) {
	s.la.mu.Lock()
	changed := false
	if info.ModeID != "" && info.ModeID != s.la.snap.Mode && !(s.la.snap.Mode == protocol.SessionModeAuto && providers.IsDefaultLikeMode(info.ModeID)) {
		s.la.snap.Mode = info.ModeID
		changed = true
	}
	// A provider's generated title replaces only a title Kaji owns, never one the user chose.
	if title := strings.TrimSpace(info.Title); title != "" {
		s.la.titleReported = true
		if title != s.la.snap.Title && !s.la.snap.UserTitled() {
			s.la.snap.Title = title
			s.la.snap.TitleSource = protocol.TitleSourceAuto
			changed = true
		}
	}
	if !changed {
		s.la.mu.Unlock()
		return
	}
	s.la.snap.UpdatedAt = time.Now().UTC()
	saved, err := s.mgr.store.SaveSession(s.la.snap)
	if err == nil {
		s.la.snap = saved
	}
	snap := s.la.snap
	s.la.mu.Unlock()
	s.mgr.broadcastUpdate(snap)
}

var _ providers.SessionInfoSink = (*managerSink)(nil)
