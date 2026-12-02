//go:build !js

package providers

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// applyLaunch applies per-turn environment and an optional command wrapper.
func applyLaunch(cmd *exec.Cmd, req TurnRequest) {
	if len(req.Env) > 0 {
		env := cmd.Env
		if env == nil {
			env = os.Environ()
		}
		for k, v := range req.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}
	req.Launch.apply(cmd)
	if len(req.Wrap) == 0 {
		return
	}
	args := append([]string(nil), req.Wrap[1:]...)
	args = append(args, cmd.Args...)
	cmd.Path = req.Wrap[0]
	cmd.Args = append([]string{req.Wrap[0]}, args...)
}

// SupportsLaunchWrap reports whether a provider uses launch overrides.
func SupportsLaunchWrap(p Provider) bool {
	switch p.(type) {
	case *ClaudeProvider, *CodexProvider, *ACPProvider:
		return true
	default:
		return false
	}
}

// LaunchOverride replaces how a provider process is started for one provider profile (`command`, `env`, `disallowed_tools` under providers.<id> in config.yaml).
type LaunchOverride struct {
	Command         []string
	Env             map[string]string
	DisallowedTools []string
	// ProfileID and ProfileLabel identify the provider entry the run belongs to (e.g. "my-codex"), used to name provider-side config such as Codex's custom model provider.
	ProfileID    string
	ProfileLabel string
}

// IsZero reports whether the override changes nothing.
func (l LaunchOverride) IsZero() bool {
	return len(l.Command) == 0 && len(l.Env) == 0 && len(l.DisallowedTools) == 0
}

// resolve returns the executable and the arguments that precede the provider's own arguments. A profile command replaces the default binary entirely; otherwise the configured binary path or the default binary is looked up on PATH.
func (l LaunchOverride) resolve(confBinary, defaultBinary string) (bin string, prefix []string, ok bool) {
	if len(l.Command) > 0 {
		path, found := lookupBinary(expandHome(l.Command[0]), "")
		return path, append([]string(nil), l.Command[1:]...), found
	}
	path, found := lookupBinary(confBinary, defaultBinary)
	return path, nil, found
}

// apply adds the profile environment on top of the command's environment (or the daemon's when unset).
func (l LaunchOverride) apply(cmd *exec.Cmd) {
	if len(l.Env) == 0 {
		return
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	for k, v := range l.Env {
		env = append(env, k+"="+expandHome(v))
	}
	cmd.Env = env
}

// environ returns the daemon environment with the profile environment applied, for probes that build their own command.
func (l LaunchOverride) environ(extra map[string]string) []string {
	env := os.Environ()
	for k, v := range l.Env {
		env = append(env, k+"="+expandHome(v))
	}
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

var providerIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// ValidProviderID reports whether id is usable as a provider profile id (lowercase letters, digits and hyphens, starting with a letter).
func ValidProviderID(id string) bool {
	return providerIDPattern.MatchString(id)
}

// MergeProviderOptions deep-merges override over base: nested objects merge recursively, while arrays, scalars and nil replace the base value. Neither input is modified.
func MergeProviderOptions(base, override map[string]any) map[string]any {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]any, len(base)+len(override))
	for k, v := range base {
		out[k] = cloneOptionValue(v)
	}
	for k, v := range override {
		bm, baseIsMap := out[k].(map[string]any)
		om, overIsMap := v.(map[string]any)
		if baseIsMap && overIsMap {
			out[k] = MergeProviderOptions(bm, om)
			continue
		}
		out[k] = cloneOptionValue(v)
	}
	return out
}

func cloneOptionValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, inner := range t {
			out[k] = cloneOptionValue(inner)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = cloneOptionValue(t[i])
		}
		return out
	default:
		return v
	}
}

func optionBool(opts map[string]any, key string) (value, set bool) {
	v, ok := opts[key]
	if !ok {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func optionString(opts map[string]any, key string) string {
	if s, ok := opts[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func optionInt(opts map[string]any, key string) int {
	switch v := opts[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

// MergeEnv returns defaults overlaid with user values; user entries win.
func MergeEnv(user, defaults map[string]string) map[string]string {
	out := make(map[string]string, len(user)+len(defaults))
	for k, v := range defaults {
		out[k] = v
	}
	for k, v := range user {
		out[k] = v
	}
	return out
}
