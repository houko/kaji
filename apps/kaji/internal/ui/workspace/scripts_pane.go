package workspace

import (
	"sort"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

type EnvEntry struct {
	Key   string
	Value string
}

// EnvEntries are env's variables by name.
func EnvEntries(env map[string]string) []EnvEntry {
	out := make([]EnvEntry, 0, len(env))
	for k, v := range env {
		out = append(out, EnvEntry{Key: k, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// SetWorkspaceEnv gives the selected workspace's variable key a value, or removes it when value is nil. sync writes them to the .env file instead of keeping them in Kaji.
func SetWorkspaceEnv(app *state.AppState, key string, value *string, sync bool) {
	ws := app.SelectedWorkspace()
	if ws == nil || key == "" {
		return
	}
	app.SaveWorkspaceEnv(*ws, key, value, sync)
}
