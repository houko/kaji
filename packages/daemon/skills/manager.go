//go:build !js

package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	selectionFileName = "skills.json"
	maxSaveAttempts   = 3
)

// DefaultInstallDirs returns the provider skill roots under home. Codex reads ~/.agents/skills, Claude Code ~/.claude/skills, and Gemini CLI ~/.gemini/config/skills. Append new roots at the end so existing transaction backups keep their indices.
func DefaultInstallDirs(home string) []string {
	return []string{
		filepath.Join(home, ".agents", "skills"),
		filepath.Join(home, ".claude", "skills"),
		filepath.Join(home, ".gemini", "config", "skills"),
	}
}

// Manager is the single writer for installed skills: every operation runs under one lock, so no operation applies a plan computed from a selection another one has already replaced, and no read sees a half-applied directory.
type Manager struct {
	mu       sync.Mutex
	stateDir string
	selPath  string
	txnDir   string
	bundle   fs.FS
	roots    func() ([]string, error)
	// Snapshot reads one commit of a repository for the skills in it.
	Snapshot func(ctx context.Context, repo, ref string) (git.Snapshot, error)

	dirPaths          map[string]map[string]string
	selCached         bool
	selExists         bool
	selSize           int64
	selModNano        int64
	selValue          protocol.AgentSkillSelection
	repoSkillsPath    string
	repoSkillsCached  bool
	repoSkillsExists  bool
	repoSkillsSize    int64
	repoSkillsModNano int64
	repoSkillsValue   []protocol.RepositorySkill
}

// NewManager stores the selection and transaction backups under stateDir (the daemon home) and resolves the provider skill roots from the user's home directory on each operation.
func NewManager(stateDir string) *Manager {
	return newManager(stateDir, BundleFS(), func() ([]string, error) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		return DefaultInstallDirs(home), nil
	})
}

func newManager(stateDir string, bundle fs.FS, roots func() ([]string, error)) *Manager {
	return &Manager{
		stateDir:       stateDir,
		selPath:        filepath.Join(stateDir, selectionFileName),
		repoSkillsPath: filepath.Join(stateDir, repositorySkillsFileName),
		txnDir:         txnRoot(stateDir),
		bundle:         bundle,
		roots:          roots,
	}
}

func (m *Manager) skillDir(root, name string) string {
	if m.dirPaths == nil {
		m.dirPaths = make(map[string]map[string]string, 4)
	}
	byName := m.dirPaths[root]
	if byName == nil {
		byName = make(map[string]string, 8)
		m.dirPaths[root] = byName
	}
	if p, ok := byName[name]; ok {
		return p
	}
	p := filepath.Join(root, name)
	byName[name] = p
	return p
}

// Status reports the selection, the catalog, and the operations needed to converge.
func (m *Manager) Status() (protocol.AgentSkillsSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.converge(func(roots []string, sel protocol.AgentSkillSelection) (protocol.AgentSkillsSnapshot, error) {
		return m.scan(roots, sel)
	})
}

// Reconcile installs missing selected skills and refreshes drifted ones. It never deletes, because managed directories can contain user files; deletions go through Save with confirmation.
func (m *Manager) Reconcile() (protocol.AgentSkillsSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.converge(m.applyNonDestructive)
}

// AutoUpdate repairs selected skills that are installed but out of date, as the daemon does on startup. It installs nothing when no bundled skill is installed yet.
func (m *Manager) AutoUpdate() (protocol.AgentSkillsSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.converge(func(roots []string, sel protocol.AgentSkillSelection) (protocol.AgentSkillsSnapshot, error) {
		snap, err := m.scan(roots, sel)
		if err != nil || snap.State != protocol.SkillsStateDrift {
			return snap, err
		}
		return m.applyNonDestructive(roots, sel)
	})
}

// Uninstall removes every bundled skill from every provider root. The selection is kept so a later install restores the same set.
func (m *Manager) Uninstall() (protocol.AgentSkillsSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.converge(func(roots []string, sel protocol.AgentSkillSelection) (protocol.AgentSkillsSnapshot, error) {
		var first error
		for _, name := range listBundled(m.bundle) {
			if err := removeSkill(name, roots); err != nil && first == nil {
				first = err
			}
		}
		if first != nil {
			return protocol.AgentSkillsSnapshot{}, first
		}
		return m.scan(roots, sel)
	})
}

