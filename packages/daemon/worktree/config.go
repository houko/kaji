//go:build !js

// Package worktree implements the worktree lifecycle from Paseo's paseo.json `worktree` section: setup commands after creation, teardown commands before removal, auto-opened terminals, runtime env, and service port allocation.
package worktree

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// DefaultTeardownTimeout bounds all teardown commands together, like Paseo's DEFAULT_WORKTREE_TEARDOWN_TIMEOUT_MS.
const DefaultTeardownTimeout = time.Minute

// maxTimerDelayMs is the largest teardownTimeoutMs Paseo accepts (Node's timer limit); larger values fall back to the default.
const maxTimerDelayMs = 2_147_483_647

// TerminalSpec is a terminal opened in a new worktree after setup, running Command.
type TerminalSpec struct {
	Name    string `json:"name,omitempty"`
	Command string `json:"command"`
}

// ServicePortAllocation configures how service script ports are picked: an inclusive "start-end" range, or a script that prints one port.
type ServicePortAllocation struct {
	Range      string `json:"range,omitempty"`
	PortScript string `json:"portScript,omitempty"`
}

// Config is the normalized worktree lifecycle configuration of a checkout.
type Config struct {
	// Source is the file the config came from ("kaji.yaml" or "paseo.json"), empty when neither declares a worktree section.
	Source          string
	Setup           []string
	Teardown        []string
	TeardownTimeout time.Duration
	Terminals       []TerminalSpec
	ServicePorts    *ServicePortAllocation
	// SharedDirectories names gitignored directories of the main checkout (node_modules, .venv) that new worktrees link to instead of reinstalling. They are not commands, so they stay out of Hash.
	SharedDirectories []string
	// IssuePrompt is the template of the first session prompt of a workspace started from an issue, with {{provider}} {{ref}} {{title}} {{body}} {{url}} placeholders (see RenderIssuePrompt). It is text for the session, not a command, so it stays out of Hash.
	IssuePrompt string
}

// HasRepoCommands reports whether the checkout declares any command the daemon would run on its own.
func (c Config) HasRepoCommands() bool {
	return len(c.Setup) > 0 || len(c.Teardown) > 0 || len(c.Terminals) > 0 || (c.ServicePorts != nil && c.ServicePorts.PortScript != "")
}

