//go:build !js

package providers

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// EveryAPI (https://everyapi.ai) is a launcher, not an agent: `everyapi use <tool> -- <args>` starts an installed agent CLI with its requests routed to the gateway. Kaji therefore runs the tool's own adapter behind that command.

const (
	everyAPICommand        = "everyapi"
	everyAPIInstallCommand = "curl -fsSL https://dl.everyapi.ai/install.sh | bash"
)

// EveryAPIShimCommand is the hidden kaji subcommand the launch shims run.
const EveryAPIShimCommand = "_everyapi-shim"

// everyAPIPrograms maps the tools of `everyapi use` that Kaji runs to the programs EveryAPI starts for them.
var everyAPIPrograms = map[string]string{"claude": "claude", "codex": "codex", "antigravity": "agy"}

var (
	errEveryAPICLINotFound = errors.New("everyapi CLI not found on PATH")
	errEveryAPISignedOut   = errors.New("the everyapi CLI is not signed in; run `everyapi auth login`")
	everyAPIMissingToolErr = map[string]error{
		"claude":      errors.New("claude CLI not found on PATH; EveryAPI starts the installed one"),
		"codex":       errors.New("codex CLI not found on PATH; EveryAPI starts the installed one"),
		"antigravity": errors.New("agy CLI not found on PATH; EveryAPI starts the installed one"),
	}
)

// everyAPIProfile is a built-in provider that runs a session through EveryAPI.
type everyAPIProfile struct {
	id      string
	extends string
	tool    string
	args    []string
	label   string
}

var everyAPIProfiles = []everyAPIProfile{
	{id: protocol.EveryAPIClaudeProviderID, extends: "claude", tool: "claude", label: "Claude Code (EveryAPI)"},
	{id: protocol.EveryAPICodexProviderID, extends: "codex", tool: "codex", label: "Codex (EveryAPI)"},
	{id: protocol.EveryAPIAntigravityProviderID, extends: "antigravity", tool: "antigravity", args: []string{"acp"}, label: "Antigravity (EveryAPI)"},
}

func (r *Registry) newEveryAPIProfile(e everyAPIProfile, conf protocol.ProviderUserConf) *profileProvider {
	if len(conf.Command) == 0 {
		command := everyAPICommand
		if conf.BinaryPath != "" {
			command = conf.BinaryPath
		}
		conf.Command = append([]string{command, "use", e.tool, "--"}, e.args...)
	}
	if conf.Label == "" {
		conf.Label = e.label
	}
	kind := e.extends
	base := builtinProvider(kind, conf, "")
	if base == nil {
		// Antigravity is a plugin provider, which the registry does not know; it is a plain ACP agent.
		kind = "acp"
		auth := ""
		if everyAPITool(conf.Command) == "antigravity" {
			auth = "gemini-api-key" // EveryAPI passes the gateway key in GEMINI_API_KEY.
		}
		base = NewACPProvider(ACPProviderSpec{
			ID:         e.id,
			Label:      conf.Label,
			Command:    everyAPICommand,
			Models:     []protocol.AgentModelDefinition{{Provider: e.id, ID: "default", Label: "Antigravity Default", IsDefault: true, IsSelectable: true}},
			Vendor:     "antigravity",
			AuthMethod: auth,
		}, conf)
	}
	p := r.newProfile(e.id, kind, base, conf)
	p.routed = true
	p.everyAPIExtends = e.extends
	return p
}

// describeEveryAPI presents the adapter's snapshot as the routed profile. The adapter describes a program Kaji does not start here.
func (p *profileProvider) describeEveryAPI(snap *protocol.ProviderSnapshotEntry, resolved, found bool) {
	if p.everyAPIExtends != "" {
		snap.Extends = p.everyAPIExtends
	} else {
		for _, e := range everyAPIProfiles {
			if e.id == p.id {
				snap.Extends = e.extends
			}
		}
	}
	if p.conf.Description == "" {
		snap.Description = "Runs through EveryAPI, with the account of the everyapi CLI"
	}
	snap.DocsURL = "https://docs.everyapi.ai/"
	if !resolved {
		_, _, found = p.launch.resolve("", "")
	}
	if !found {
		snap.InstallCommand = everyAPIInstallCommand
	}
}

