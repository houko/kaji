package protocol

import "maps"

const (
	MsgSessionPreferencesGetReq     = "session_preferences.get.request"
	MsgSessionPreferencesGetResp    = "session_preferences.get.response"
	MsgSessionPreferencesUpdateReq  = "session_preferences.update.request"
	MsgSessionPreferencesUpdateResp = "session_preferences.update.response"
	MsgSessionPreferencesEvent      = "session_preferences.changed"
	MsgProviderSettingsChanged      = "providers.settings.changed"
)

type ProviderPreference struct {
	Model           string            `json:"model,omitempty"`
	Mode            string            `json:"mode,omitempty"`
	ThinkingByModel map[string]string `json:"thinkingByModel,omitempty"`
}

// SessionPreferences belongs to one daemon. Project paths are relative to that host's filesystem, independent of client-side host aliases.
type SessionPreferences struct {
	Revision            uint64                        `json:"revision"`
	Provider            string                        `json:"provider,omitempty"`
	ProviderPreferences map[string]ProviderPreference `json:"providerPreferences,omitempty"`
	WorktreeByProject   map[string]bool               `json:"worktreeByProject,omitempty"`
}

// SessionPreferenceChange describes one selection. An omitted model preserves the previous selection. An explicit empty model resets it to the CLI default.
type SessionPreferenceChange struct {
	Provider          string          `json:"provider,omitempty"`
	Model             *string         `json:"model,omitempty"`
	Mode              string          `json:"mode,omitempty"`
	Thinking          string          `json:"thinking,omitempty"`
	WorktreeByProject map[string]bool `json:"worktreeByProject,omitempty"`
}

// With applies only the fields a client edited, without mutating a published snapshot.
func (p SessionPreferences) With(change SessionPreferenceChange) SessionPreferences {
	if id := change.Provider; id != "" {
		p.Provider = id
		entries := make(map[string]ProviderPreference, len(p.ProviderPreferences)+1)
		maps.Copy(entries, p.ProviderPreferences)
		pref := entries[id]
		if change.Model != nil {
			pref.Model = *change.Model
		}
		if change.Mode != "" {
			pref.Mode = change.Mode
		}
		if change.Thinking != "" && pref.Model != "" {
			levels := make(map[string]string, len(pref.ThinkingByModel)+1)
			maps.Copy(levels, pref.ThinkingByModel)
			levels[pref.Model] = change.Thinking
			pref.ThinkingByModel = levels
		}
		entries[id] = pref
		p.ProviderPreferences = entries
	}
	if len(change.WorktreeByProject) > 0 {
		choices := make(map[string]bool, len(p.WorktreeByProject)+len(change.WorktreeByProject))
		maps.Copy(choices, p.WorktreeByProject)
		maps.Copy(choices, change.WorktreeByProject)
		p.WorktreeByProject = choices
	}
	return p
}
