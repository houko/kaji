//go:build !js

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/power"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/mod/semver"
)

// updateCheckTTL is how long an update check result is reused.
const updateCheckTTL = time.Hour

// updateSpec describes how a provider CLI checks for and installs its own updates (Paseo provider-installation/*).
type updateSpec struct {
	args  []string
	check func(ctx context.Context, bin string, prefix []string, launch LaunchOverride, installed string) protocol.ProviderUpdateCheck
}

var updateSpecs = map[string]updateSpec{
	"claude": {args: []string{"update"}, check: checkByLatestRelease(latestClaudeRelease)},
	"codex":  {args: []string{"update"}, check: checkByLatestRelease(latestCodexRelease)},
	"pi":     {args: []string{"update", "--self"}, check: checkByLatestRelease(latestPiRelease)},
	"omp":    {args: []string{"update"}, check: checkOMPUpdate},
	// OpenCode's update source depends on its channel and install method, which only the binary knows, so it has no check.
	"opencode": {args: []string{"upgrade"}},
}

type updateCacheKey struct {
	kind string
	bin  string
}

var (
	updateCacheMu sync.RWMutex
	updateCache   = map[updateCacheKey]cachedUpdateCheck{}
	releaseClient = &http.Client{Timeout: 15 * time.Second}
)

type cachedUpdateCheck struct {
	check protocol.ProviderUpdateCheck
	at    time.Time
}

func checkByLatestRelease(lookup func(ctx context.Context, bin string, launch LaunchOverride) (string, error)) func(context.Context, string, []string, LaunchOverride, string) protocol.ProviderUpdateCheck {
	return func(ctx context.Context, bin string, _ []string, launch LaunchOverride, installed string) protocol.ProviderUpdateCheck {
		real := bin
		if r, err := filepath.EvalSymlinks(bin); err == nil {
			real = r
		}
		latest, err := lookup(ctx, real, launch)
		if err != nil {
			return protocol.ProviderUpdateCheck{Status: "unknown", Message: err.Error()}
		}
		return compareWithLatestRelease(installed, latest)
	}
}

var releasePattern = regexp.MustCompile(`\bv?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)`)

// parseReleaseVersion extracts the first major.minor.patch version from CLI output or a release tag and returns it as a canonical semver string with a leading "v", or "" when there is none.
func parseReleaseVersion(s string) string {
	m := releasePattern.FindStringSubmatch(s)
	if m == nil || !semver.IsValid("v"+m[1]) {
		return ""
	}
	return "v" + m[1]
}

// compareWithLatestRelease compares major.minor.patch releases with semver precedence, so a prerelease sorts before its release and prereleases order by their dot-separated identifiers.
func compareWithLatestRelease(installed, latest string) protocol.ProviderUpdateCheck {
	iv := parseReleaseVersion(installed)
	lv := parseReleaseVersion(latest)
	if iv == "" {
		return protocol.ProviderUpdateCheck{Status: "unknown", Message: "The installed version is not readable"}
	}
	if lv == "" {
		return protocol.ProviderUpdateCheck{Status: "unknown", Message: "Unrecognized release " + latest}
	}
	if semver.Compare(lv, iv) > 0 {
		return protocol.ProviderUpdateCheck{Status: "available", LatestVersion: strings.TrimSpace(latest)}
	}
	return protocol.ProviderUpdateCheck{Status: "current"}
}

var caskPattern = regexp.MustCompile(`/Caskroom/([^/]+)/`)

func homebrewCask(path string) string {
	if m := caskPattern.FindStringSubmatch(path); m != nil {
		return m[1]
	}
	return ""
}

func fetchRelease(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "kaji")
	resp, err := releaseClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned %d", u, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

func fetchReleaseField(ctx context.Context, u, field string) (string, error) {
	b, err := fetchRelease(ctx, u)
	if err != nil {
		return "", err
	}
	var body map[string]any
	if err := json.Unmarshal(b, &body); err != nil {
		return "", err
	}
	v, ok := body[field].(string)
	if !ok {
		return "", fmt.Errorf("%s has no %s", u, field)
	}
	return v, nil
}

func fetchHomebrewCaskVersion(ctx context.Context, cask string) (string, error) {
	return fetchReleaseField(ctx, "https://formulae.brew.sh/api/cask/"+url.PathEscape(cask)+".json", "version")
}

