//go:build !js

package plugins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	sourceCommandTimeout = 5 * time.Minute
	maxBuildOutputBytes  = 16 * 1024
	toolExitGrace        = 2 * time.Second
)

// ParsedSource is a classified install source.
type ParsedSource struct {
	Kind    string // "directory" | "git" | "npm"
	Path    string // directory
	Remote  string // git
	Subdir  string // git
	Package string // npm
	Version string // npm
	Spec    string
}

// ParseSource classifies a plugin source: a Git URL (any git transport, or user@host:owner/repo), git:owner/repo[:subdir], github:owner/repo[:subdir], npm:package[@version], or a directory path.
func ParseSource(spec string) (ParsedSource, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ParsedSource{}, errors.New("plugin source is required")
	}
	switch {
	case gitremote.IsURL(spec):
		return ParsedSource{Kind: "git", Remote: spec, Spec: spec}, nil
	case strings.HasPrefix(spec, "git:") || strings.HasPrefix(spec, "github:"):
		rest := spec[strings.Index(spec, ":")+1:]
		if gitremote.IsURL(rest) {
			return ParsedSource{Kind: "git", Remote: rest, Spec: spec}, nil
		}
		repo, sub, _ := strings.Cut(rest, ":")
		parts := strings.Split(repo, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return ParsedSource{}, fmt.Errorf("invalid git source %q (use git:owner/repo[:subdir])", spec)
		}
		sub = strings.Trim(filepath.ToSlash(sub), "/")
		if strings.Contains(sub, "..") {
			return ParsedSource{}, fmt.Errorf("invalid subdirectory %q", sub)
		}
		return ParsedSource{Kind: "git", Remote: "https://github.com/" + strings.TrimSuffix(repo, ".git") + ".git", Subdir: sub, Spec: spec}, nil
	case strings.HasPrefix(spec, "npm:"):
		pkg := strings.TrimPrefix(spec, "npm:")
		name, version := pkg, ""
		at := strings.LastIndex(pkg, "@")
		if at > 0 {
			name, version = pkg[:at], pkg[at+1:]
		}
		if name == "" {
			return ParsedSource{}, fmt.Errorf("invalid npm source %q", spec)
		}
		return ParsedSource{Kind: "npm", Package: name, Version: version, Spec: spec}, nil
	default:
		return ParsedSource{Kind: "directory", Path: spec, Spec: spec}, nil
	}
}

func runTool(ctx context.Context, dir string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, sourceCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	setProcessGroup(cmd)
	cmd.Cancel = func() error {
		killProcessGroup(cmd)
		return nil
	}
	// A process that outlives the command and holds its output must not keep the installation waiting.
	cmd.WaitDelay = toolExitGrace
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		// The command itself succeeded.
		err = nil
	}
	text := strings.TrimSpace(out.String())
	if err != nil {
		if len(text) > maxBuildOutputBytes {
			text = text[len(text)-maxBuildOutputBytes:]
		}
		return text, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, text)
	}
	return text, nil
}