// Save replaces the selection and converges the provider roots to it. When the new selection would delete skill directories that req.ConfirmedRemovals does not name, nothing changes and the returned snapshot lists them in ConfirmationRequired.
func (m *Manager) Save(req protocol.AgentSkillsSaveRequest) (protocol.AgentSkillsSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	roots, err := m.roots()
	if err != nil {
		return protocol.AgentSkillsSnapshot{}, err
	}
	if err := recoverTransactionsAt(m.txnDir); err != nil {
		return protocol.AgentSkillsSnapshot{}, err
	}
	previous := m.loadSelection()
	next := normalizeSelection(req.Selection)
	confirmed := map[string]bool{}
	for _, name := range req.ConfirmedRemovals {
		confirmed[strings.TrimSpace(name)] = true
	}

	plan, err := m.scan(roots, next)
	if err != nil {
		return protocol.AgentSkillsSnapshot{}, err
	}
	for attempt := 0; attempt < maxSaveAttempts; attempt++ {
		var removals, touched []string
		for _, op := range plan.Ops {
			touched = append(touched, op.Name)
			if op.Kind == protocol.SkillOpDelete {
				removals = append(removals, op.Name)
			}
		}
		for _, name := range removals {
			if !confirmed[name] {
				snap, err := m.scan(roots, previous)
				if err != nil {
					return protocol.AgentSkillsSnapshot{}, err
				}
				snap.ConfirmationRequired = &protocol.AgentSkillsConfirmation{Removals: removals}
				return snap, nil
			}
		}

		txn, err := beginTransaction(m.stateDir, roots, touched)
		if err != nil {
			return protocol.AgentSkillsSnapshot{}, err
		}
		status, applyErr := m.apply(roots, next, plan.Ops)
		if applyErr != nil {
			if rbErr := txn.rollback(); rbErr != nil {
				return protocol.AgentSkillsSnapshot{}, errors.Join(applyErr, rbErr)
			}
			return protocol.AgentSkillsSnapshot{}, applyErr
		}
		// An empty custom selection converges to the intentional not-installed state; zero remaining operations is the invariant.
		if len(status.Ops) == 0 {
			if err := m.storeSelection(next); err != nil {
				if rbErr := txn.rollback(); rbErr != nil {
					return protocol.AgentSkillsSnapshot{}, errors.Join(err, rbErr)
				}
				return protocol.AgentSkillsSnapshot{}, err
			}
			// Selection and disk are already durable; a leftover backup is retried by the next operation's recovery.
			_ = txn.commit()
			return status, nil
		}
		// Another writer changed a directory while the plan applied. Put this plan's mutations back and plan again from a fresh scan.
		if err := txn.rollback(); err != nil {
			return protocol.AgentSkillsSnapshot{}, err
		}
		plan, err = m.scan(roots, next)
		if err != nil {
			return protocol.AgentSkillsSnapshot{}, err
		}
	}
	return protocol.AgentSkillsSnapshot{}, errors.New("skills changed repeatedly while the selection was being saved")
}

func (m *Manager) converge(run func(roots []string, sel protocol.AgentSkillSelection) (protocol.AgentSkillsSnapshot, error)) (protocol.AgentSkillsSnapshot, error) {
	roots, err := m.roots()
	if err != nil {
		return protocol.AgentSkillsSnapshot{}, err
	}
	if err := recoverTransactionsAt(m.txnDir); err != nil {
		return protocol.AgentSkillsSnapshot{}, err
	}
	return run(roots, m.loadSelection())
}

func (m *Manager) applyNonDestructive(roots []string, sel protocol.AgentSkillSelection) (protocol.AgentSkillsSnapshot, error) {
	snap, err := m.scan(roots, sel)
	if err != nil {
		return snap, err
	}
	var ops []protocol.AgentSkillOp
	for _, op := range snap.Ops {
		if op.Kind != protocol.SkillOpDelete {
			ops = append(ops, op)
		}
	}
	return m.apply(roots, sel, ops)
}