// Hash fingerprints every repository-provided command, so an approval covers exactly the commands the user saw.
func (c Config) Hash() string {
	if !c.HasRepoCommands() {
		return ""
	}
	payload := struct {
		Setup      []string       `json:"setup"`
		Teardown   []string       `json:"teardown"`
		Terminals  []TerminalSpec `json:"terminals"`
		PortScript string         `json:"portScript"`
	}{c.Setup, c.Teardown, c.Terminals, ""}
	if c.ServicePorts != nil {
		payload.PortScript = c.ServicePorts.PortScript
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// PendingCommands lists the repository commands an approval would allow, in the order they run.
func (c Config) PendingCommands() []string {
	out := append([]string(nil), c.Setup...)
	for _, t := range c.Terminals {
		out = append(out, t.Command)
	}
	out = append(out, c.Teardown...)
	if c.ServicePorts != nil && c.ServicePorts.PortScript != "" {
		out = append(out, c.ServicePorts.PortScript)
	}
	return out
}

type rawWorktree struct {
	Setup             any            `json:"setup" yaml:"setup"`
	Teardown          any            `json:"teardown" yaml:"teardown"`
	TeardownTimeoutMs any            `json:"teardownTimeoutMs" yaml:"teardownTimeoutMs"`
	Terminals         any            `json:"terminals" yaml:"terminals"`
	ServicePorts      map[string]any `json:"servicePorts" yaml:"servicePorts"`
	SharedDirectories any            `json:"sharedDirectories" yaml:"sharedDirectories"`
	IssuePrompt       any            `json:"issuePrompt" yaml:"issuePrompt"`
}

// Load reads the worktree section of kaji.yaml or, failing that, paseo.json in dir. A file that exists but does not parse is an error, as in Paseo's readPaseoConfigOrThrow.
func Load(dir string) (Config, error) {
	if dir == "" {
		return Config{}, nil
	}
	if b, err := os.ReadFile(filepath.Join(dir, "kaji.yaml")); err == nil {
		var doc struct {
			Worktree *rawWorktree `yaml:"worktree"`
		}
		if err := yaml.Unmarshal(b, &doc); err != nil {
			return Config{}, fmt.Errorf("failed to parse kaji.yaml in %s: %w", dir, err)
		}
		if doc.Worktree != nil {
			return normalize("kaji.yaml", *doc.Worktree)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "paseo.json"))
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var doc struct {
		Worktree *rawWorktree `json:"worktree"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return Config{}, fmt.Errorf("failed to parse paseo.json in %s: %w", dir, err)
	}
	if doc.Worktree == nil {
		return Config{}, nil
	}
	return normalize("paseo.json", *doc.Worktree)
}

// LoadShip reads the top-level ship section of kaji.yaml in dir, the repository's delivery policy for Ship. It returns nil when the file or the section is absent, and an error when kaji.yaml does not parse or names an unknown mode.
func LoadShip(dir string) (*protocol.ShipPolicy, error) {
	if dir == "" {
		return nil, nil
	}
	b, err := os.ReadFile(filepath.Join(dir, "kaji.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		Ship *protocol.ShipPolicy `yaml:"ship"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("failed to parse kaji.yaml in %s: %w", dir, err)
	}
	if doc.Ship == nil {
		return nil, nil
	}
	if doc.Ship.Mode != "" && !doc.Ship.Mode.Valid() {
		return nil, fmt.Errorf("kaji.yaml: unknown ship.mode %q (want trunk, branch_pr or custom)", doc.Ship.Mode)
	}
	return doc.Ship, nil
}

func normalize(source string, raw rawWorktree) (Config, error) {
	cfg := Config{
		Source:          source,
		Setup:           normalizeCommands(raw.Setup),
		Teardown:        normalizeCommands(raw.Teardown),
		TeardownTimeout: DefaultTeardownTimeout,
		Terminals:       normalizeTerminals(raw.Terminals),
	}
	for _, dir := range normalizeCommands(raw.SharedDirectories) {
		cfg.SharedDirectories = append(cfg.SharedDirectories, strings.TrimSpace(dir))
	}
	if p, ok := raw.IssuePrompt.(string); ok {
		cfg.IssuePrompt = strings.TrimSpace(p)
	}
	// An invalid limit falls back to the default instead of dropping the commands (Paseo's per-field catch).
	if ms, ok := toPositiveInt(raw.TeardownTimeoutMs); ok && ms <= maxTimerDelayMs {
		cfg.TeardownTimeout = time.Duration(ms) * time.Millisecond
	}
	if raw.ServicePorts != nil {
		alloc := ServicePortAllocation{}
		if r, ok := raw.ServicePorts["range"].(string); ok {
			alloc.Range = strings.TrimSpace(r)
		}
		if s, ok := raw.ServicePorts["portScript"].(string); ok {
			alloc.PortScript = strings.TrimSpace(s)
		}
		if alloc.Range == "" && alloc.PortScript == "" {
			return Config{}, fmt.Errorf("%s: worktree.servicePorts expects range or portScript", source)
		}
		if alloc.Range != "" {
			if _, _, err := ParsePortRange(alloc.Range); err != nil {
				return Config{}, fmt.Errorf("%s: %w", source, err)
			}
		}
		cfg.ServicePorts = &alloc
	}
	return cfg, nil
}

// normalizeCommands accepts a single (possibly multi-line) string or a list of strings, dropping blanks, like Paseo's normalizeLifecycleCommands.
func normalizeCommands(v any) []string {
	switch t := v.(type) {
	case string:
		if strings.TrimSpace(t) != "" {
			return []string{t}
		}
	case []any:
		var out []string
		for _, item := range t {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func normalizeTerminals(v any) []TerminalSpec {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []TerminalSpec
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		cmd, _ := m["command"].(string)
		cmd = strings.TrimSpace(cmd)
		if cmd == "" {
			continue
		}
		name, _ := m["name"].(string)
		out = append(out, TerminalSpec{Name: strings.TrimSpace(name), Command: cmd})
	}
	return out
}

func toPositiveInt(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		if n > 0 && n == float64(int64(n)) {
			return int64(n), true
		}
	case int:
		if n > 0 {
			return int64(n), true
		}
	case int64:
		if n > 0 {
			return n, true
		}
	}
	return 0, false
}

// ParsePortRange parses an inclusive "start-end" TCP port range.
func ParsePortRange(value string) (int, int, error) {
	s := strings.TrimSpace(value)
	dash := strings.IndexByte(s, '-')
	if dash <= 0 || dash > 5 || len(s)-dash-1 <= 0 || len(s)-dash-1 > 5 {
		return 0, 0, fmt.Errorf("invalid service port range %q", value)
	}
	start, ok1 := parseASCIIDigits(s[:dash])
	end, ok2 := parseASCIIDigits(s[dash+1:])
	if !ok1 || !ok2 {
		return 0, 0, fmt.Errorf("invalid service port range %q", value)
	}
	if start < 1 || end > 65535 || start > end {
		return 0, 0, fmt.Errorf("invalid service port range %q: expected an inclusive TCP port range from 1-65535", value)
	}
	return start, end, nil
}

func parseASCIIDigits(s string) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

// layerFiles are the files at the root of a repository that tell which toolchains it is built with.
var layerFiles = []struct{ file, layer string }{
	{"go.work", "go"}, {"go.mod", "go"}, {"package.json", "node"}, {"Cargo.toml", "rust"}, {"pyproject.toml", "python"}, {"requirements.txt", "python"},
}

// LoadCloudLayers returns the toolchains that a cloud node needs for the project in dir, and where that comes from. The section "cloud: {layers: [go, node]}" of its kaji.yaml decides, an empty list included; without it, the files at its root do.
func LoadCloudLayers(dir string) (layers []string, from string, err error) {
	b, err := os.ReadFile(filepath.Join(dir, "kaji.yaml"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}
	var doc struct {
		Cloud struct {
			Layers *[]string `yaml:"layers"`
		} `yaml:"cloud"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, "", fmt.Errorf("failed to parse kaji.yaml in %s: %w", dir, err)
	}
	if set := doc.Cloud.Layers; set != nil {
		if err := protocol.CheckCloudLayers(*set); err != nil {
			return nil, "", fmt.Errorf("kaji.yaml: cloud.layers: %w", err)
		}
		return *set, "kaji.yaml", nil
	}
	var found []string
	for _, f := range layerFiles {
		if info, err := os.Stat(filepath.Join(dir, f.file)); err == nil && info.Mode().IsRegular() && !slices.Contains(layers, f.layer) {
			layers, found = append(layers, f.layer), append(found, f.file)
		}
	}
	if len(found) == 0 {
		return nil, "no go.mod, package.json, Cargo.toml or pyproject.toml at its root", nil
	}
	return layers, "found " + strings.Join(found, ", "), nil
}
