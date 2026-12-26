//go:build !js

package providers

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (r *Registry) profile(id string) (*profileProvider, bool) {
	p, ok := r.Get(id)
	if !ok {
		return nil, false
	}
	pp, ok := p.(*profileProvider)
	return pp, ok
}

// Refresh re-discovers one provider's models, modes and controls and returns its updated snapshot.
func (r *Registry) Refresh(ctx context.Context, providerID string) (protocol.ProviderSnapshotEntry, error) {
	p, ok := r.Get(providerID)
	if !ok {
		return protocol.ProviderSnapshotEntry{}, fmt.Errorf("unknown provider %q", providerID)
	}
	var err error
	if pp, ok := p.(*profileProvider); ok {
		rctx, cancel := context.WithTimeout(ctx, catalogRefreshTimeout)
		err = pp.Refresh(rctx)
		cancel()
	}
	snap := p.Snapshot(ctx)
	r.decorate(&snap)
	return snap, err
}

// RefreshIn returns a provider's snapshot with the models and modes it reports for a session in dir. The catalog the registry keeps is the one outside any project and stays as it is. For a provider whose catalog is the same everywhere, and without a dir, it is Refresh.
func (r *Registry) RefreshIn(ctx context.Context, providerID, dir string) (protocol.ProviderSnapshotEntry, error) {
	pp, ok := r.profile(providerID)
	if !ok || dir == "" {
		return r.Refresh(ctx, providerID)
	}
	cp, ok := pp.base.(ProjectCatalogProvider)
	if !ok {
		return r.Refresh(ctx, providerID)
	}
	pctx, cancel := context.WithTimeout(ctx, catalogRefreshTimeout)
	defer cancel()
	cat, err := cp.FetchCatalogIn(pctx, pp.launch, dir)
	if err != nil {
		return protocol.ProviderSnapshotEntry{}, err
	}
	snap := pp.snapshot(ctx, &cat)
	r.decorate(&snap)
	return snap, nil
}