func (m *Manager) stagingDir() (string, error) {
	dir := filepath.Join(m.pluginsRoot(), ".staging", uuid.NewString()[:12])
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// runBuild runs manifest.build argv commands in the staged plugin directory, logging each command and its output.
func (m *Manager) runBuild(ctx context.Context, logID, dir string, steps [][]string) error {
	if err := validateBuildSteps(steps); err != nil {
		return err
	}
	logs := m.logRing(logID)
	for _, step := range steps {
		logs.add("kaji", "build: "+strings.Join(step, " "))
		out, err := runTool(ctx, dir, step[0], step[1:]...)
		for _, line := range strings.Split(out, "\n") {
			if strings.TrimSpace(line) != "" {
				logs.add("stdout", line)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type stagedSource struct {
	root      string // checkout or package root (removed on failure)
	pluginDir string
	revision  string
	manifest  protocol.PluginManifest
}

// stageGit clones remote at ref (or the default HEAD) and runs the manifest's build.
func (m *Manager) stageGit(ctx context.Context, remote, ref, subdir, logID string) (stagedSource, error) {
	staging, err := m.stagingDir()
	if err != nil {
		return stagedSource{}, err
	}
	root := filepath.Join(staging, "src")
	fail := func(err error) (stagedSource, error) {
		_ = os.RemoveAll(staging)
		return stagedSource{}, err
	}
	if _, err := runTool(ctx, staging, "git", "clone", "--quiet", "--", remote, root); err != nil {
		return fail(err)
	}
	if ref != "" {
		if err := checkoutRef(ctx, root, ref); err != nil {
			return fail(err)
		}
	}
	rev, err := runTool(ctx, root, "git", "rev-parse", "HEAD")
	if err != nil {
		return fail(err)
	}
	return m.finishStage(ctx, staging, root, subdir, rev, logID, fail)
}

// checkoutRef detaches the clone at ref: a commit or tag already cloned, a remote branch, or anything fetchable from origin.
func checkoutRef(ctx context.Context, root, ref string) error {
	for _, cand := range []string{ref, "origin/" + ref} {
		if rev, err := runTool(ctx, root, "git", "rev-parse", "--verify", "--quiet", cand+"^{commit}"); err == nil && rev != "" {
			_, err := runTool(ctx, root, "git", "checkout", "--quiet", "--detach", rev)
			return err
		}
	}
	if _, err := runTool(ctx, root, "git", "fetch", "--quiet", "origin", ref); err != nil {
		return err
	}
	_, err := runTool(ctx, root, "git", "checkout", "--quiet", "--detach", "FETCH_HEAD")
	return err
}

func (m *Manager) finishStage(ctx context.Context, staging, root, subdir, rev, logID string, fail func(error) (stagedSource, error)) (stagedSource, error) {
	pluginDir := root
	if subdir != "" {
		pluginDir = filepath.Join(root, filepath.FromSlash(subdir))
	}
	if fi, err := os.Stat(pluginDir); err != nil || !fi.IsDir() {
		return fail(fmt.Errorf("plugin directory %q not found in source", subdir))
	}
	manifest, err := loadManifest(pluginDir)
	if err != nil {
		return fail(err)
	}
	if logID == "" {
		logID = manifest.ID
	}
	if err := m.runBuild(ctx, logID, pluginDir, manifest.Build); err != nil {
		return fail(err)
	}
	return stagedSource{root: staging, pluginDir: pluginDir, revision: rev, manifest: manifest}, nil
}

// stageNpm packs name@version with npm (lifecycle scripts disabled), extracts it, installs production dependencies without scripts, and runs the manifest's build.
func (m *Manager) stageNpm(ctx context.Context, name, version, logID string) (stagedSource, error) {
	staging, err := m.stagingDir()
	if err != nil {
		return stagedSource{}, err
	}
	fail := func(err error) (stagedSource, error) {
		_ = os.RemoveAll(staging)
		return stagedSource{}, err
	}
	spec := name
	if version != "" {
		spec += "@" + version
	}
	out, err := runTool(ctx, staging, "npm", "pack", spec, "--json", "--ignore-scripts", "--pack-destination", staging)
	if err != nil {
		return fail(err)
	}
	var packed []struct {
		Filename string `json:"filename"`
		Version  string `json:"version"`
	}
	start := strings.Index(out, "[")
	if start < 0 {
		return fail(fmt.Errorf("npm pack returned no JSON for %s", spec))
	}
	if err := json.Unmarshal([]byte(out[start:]), &packed); err != nil || len(packed) == 0 {
		return fail(fmt.Errorf("npm pack returned no package for %s", spec))
	}
	root := filepath.Join(staging, "package")
	if err := extractTarball(filepath.Join(staging, filepath.Base(packed[0].Filename)), staging); err != nil {
		return fail(err)
	}
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if b, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		_ = json.Unmarshal(b, &pkg)
	}
	if len(pkg.Dependencies) > 0 {
		if _, err := runTool(ctx, root, "npm", "install", "--omit=dev", "--ignore-scripts", "--no-audit", "--no-fund"); err != nil {
			return fail(err)
		}
	}
	return m.finishStage(ctx, staging, root, "", packed[0].Version, logID, fail)
}

// extractTarball unpacks an npm .tgz into dest, rejecting entries that escape it.
func extractTarball(path, dest string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dest, filepath.Clean(filepath.FromSlash(hdr.Name)))
		if rel, err := filepath.Rel(dest, target); err != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("tarball entry %q escapes the destination", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if hdr.Mode&0o111 != 0 {
				mode = 0o755
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, io.LimitReader(tr, 512<<20)); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		}
	}
}

// activate moves a staged source to $KAJI_HOME/plugins/<id> (replacing an older managed checkout) and registers it.
func (m *Manager) activate(st stagedSource, id string, inst *protocol.PluginInstallation, enabled bool) (protocol.PluginManifest, error) {
	finalRoot := filepath.Join(m.pluginsRoot(), id)
	rel, err := filepath.Rel(st.root, st.pluginDir)
	if err != nil {
		_ = os.RemoveAll(st.root)
		return protocol.PluginManifest{}, err
	}
	m.stopPlugin(id)
	old := finalRoot + ".old-" + uuid.NewString()[:8]
	if _, err := os.Stat(finalRoot); err == nil {
		if err := os.Rename(finalRoot, old); err != nil {
			_ = os.RemoveAll(st.root)
			return protocol.PluginManifest{}, err
		}
	}
	if err := os.Rename(st.root, finalRoot); err != nil {
		_ = os.Rename(old, finalRoot)
		_ = os.RemoveAll(st.root)
		return protocol.PluginManifest{}, err
	}
	_ = os.RemoveAll(old)
	inst.Root = finalRoot
	inst.Revision = st.revision
	inst.InstalledAt = time.Now().UTC()
	return m.installDirectory(filepath.Join(finalRoot, rel), id, inst, enabled)
}

// InstallSource installs a plugin from a directory, Git, or npm source. idOverride replaces the manifest id; ref selects the initial Git branch, tag, or commit.
func (m *Manager) InstallSource(ctx context.Context, req protocol.PluginSourceInstallRequest) (protocol.PluginManifest, error) {
	src, err := ParseSource(req.Source)
	if err != nil {
		return protocol.PluginManifest{}, err
	}
	switch src.Kind {
	case "directory":
		return m.installDirectory(src.Path, req.ID, &protocol.PluginInstallation{Kind: "directory", Spec: src.Spec}, true)
	case "git":
		st, err := m.stageGit(ctx, src.Remote, req.Ref, src.Subdir, req.ID)
		if err != nil {
			return protocol.PluginManifest{}, err
		}
		id := m.resolveInstallID(req.ID, st.manifest)
		if err := m.checkInstallID(id); err != nil {
			_ = os.RemoveAll(st.root)
			return protocol.PluginManifest{}, err
		}
		return m.activate(st, id, &protocol.PluginInstallation{Kind: "git", Spec: src.Spec, Remote: src.Remote, Ref: req.Ref, Subdir: src.Subdir}, true)
	case "npm":
		version := src.Version
		if req.Ref != "" {
			version = req.Ref
		}
		st, err := m.stageNpm(ctx, src.Package, version, req.ID)
		if err != nil {
			return protocol.PluginManifest{}, err
		}
		id := m.resolveInstallID(req.ID, st.manifest)
		if err := m.checkInstallID(id); err != nil {
			_ = os.RemoveAll(st.root)
			return protocol.PluginManifest{}, err
		}
		return m.activate(st, id, &protocol.PluginInstallation{Kind: "npm", Spec: src.Spec, Package: src.Package}, true)
	}
	return protocol.PluginManifest{}, fmt.Errorf("unsupported plugin source %q", req.Source)
}

func (m *Manager) resolveInstallID(override string, manifest protocol.PluginManifest) string {
	if id := strings.TrimSpace(override); id != "" {
		return id
	}
	return manifest.ID
}

func (m *Manager) checkInstallID(id string) error {
	if !validPluginID(id) {
		return fmt.Errorf("invalid plugin id %q (set one with --id)", id)
	}
	if isBuiltinID(id) {
		return fmt.Errorf("plugin id %q is reserved by a built-in plugin", id)
	}
	return nil
}

// PreviewUpdates checks managed plugins for updates without changing anything. ref (git) or version (npm) pins an explicit target for one plugin.
func (m *Manager) PreviewUpdates(ctx context.Context, req protocol.PluginUpdatePreviewRequest) ([]protocol.PluginUpdatePreview, error) {
	list, err := m.listPlugins()
	if err != nil {
		return nil, err
	}
	if req.PluginID == "" && (req.Ref != "" || req.Version != "") {
		return nil, errors.New("an explicit target requires one plugin id")
	}
	var out []protocol.PluginUpdatePreview
	found := false
	for _, p := range list {
		if p.Source == "builtin" || (req.PluginID != "" && p.ID != req.PluginID) {
			continue
		}
		found = true
		out = append(out, m.previewOne(ctx, p, req.Ref, req.Version))
	}
	if req.PluginID != "" && !found {
		return nil, fmt.Errorf("plugin %q not found", req.PluginID)
	}
	return out, nil
}

func (m *Manager) previewOne(ctx context.Context, p protocol.PluginManifest, ref, version string) protocol.PluginUpdatePreview {
	inst := p.Installation
	pv := protocol.PluginUpdatePreview{PluginID: p.ID, Kind: "directory"}
	if inst == nil || (inst.Kind != "git" && inst.Kind != "npm") {
		pv.Outcome = "unsupported"
		return pv
	}
	pv.Kind = inst.Kind
	pv.Current = inst.Revision
	var target string
	var err error
	switch inst.Kind {
	case "git":
		target, err = gitRemoteRevision(ctx, gitCheckoutDir(inst.Root), inst.Remote, ref)
	case "npm":
		spec := inst.Package + "@" + nonEmpty(version, "latest")
		target, err = runTool(ctx, m.pluginsRoot(), "npm", "view", spec, "version")
		if lines := strings.Split(strings.TrimSpace(target), "\n"); len(lines) > 0 {
			target = strings.Trim(strings.TrimSpace(lines[len(lines)-1]), "'\"")
			if idx := strings.LastIndex(target, " "); idx >= 0 {
				target = strings.Trim(target[idx+1:], "'\"")
			}
		}
	}
	if err != nil {
		pv.Outcome = "error"
		pv.Error = err.Error()
		return pv
	}
	pv.Target = target
	if target == inst.Revision {
		pv.Outcome = "up_to_date"
		return pv
	}
	pv.Outcome = "available"
	pv.Proposal = &protocol.PluginUpdateProposal{PluginID: p.ID, Kind: inst.Kind, ExpectedRevision: inst.Revision, TargetRevision: target, TargetRef: ref, TargetVersion: version}
	return pv
}

func nonEmpty(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// gitCheckoutDir is the clone inside a managed git root ($KAJI_HOME/plugins/<id>/src).
func gitCheckoutDir(root string) string {
	if root == "" {
		return ""
	}
	return filepath.Join(root, "src")
}

// gitRemoteRevision resolves ref (or the remote's default HEAD) to a commit by fetching into the installed checkout without moving it.
func gitRemoteRevision(ctx context.Context, root, remote, ref string) (string, error) {
	if root == "" {
		return "", errors.New("installed checkout is missing")
	}
	target := nonEmpty(ref, "HEAD")
	if _, err := runTool(ctx, root, "git", "fetch", "--quiet", remote, target); err != nil {
		return "", err
	}
	// An annotated tag is an object of its own; the checkout is compared by the commit it names.
	return runTool(ctx, root, "git", "rev-parse", "FETCH_HEAD^{commit}")
}

// ApplyUpdates applies reviewed proposals. Each is checked against the installed revision first; a mismatch is reported as stale and nothing changes. A failed build keeps the running version.
func (m *Manager) ApplyUpdates(ctx context.Context, proposals []protocol.PluginUpdateProposal) []protocol.PluginUpdateResult {
	out := make([]protocol.PluginUpdateResult, 0, len(proposals))
	for _, pr := range proposals {
		out = append(out, m.applyOne(ctx, pr))
	}
	return out
}

func (m *Manager) applyOne(ctx context.Context, pr protocol.PluginUpdateProposal) protocol.PluginUpdateResult {
	res := protocol.PluginUpdateResult{PluginID: pr.PluginID}
	p, ok := m.get(pr.PluginID)
	if !ok || p.Installation == nil {
		res.Outcome, res.Error = "failed", "plugin is not a managed source"
		return res
	}
	inst := *p.Installation
	if inst.Kind != pr.Kind || inst.Revision != pr.ExpectedRevision {
		res.Outcome, res.Error = "stale", "installed revision changed since the preview"
		return res
	}
	var st stagedSource
	var err error
	switch inst.Kind {
	case "git":
		st, err = m.stageGit(ctx, inst.Remote, pr.TargetRevision, inst.Subdir, p.ID)
		if err == nil && st.revision != pr.TargetRevision {
			_ = os.RemoveAll(st.root)
			err = fmt.Errorf("fetched revision %s does not match the reviewed %s", st.revision, pr.TargetRevision)
		}
		if err == nil && pr.TargetRef != "" {
			inst.Ref = pr.TargetRef
		}
	case "npm":
		st, err = m.stageNpm(ctx, inst.Package, pr.TargetRevision, p.ID)
		if err == nil && st.revision != pr.TargetRevision {
			_ = os.RemoveAll(st.root)
			err = fmt.Errorf("packed version %s does not match the reviewed %s", st.revision, pr.TargetRevision)
		}
	default:
		err = fmt.Errorf("unsupported source kind %q", inst.Kind)
	}
	if err != nil {
		m.logRing(p.ID).add("stderr", "update failed: "+err.Error())
		res.Outcome, res.Error = "failed", err.Error()
		return res
	}
	// Recheck after the slow acquisition so a concurrent update is not overwritten.
	cur, ok := m.get(pr.PluginID)
	if !ok || cur.Installation == nil || cur.Installation.Revision != pr.ExpectedRevision {
		_ = os.RemoveAll(st.root)
		res.Outcome, res.Error = "stale", "installed revision changed during the update"
		return res
	}
	updated, err := m.activate(st, p.ID, &inst, cur.Enabled)
	if err != nil {
		res.Outcome, res.Error = "failed", err.Error()
		return res
	}
	res.Outcome = "updated"
	res.Plugin = &updated
	return res
}