func latestClaudeRelease(ctx context.Context, bin string, launch LaunchOverride) (string, error) {
	if cask := homebrewCask(bin); cask != "" {
		return fetchHomebrewCaskVersion(ctx, cask)
	}
	channel := "latest"
	if b, err := os.ReadFile(filepath.Join(claudeConfigDir(launch), "settings.json")); err == nil {
		var settings map[string]any
		if json.Unmarshal(b, &settings) == nil {
			if c, _ := settings["autoUpdatesChannel"].(string); c == "latest" || c == "stable" || c == "rc" {
				channel = c
			}
		}
	}
	b, err := fetchRelease(ctx, "https://downloads.claude.ai/claude-code-releases/"+channel)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func latestCodexRelease(ctx context.Context, bin string, _ LaunchOverride) (string, error) {
	if cask := homebrewCask(bin); cask != "" {
		return fetchHomebrewCaskVersion(ctx, cask)
	}
	tag, err := fetchReleaseField(ctx, "https://api.github.com/repos/openai/codex/releases/latest", "tag_name")
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(tag, "rust-v"), nil
}

func latestPiRelease(ctx context.Context, _ string, _ LaunchOverride) (string, error) {
	return fetchReleaseField(ctx, "https://pi.dev/api/latest-version", "version")
}

var ompAvailablePattern = regexp.MustCompile(`New version available:\s*(\S+)`)

// checkOMPUpdate asks OMP itself (`omp update --check`).
func checkOMPUpdate(ctx context.Context, bin string, prefix []string, launch LaunchOverride, _ string) protocol.ProviderUpdateCheck {
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, bin, append(append([]string(nil), prefix...), "update", "--check")...)
	launch.apply(cmd)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	_ = cmd.Run()
	text := strings.TrimSpace(buf.String())
	if m := ompAvailablePattern.FindStringSubmatch(text); m != nil {
		return protocol.ProviderUpdateCheck{Status: "available", LatestVersion: m[1]}
	}
	if strings.Contains(strings.ToLower(text), "already up to date") {
		return protocol.ProviderUpdateCheck{Status: "current"}
	}
	if text == "" {
		text = "omp update --check printed nothing"
	}
	return protocol.ProviderUpdateCheck{Status: "unknown", Message: text}
}

func (p *profileProvider) resolvedBinary() (bin string, prefix []string, ok bool) {
	if tool := everyAPITool(p.launch.Command); tool != "" {
		// EveryAPI starts the tool it finds on PATH; that is the program to check and update.
		bin, ok = lookupBinary(everyAPIPrograms[tool], "")
		return bin, nil, ok
	}
	if len(p.launch.Command) > 0 {
		return p.launch.resolve("", "")
	}
	snap := p.base.Snapshot(context.Background())
	if snap.BinaryPath == "" {
		return "", nil, false
	}
	return snap.BinaryPath, nil, true
}

// CheckUpdate checks one provider for a newer CLI release, reusing a result younger than an hour (four on battery) unless force is set.
func (r *Registry) CheckUpdate(ctx context.Context, providerID string, force bool) (protocol.ProviderUpdateCheck, error) {
	pp, ok := r.profile(providerID)
	if !ok {
		return protocol.ProviderUpdateCheck{}, fmt.Errorf("unknown provider %q", providerID)
	}
	spec, hasSpec := updateSpecs[pp.kind]
	bin, prefix, installed := pp.resolvedBinary()
	result := protocol.ProviderUpdateCheck{Provider: providerID, CheckedAt: nowISO()}
	if !installed {
		result.Status, result.Message = "unknown", "not installed"
		return result, nil
	}
	source, packaged := packageSourceOf(bin)
	result.CanUpdate = hasSpec || packaged
	if spec.check == nil && !packaged {
		result.Status, result.Message = "unknown", "this provider has no release check"
		return result, nil
	}
	key := updateCacheKey{kind: pp.kind, bin: bin}
	updateCacheMu.RLock()
	cached, hit := updateCache[key]
	updateCacheMu.RUnlock()
	// On battery the cached result is kept four times as long, so background checks run less often (power.StretchInterval).
	if hit && !force && time.Since(cached.at) < power.StretchInterval(updateCheckTTL) {
		c := cached.check
		c.Provider = providerID
		c.CanUpdate = result.CanUpdate
		return c, nil
	}
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	installedVersion := readVersion(tctx, bin, append(append([]string(nil), prefix...), "--version"))
	var check protocol.ProviderUpdateCheck
	if spec.check != nil {
		check = spec.check(tctx, bin, prefix, pp.launch, installedVersion)
	} else {
		check = source.check(tctx, installedVersion)
	}
	check.Provider = providerID
	check.InstalledVersion = installedVersion
	check.CanUpdate = result.CanUpdate
	check.CheckedAt = result.CheckedAt
	updateCacheMu.Lock()
	updateCache[key] = cachedUpdateCheck{check: check, at: time.Now()}
	updateCacheGen.Add(1)
	updateCacheMu.Unlock()
	return check, nil
}