// ListCommands returns a provider's native slash commands and skills for cwd, de-duplicated and sorted.
func (r *Registry) ListCommands(ctx context.Context, providerID, cwd string) ([]protocol.SlashCommand, error) {
	if _, ok := r.Get(providerID); !ok {
		return nil, fmt.Errorf("unknown provider %q", providerID)
	}
	pp, ok := r.profile(providerID)
	if !ok {
		return nil, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmds, err := pp.ListCommands(cctx, cwd)
	seen := make(map[string]bool, len(cmds))
	out := make([]protocol.SlashCommand, 0, len(cmds))
	for _, c := range cmds {
		if c.Name == "" || seen[c.Name] {
			continue
		}
		seen[c.Name] = true
		c.Source = "provider"
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// ListSubagentDefinitions returns the subagents a message to a provider can call in cwd, none for a provider without them.
func (r *Registry) ListSubagentDefinitions(ctx context.Context, providerID, cwd string) ([]protocol.SubagentDefinition, error) {
	p, ok := r.Get(providerID)
	if !ok {
		return nil, fmt.Errorf("unknown provider %q", providerID)
	}
	var launch LaunchOverride
	if pp, ok := p.(*profileProvider); ok {
		p, launch = pp.base, pp.launch
	}
	sl, ok := p.(SubagentLister)
	if !ok {
		return nil, nil
	}
	return sl.ListSubagentDefinitions(ctx, cwd, launch)
}

// Diagnostic reports a provider's configuration, launcher, version and catalog state as label/value rows plus a copyable text block.
func (r *Registry) Diagnostic(ctx context.Context, providerID string) (protocol.ProviderDiagnostic, error) {
	p, ok := r.Get(providerID)
	if !ok {
		return protocol.ProviderDiagnostic{}, fmt.Errorf("unknown provider %q", providerID)
	}
	snap := p.Snapshot(ctx)
	r.decorate(&snap)
	var rows []protocol.SessionMetric
	add := func(label, value, tone string) {
		if value == "" {
			value = "—"
		}
		rows = append(rows, protocol.SessionMetric{Label: label, Value: value, Tone: tone})
	}
	add("Provider", snap.Provider, "")
	add("Label", snap.Label, "")
	if snap.Extends != "" {
		add("Extends", snap.Extends, "")
	}
	source := snap.Source
	if source == "" {
		source = "builtin"
	}
	add("Source", source, "")
	enabled, tone := "yes", "ok"
	if !snap.Enabled {
		enabled, tone = "no", "warning"
	}
	add("Enabled", enabled, tone)

	pp, _ := p.(*profileProvider)
	if pp != nil {
		command := strings.Join(pp.launch.Command, " ")
		if command == "" {
			command = "default"
		}
		add("Command", command, "")
		if len(pp.launch.Env) > 0 {
			keys := make([]string, 0, len(pp.launch.Env))
			for k := range pp.launch.Env {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			// Values may hold credentials; only the variable names are reported.
			add("Environment", strings.Join(keys, ", "), "")
		}
	}
	statusTone := "ok"
	if snap.Status != protocol.ProviderStatusReady {
		statusTone = "danger"
	}
	add("Status", string(snap.Status), statusTone)
	add("Binary", snap.BinaryPath, "")
	if snap.BinaryPath != "" {
		if real, err := filepath.EvalSymlinks(snap.BinaryPath); err == nil && real != snap.BinaryPath {
			add("Resolved binary", real, "")
		}
		version := readVersion(ctx, snap.BinaryPath, versionArgs(pp))
		add("Version", version, "")
	}
	add("Models", fmt.Sprintf("%d", len(snap.Models)), "")
	modes := make([]string, 0, len(snap.Modes))
	for _, m := range snap.Modes {
		modes = append(modes, m.ID)
	}
	add("Modes", strings.Join(modes, ", "), "")
	if len(snap.Controls) > 0 {
		keys := make([]string, 0, len(snap.Controls))
		for _, c := range snap.Controls {
			keys = append(keys, c.Key)
		}
		add("Controls", strings.Join(keys, ", "), "")
	}
	if cp, ok := baseCatalog(pp); ok && snap.Status == protocol.ProviderStatusReady {
		// A live probe (for ACP: initialize + session/new) shows whether the agent starts and answers, not just what was cached.
		pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		started := time.Now()
		cat, err := cp.FetchCatalog(pctx, pp.launch)
		cancel()
		elapsed := time.Since(started).Round(time.Millisecond)
		if err != nil {
			add("Catalog probe", fmt.Sprintf("failed after %s: %s", elapsed, err.Error()), "danger")
		} else {
			add("Catalog probe", fmt.Sprintf("ok in %s · %d models · %d modes · %d commands", elapsed, len(cat.Models), len(cat.Modes), len(cat.Commands)), "ok")
		}
	} else if snap.CatalogError != "" {
		add("Catalog error", snap.CatalogError, "danger")
	}
	if snap.LatestVersion != "" {
		add("Latest version", snap.LatestVersion, "warning")
	}
	if snap.Error != "" {
		add("Error", snap.Error, "danger")
	}
	var b strings.Builder
	for _, row := range rows {
		fmt.Fprintf(&b, "%s: %s\n", row.Label, row.Value)
	}
	return protocol.ProviderDiagnostic{Provider: snap.Provider, Entries: rows, Text: strings.TrimRight(b.String(), "\n")}, nil
}

func baseCatalog(pp *profileProvider) (CatalogProvider, bool) {
	if pp == nil {
		return nil, false
	}
	cp, ok := pp.base.(CatalogProvider)
	return cp, ok
}

// versionArgs keeps a package-runner's package spec (npx -y @google/gemini-cli --acp -> -y @google/gemini-cli --version) so the version probe reports the agent package rather than the runner.
func versionArgs(pp *profileProvider) []string {
	if pp == nil || len(pp.launch.Command) < 2 {
		return []string{"--version"}
	}
	runner := filepath.Base(pp.launch.Command[0])
	switch runner {
	case "npx", "bunx", "pnpx", "uvx":
	default:
		return []string{"--version"}
	}
	var out []string
	rest := pp.launch.Command[1:]
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		out = append(out, a)
		if a == "--from" || a == "-p" || a == "--package" {
			if i+1 < len(rest) {
				i++
				out = append(out, rest[i])
			}
			continue
		}
		if !strings.HasPrefix(a, "-") {
			break
		}
	}
	return append(out, "--version")
}

func readVersion(ctx context.Context, bin string, args []string) string {
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := versionOutput(exec.CommandContext(tctx, bin, args...))
	if line := firstLine(out); line != "" || err == nil {
		return line
	}
	return "unreadable (" + err.Error() + ")"
}

// versionOutput runs cmd, which asks a program for its version, and returns what it printed. Errors and warnings a program prints beside its version, as Codex does when it cannot write to its folder, count only when there is nothing else.
func versionOutput(cmd *exec.Cmd) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if strings.TrimSpace(stdout.String()) == "" {
		return stderr.String(), err
	}
	return stdout.String(), err
}

func firstLine(s string) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(s), "\n", 2)[0])
	if len(line) > 120 {
		line = line[:120]
	}
	return line
}