// apply runs ops against every root, attempting each root for each skill so one unwritable root does not block healthy ones, then rescans.
func (m *Manager) apply(roots []string, sel protocol.AgentSkillSelection, ops []protocol.AgentSkillOp) (protocol.AgentSkillsSnapshot, error) {
	var first error
	for _, op := range ops {
		switch op.Kind {
		case protocol.SkillOpAdd, protocol.SkillOpUpdate:
			for _, root := range roots {
				if err := syncSkill(m.bundle, op.Name, filepath.Join(root, op.Name), false); err != nil && first == nil {
					first = fmt.Errorf("install %s into %s: %w", op.Name, root, err)
				}
			}
		case protocol.SkillOpDelete:
			if err := removeSkill(op.Name, roots); err != nil && first == nil {
				first = fmt.Errorf("remove %s: %w", op.Name, err)
			}
		}
	}
	if first != nil {
		return protocol.AgentSkillsSnapshot{}, first
	}
	return m.scan(roots, sel)
}

// scan diffs the bundle against every root. A selected skill missing from any root is an add, one whose bundled files differ is an update, and an unselected skill present anywhere is a delete.
func (m *Manager) scan(roots []string, sel protocol.AgentSkillSelection) (protocol.AgentSkillsSnapshot, error) {
	available := listBundled(m.bundle)
	selectAll := sel.Mode == protocol.SkillSelectionAll
	var desired map[string]bool
	if !selectAll {
		desired = make(map[string]bool, len(sel.Skills))
		for _, n := range sel.Skills {
			desired[n] = true
		}
	}

	var rootExistsBuf [8]bool
	var rootExists []bool
	if len(roots) <= len(rootExistsBuf) {
		rootExists = rootExistsBuf[:len(roots)]
	} else {
		rootExists = make([]bool, len(roots))
	}
	activeRoots := 0
	for ri, root := range roots {
		st := statFast(root)
		if st.exists && st.isDir {
			rootExists[ri] = true
			activeRoots++
		}
	}

	snap := protocol.AgentSkillsSnapshot{
		Ops:         []protocol.AgentSkillOp{},
		Available:   available,
		Catalog:     catalog(m.bundle),
		Installed:   []string{},
		InstallDirs: roots,
		Selection:   sel,
	}
	if activeRoots == 0 {
		ops := make([]protocol.AgentSkillOp, 0, len(available))
		for _, name := range available {
			if selectAll || desired[name] {
				ops = append(ops, protocol.AgentSkillOp{Kind: protocol.SkillOpAdd, Name: name})
			}
		}
		snap.Ops = ops
		snap.State = protocol.SkillsStateNotInstalled
		return snap, nil
	}
	snap.Installed = make([]string, 0, len(available))

	// Precompute skill dirs under m.mu (already held) and bundle hashes once per skill.
	nSkills := len(available)
	nRoots := len(roots)
	var wantBuf [16]skillFiles
	var wants []skillFiles
	if preHashed, ok := embeddedBundleHashes(m.bundle); ok && len(preHashed) == nSkills {
		wants = preHashed
	} else {
		if nSkills <= len(wantBuf) {
			wants = wantBuf[:nSkills]
		} else {
			wants = make([]skillFiles, nSkills)
		}
		for si, name := range available {
			want, err := hashBundleSkill(m.bundle, name)
			if err != nil {
				return snap, err
			}
			wants[si] = want
		}
	}

	// Check each existing root in parallel when multiple roots exist (typically 3 provider skill roots),
	// overlapping independent lstat syscalls across cores.
	type skillRootResult struct {
		present bool
		changed bool
		err     error
	}
	totalChecks := nRoots * nSkills
	var resBuf [48]skillRootResult
	var results []skillRootResult
	if totalChecks <= len(resBuf) {
		results = resBuf[:totalChecks]
	} else {
		results = make([]skillRootResult, totalChecks)
	}
	var dirBuf [48]string
	var dirs []string
	if totalChecks <= len(dirBuf) {
		dirs = dirBuf[:totalChecks]
	} else {
		dirs = make([]string, totalChecks)
	}
	for ri, root := range roots {
		if !rootExists[ri] {
			continue
		}
		base := ri * nSkills
		for si, name := range available {
			dirs[base+si] = m.skillDir(root, name)
		}
	}

	checkRoot := func(ri int) {
		base := ri * nSkills
		for si := 0; si < nSkills; si++ {
			dir := dirs[base+si]
			disk, err := hashInstalledSkill(dir)
			if err != nil {
				results[base+si].err = err
				return
			}
			if disk == nil {
				continue
			}
			want := wants[si]
			changed := !bundleMatches(want, disk) || (len(disk) > len(want) && hasRetiredFiles(dir, want, disk))
			results[base+si] = skillRootResult{present: true, changed: changed}
		}
	}

	if activeRoots > 1 {
		var wg sync.WaitGroup
		firstRoot := -1
		for ri := range roots {
			if !rootExists[ri] {
				continue
			}
			if firstRoot < 0 {
				firstRoot = ri
				continue
			}
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				checkRoot(idx)
			}(ri)
		}
		if firstRoot >= 0 {
			checkRoot(firstRoot)
		}
		wg.Wait()
	} else {
		for ri := range roots {
			if rootExists[ri] {
				checkRoot(ri)
			}
		}
	}

	anyInstalled := false
	for si, name := range available {
		present, changed := 0, false
		for ri := range roots {
			if !rootExists[ri] {
				continue
			}
			r := results[ri*nSkills+si]
			if r.err != nil {
				return snap, r.err
			}
			if !r.present {
				continue
			}
			present++
			if r.changed {
				changed = true
			}
		}
		if present > 0 {
			anyInstalled = true
			snap.Installed = append(snap.Installed, name)
		}
		isDesired := selectAll || desired[name]
		switch {
		case isDesired && present < len(roots):
			snap.Ops = append(snap.Ops, protocol.AgentSkillOp{Kind: protocol.SkillOpAdd, Name: name})
		case isDesired && changed:
			snap.Ops = append(snap.Ops, protocol.AgentSkillOp{Kind: protocol.SkillOpUpdate, Name: name})
		case !isDesired && present > 0:
			snap.Ops = append(snap.Ops, protocol.AgentSkillOp{Kind: protocol.SkillOpDelete, Name: name})
		}
	}
	switch {
	case !anyInstalled:
		snap.State = protocol.SkillsStateNotInstalled
	case len(snap.Ops) == 0:
		snap.State = protocol.SkillsStateUpToDate
	default:
		snap.State = protocol.SkillsStateDrift
	}
	return snap, nil
}