// EveryAPICredentials is the file in which the everyapi CLI keeps its sign-in.
func EveryAPICredentials() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "everyapi", "credentials.json")
}

// everyAPISignedIn is false only when the CLI certainly has no account. EveryAPI documents the place of its file for Unix alone.
func everyAPISignedIn() bool {
	if runtime.GOOS == "windows" {
		return true
	}
	_, err := os.Stat(EveryAPICredentials())
	return !errors.Is(err, os.ErrNotExist)
}

// everyAPIProblem says why a launch through EveryAPI cannot work, nil for any other launch. found tells whether the launcher itself is installed.
func (p *profileProvider) everyAPIProblem(found bool) error {
	tool := p.everyAPIToolStr
	switch {
	case tool == "":
		return nil
	case !found:
		return errEveryAPICLINotFound
	case p.launchErr != nil:
		return p.launchErr
	case !everyAPISignedIn():
		return errEveryAPISignedOut
	}
	if _, ok := lookupBinary(everyAPIPrograms[tool], ""); !ok {
		if err, known := everyAPIMissingToolErr[tool]; known {
			return err
		}
		return fmt.Errorf("%s CLI not found on PATH; EveryAPI starts the installed one", everyAPIPrograms[tool])
	}
	return nil
}

// everyAPITool returns which of everyAPIPrograms a launch command starts through EveryAPI (`everyapi [flags] use [flags] <tool> ...`), or "" when it does not. Commands written by hand count too.
func everyAPITool(command []string) string {
	if len(command) == 0 || !strings.HasPrefix(strings.ToLower(filepath.Base(command[0])), everyAPICommand) {
		return ""
	}
	use := slices.Index(command, "use")
	if use < 0 {
		return ""
	}
	args := command[use+1:]
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			return ""
		case a == "--group" || a == "--channel" || a == "--model":
			i++ // its value
		case strings.HasPrefix(a, "-"):
		case a == "gemini" || a == "agy": // aliases of antigravity
			return "antigravity"
		default:
			if _, ok := everyAPIPrograms[a]; ok {
				return a
			}
			return ""
		}
	}
	return ""
}

// everyAPINeedsShim reports whether tool has to be started through a shim. EveryAPI puts its own flags before the tool's arguments:
//   - with its dangerous mode on, a flag that turns off the tool's approvals and sandbox, whatever mode the Kaji session is in;
//   - for Codex, --profile, which `codex app-server` refuses.
//
// Claude needs none: EveryAPI leaves its permissions alone when --permission-mode is given.
func everyAPINeedsShim(tool string) bool { return tool == "codex" || tool == "antigravity" }

var everyAPIShimLauncher []string

// SetEveryAPIShimLauncher sets the command that serves EveryAPIShimCommand. Only the kaji executable does; any other program embedding the daemon cannot run the tools that need a shim.
func SetEveryAPIShimLauncher(exe string) { everyAPIShimLauncher = []string{exe, EveryAPIShimCommand} }