// CheckUpdates checks every installed provider (in parallel) and returns snapshots carrying UpdateAvailable / LatestVersion.
func (r *Registry) CheckUpdates(ctx context.Context, force bool) []protocol.ProviderSnapshotEntry {
	if !force && !autoRefreshEnabled() {
		return r.Snapshots(ctx)
	}
	r.mu.RLock()
	ids := append([]string(nil), r.order...)
	r.mu.RUnlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		pp, ok := r.profile(id)
		if !ok {
			continue
		}
		if _, ok := updateSpecs[pp.kind]; !ok {
			if bin, _, ok := pp.resolvedBinary(); !ok {
				continue
			} else if _, ok := packageSourceOf(bin); !ok {
				continue
			}
		}
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, _ = r.CheckUpdate(ctx, id, force)
		}(id)
	}
	wg.Wait()
	return r.Snapshots(ctx)
}

// decorate fills a snapshot's update fields from the cached update checks.
func (r *Registry) decorate(snap *protocol.ProviderSnapshotEntry) {
	if p, ok := r.Get(snap.Provider); ok {
		markSteering(p, snap)
	}
	pp, ok := r.profile(snap.Provider)
	if !ok {
		return
	}
	decorateWithKind(pp.kind, snap)
}

// markSteering notes whether a message can join a running turn of p.
func markSteering(p Provider, snap *protocol.ProviderSnapshotEntry) {
	sp, ok := p.(SteeringProvider)
	snap.Steers = ok && sp.SupportsSteering()
}

func decorateWithKind(kind string, snap *protocol.ProviderSnapshotEntry) {
	if snap.BinaryPath == "" {
		return
	}
	updateCacheMu.RLock()
	if len(updateCache) == 0 {
		updateCacheMu.RUnlock()
		return
	}
	cached, hit := updateCache[updateCacheKey{kind: kind, bin: snap.BinaryPath}]
	updateCacheMu.RUnlock()
	if hit && cached.check.Status == "available" {
		snap.UpdateAvailable = true
		snap.LatestVersion = cached.check.LatestVersion
	}
}

// updateMu runs one update at a time: two runs of npm or Homebrew trip over each other's lock.
var updateMu sync.Mutex

// SharedProgram lists the providers that run the same program as providerID, itself included.
func (r *Registry) SharedProgram(providerID string) []string {
	out := []string{providerID}
	pp, ok := r.profile(providerID)
	if !ok {
		return out
	}
	bin, _, ok := pp.resolvedBinary()
	if !ok {
		return out
	}
	r.mu.RLock()
	ids := slices.Clone(r.order)
	r.mu.RUnlock()
	for _, id := range ids {
		if other, ok := r.profile(id); ok && id != providerID {
			if b, _, ok := other.resolvedBinary(); ok && b == bin {
				out = append(out, id)
			}
		}
	}
	return out
}

// UpdateProvider runs the provider CLI's own updater (claude update, codex update, opencode upgrade, pi update --self, omp update), or the package manager that installed it when it has none, and returns the output.
func (r *Registry) UpdateProvider(ctx context.Context, providerID string) (protocol.ProviderUpdateResult, error) {
	pp, ok := r.profile(providerID)
	if !ok {
		return protocol.ProviderUpdateResult{}, fmt.Errorf("unknown provider %q", providerID)
	}
	bin, prefix, installed := pp.resolvedBinary()
	if !installed {
		return protocol.ProviderUpdateResult{}, fmt.Errorf("provider %q is not installed", providerID)
	}
	spec, hasSpec := updateSpecs[pp.kind]
	source, packaged := packageSourceOf(bin)
	if !hasSpec && !packaged {
		return protocol.ProviderUpdateResult{}, fmt.Errorf("provider %q cannot update itself; reinstall it instead", providerID)
	}
	updateMu.Lock()
	defer updateMu.Unlock()
	tctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var cmd *exec.Cmd
	if hasSpec {
		cmd = exec.CommandContext(tctx, bin, append(append([]string(nil), prefix...), spec.args...)...)
		pp.launch.apply(cmd)
	} else {
		var err error
		if cmd, err = source.updateCommand(tctx); err != nil {
			return protocol.ProviderUpdateResult{}, err
		}
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	runErr := cmd.Run()
	out := strings.TrimSpace(buf.String())

	verCacheMu.Lock()
	delete(verCache, binaryStamp(bin))
	verCacheGen.Add(1)
	verCacheMu.Unlock()
	version := readVersion(ctx, bin, append(append([]string(nil), prefix...), "--version"))
	key := updateCacheKey{kind: pp.kind, bin: bin}
	updateCacheMu.Lock()
	// A failed update that changed nothing leaves the agent outdated, so that it can be tried again.
	if runErr == nil || version != updateCache[key].check.InstalledVersion {
		delete(updateCache, key)
		updateCacheGen.Add(1)
	}
	updateCacheMu.Unlock()

	res := protocol.ProviderUpdateResult{Provider: providerID, Output: out}
	if runErr != nil {
		if errors.Is(tctx.Err(), context.DeadlineExceeded) {
			return res, fmt.Errorf("update %s timed out", providerID)
		}
		return res, fmt.Errorf("update %s: %w", providerID, runErr)
	}
	res.Version = version
	return res, nil
}