type selectionFile struct {
	Selection *protocol.AgentSkillSelection `json:"selection,omitempty"`
}

func (m *Manager) loadSelection() protocol.AgentSkillSelection {
	p := m.selPath
	st := statFast(p)
	if !st.exists {
		m.selCached = true
		m.selExists = false
		m.selValue = protocol.AgentSkillSelection{Mode: protocol.SkillSelectionAll}
		return m.selValue
	}
	sz := st.size
	mt := st.modNano
	if m.selCached && m.selExists && m.selSize == sz && m.selModNano == mt {
		out := m.selValue
		if len(out.Skills) > 0 {
			out.Skills = append([]string(nil), out.Skills...)
		}
		return out
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return protocol.AgentSkillSelection{Mode: protocol.SkillSelectionAll}
	}
	var f selectionFile
	sel := protocol.AgentSkillSelection{Mode: protocol.SkillSelectionAll}
	if json.Unmarshal(b, &f) == nil && f.Selection != nil {
		sel = normalizeSelection(*f.Selection)
	}
	m.selCached = true
	m.selExists = true
	m.selSize = sz
	m.selModNano = mt
	m.selValue = sel
	out := sel
	if len(out.Skills) > 0 {
		out.Skills = append([]string(nil), out.Skills...)
	}
	return out
}

func (m *Manager) storeSelection(sel protocol.AgentSkillSelection) error {
	b, err := json.MarshalIndent(selectionFile{Selection: &sel}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.stateDir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(m.stateDir, selectionFileName+".tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	dst := filepath.Join(m.stateDir, selectionFileName)
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	m.selCached = false
	return nil
}

// normalizeSelection coerces anything other than an explicit custom list to "all" and dedupes and sorts custom names.
func normalizeSelection(sel protocol.AgentSkillSelection) protocol.AgentSkillSelection {
	if sel.Mode != protocol.SkillSelectionCustom {
		return protocol.AgentSkillSelection{Mode: protocol.SkillSelectionAll}
	}
	seen := map[string]bool{}
	names := []string{}
	for _, n := range sel.Skills {
		n = strings.TrimSpace(n)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		names = append(names, n)
	}
	sort.Strings(names)
	return protocol.AgentSkillSelection{Mode: protocol.SkillSelectionCustom, Skills: names}
}