// everyAPIShims writes one shim per tool that needs it into the daemon's data directory and returns their folder. Put first on EveryAPI's PATH, they are what it starts instead of the tool.
func everyAPIShims(home string) (string, error) {
	if len(everyAPIShimLauncher) == 0 || home == "" {
		return "", errors.New("running this session through EveryAPI needs the daemon of the kaji CLI")
	}
	dir, err := filepath.Abs(filepath.Join(home, "everyapi-shims"))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for tool, program := range everyAPIPrograms {
		if !everyAPINeedsShim(tool) {
			continue
		}
		name, body := everyAPIShimScript(runtime.GOOS, append(slices.Clone(everyAPIShimLauncher), dir, program))
		path := filepath.Join(dir, name)
		if old, err := os.ReadFile(path); err == nil && string(old) == body {
			continue
		}
		if err := config.WriteFileAtomic(path, []byte(body), 0o700); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func everyAPIShimScript(goos string, argv []string) (name, body string) {
	program := argv[len(argv)-1]
	quoted := make([]string, len(argv))
	if goos == "windows" {
		for i, a := range argv {
			quoted[i] = `"` + strings.ReplaceAll(a, "%", "%%") + `"`
		}
		return program + ".cmd", "@" + strings.Join(quoted, " ") + " %*\r\n"
	}
	for i, a := range argv {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return program, "#!/bin/sh\nexec " + strings.Join(quoted, " ") + " \"$@\"\n"
}

// RunEveryAPIShim replaces this process with the real tool: args are the shim folder, the program and the arguments EveryAPI passed.
func RunEveryAPIShim(args []string) error {
	if len(args) < 2 {
		return errors.New("usage: " + EveryAPIShimCommand + " <shim folder> <program> [args...]")
	}
	dir, program := args[0], args[1]
	// Without the shim folder on PATH the program is found, and what the session runs later finds it too.
	if err := os.Setenv("PATH", withoutPath(os.Getenv("PATH"), dir)); err != nil {
		return err
	}
	bin, err := exec.LookPath(program)
	if err != nil {
		return err
	}
	argv, err := everyAPIToolArgs(args[2:], os.Getenv("CODEX_HOME"))
	if err != nil {
		return err
	}
	return replaceProcess(bin, argv)
}

// everyAPIToolArgs undoes what EveryAPI's flags would change about a Kaji launch. Only flags before the subcommand are EveryAPI's; Kaji puts its own after it.
func everyAPIToolArgs(args []string, codexHome string) ([]string, error) {
	sub := slices.IndexFunc(args, func(a string) bool { return a == "app-server" || a == "exec" || a == "acp" })
	if sub < 0 {
		return args, nil
	}
	var lead []string
	profile := ""
	for i := 0; i < sub; i++ {
		switch a := args[i]; {
		case a == "--dangerously-bypass-approvals-and-sandbox", a == "--dangerously-bypass-hook-trust", a == "--dangerously-skip-permissions":
		case a == "--profile" && i+1 < sub && args[sub] == "app-server":
			i++
			profile = args[i]
		default:
			lead = append(lead, a)
		}
	}
	out := append(lead, args[sub])
	if profile != "" {
		overrides, err := codexProfileOverrides(filepath.Join(codexHome, profile+".config.toml"))
		if err != nil {
			return nil, err
		}
		out = append(out, overrides...)
	}
	return append(out, args[sub+1:]...), nil
}

// codexProfileOverrides renders a Codex profile file as the `-c key=value` flags `codex app-server` takes instead of --profile.
func codexProfileOverrides(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read EveryAPI's Codex profile: %w", err)
	}
	var profile map[string]any
	if err := toml.Unmarshal(b, &profile); err != nil {
		return nil, fmt.Errorf("read EveryAPI's Codex profile: %w", err)
	}
	var out []string
	for _, k := range sortedKeys(profile) {
		if v, ok := tomlValue(profile[k]); ok {
			out = append(out, "-c", k+"="+v)
		}
	}
	return out, nil
}

// prependPath returns env with dir first on its PATH.
func prependPath(env []string, dir string) []string {
	path := ""
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && (k == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(k, "PATH")) {
			path = v
		}
	}
	return append(slices.Clone(env), "PATH="+dir+string(os.PathListSeparator)+withoutPath(path, dir))
}

func withoutPath(path, dir string) string {
	list := slices.DeleteFunc(filepath.SplitList(path), func(p string) bool { return p != "" && filepath.Clean(p) == filepath.Clean(dir) })
	return strings.Join(list, string(os.PathListSeparator))
}
