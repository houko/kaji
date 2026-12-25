//go:build !js

package providers

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// LaunchOverride replaces how a provider process is started for one provider profile (`command`, `env`, `disallowed_tools` under providers.<id> in config.yaml).
type LaunchOverride struct {
	Command         []string
	Env             map[string]string
	DisallowedTools []string
	// ProfileID and ProfileLabel identify the provider entry the run belongs to (e.g. "my-codex"), used to name provider-side config such as Codex's custom model provider.
	ProfileID    string
	ProfileLabel string
	// ShimDir is searched before PATH by the launched program; see everyAPIShims.
	ShimDir string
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

// resolveBinary resolves only the executable path without cloning prefix arguments.
func (l LaunchOverride) resolveBinary(confBinary, defaultBinary string) (bin string, ok bool) {
	if len(l.Command) > 0 {
		return lookupBinary(expandHome(l.Command[0]), "")
	}
	return lookupBinary(confBinary, defaultBinary)
}

// apply adds the profile environment on top of the command's environment (or the daemon's when unset).
func (l LaunchOverride) apply(cmd *exec.Cmd) {
	if len(l.Env) > 0 {
		env := cmd.Env
		if env == nil {
			env = os.Environ()
		}
		for k, v := range l.Env {
			env = append(env, k+"="+expandHome(v))
		}
		cmd.Env = env
	}
	l.applyShim(cmd)
}

// applyShim puts ShimDir first on the command's PATH, once.
func (l LaunchOverride) applyShim(cmd *exec.Cmd) {
	if l.ShimDir == "" {
		return
	}
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = prependPath(cmd.Env, l.ShimDir)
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
	if l.ShimDir != "" {
		env = prependPath(env, l.ShimDir)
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

// LaunchWrapper is implemented by providers that start each session's harness as their own process and can therefore run it behind a plugin launch wrap ([...wrap, command, ...args]).
type LaunchWrapper interface {
	SupportsLaunchWrap() bool
}

// SupportsLaunchWrap reports whether p can apply a launch wrap; providers without the method cannot.
func SupportsLaunchWrap(p Provider) bool {
	lw, ok := p.(LaunchWrapper)
	return ok && lw.SupportsLaunchWrap()
}

func (c *ClaudeProvider) SupportsLaunchWrap() bool { return true }
func (c *CodexProvider) SupportsLaunchWrap() bool  { return true }
func (p *ACPProvider) SupportsLaunchWrap() bool    { return true }
func (p *PiRPCProvider) SupportsLaunchWrap() bool  { return true }

// applyLaunch puts the turn's plugin launch environment and wrap on cmd before it starts. The wrap runs the resolved harness path as its argument, without a shell.
func applyLaunch(cmd *exec.Cmd, req TurnRequest) {
	if len(req.LaunchEnv) > 0 {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		for k, v := range req.LaunchEnv {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	// The turn and plugin environments may have replaced PATH since the launch override was applied.
	req.Launch.applyShim(cmd)
	if len(req.Wrap) == 0 {
		return
	}
	args := make([]string, 0, len(req.Wrap)+len(cmd.Args))
	args = append(args, req.Wrap...)
	args = append(args, cmd.Path)
	args = append(args, cmd.Args[1:]...)
	cmd.Path = req.Wrap[0]
	cmd.Args = args
	cmd.Err = nil
}

// usesPluginLaunch reports whether the turn carries plugin launch state that needs a dedicated harness process.
func usesPluginLaunch(req TurnRequest) bool {
	return len(req.LaunchEnv) > 0 || len(req.Wrap) > 0
}

// IDs returns registered provider IDs in registration order.
func (r *Registry) IDs() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.order...)
}
