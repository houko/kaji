//go:build !js

package server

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
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/files"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	projectSuggestionWindow       = 30 * 24 * time.Hour
	projectSuggestionDefaultLimit = 20
	projectSuggestionMaxLimit     = 100
)

// handleWorkspaceShellRPC implements the add-project and onboarding RPCs ported from Paseo: project suggestions from provider session history (server/project-suggestions.ts) and creating a project folder on the host (server/project-directory-service.ts).
func (d *Daemon) handleWorkspaceShellRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgProjectSuggestReq:
		var req protocol.ProjectSuggestionsRequest
		if len(sm.Data) > 0 {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				d.sendSessionReply(client, protocol.MsgProjectSuggestResp, sm.RequestID, nil, err)
				return true
			}
		}
		resp, err := d.listProjectSuggestions(ctx, req, time.Now())
		d.sendSessionReply(client, protocol.MsgProjectSuggestResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgProjectCreateDirReq:
		var req protocol.ProjectCreateDirectoryRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProjectCreateDirResp, sm.RequestID, nil, err)
			return true
		}
		resp := d.createProjectDirectory(ctx, req)
		d.sendSessionReply(client, protocol.MsgProjectCreateDirResp, sm.RequestID, resp, nil)
		return true

	case protocol.MsgProjectIconReq:
		var req protocol.ProjectIconRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProjectIconResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.projectIcon(ctx, client, req.ProjectID)
		d.sendSessionReply(client, protocol.MsgProjectIconResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgProjectSetupSuggestReq:
		var req protocol.ProjectSetupSuggestRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProjectSetupSuggestResp, sm.RequestID, nil, err)
			return true
		}
		command, err := d.suggestProjectSetup(req.ProjectID)
		d.sendSessionReply(client, protocol.MsgProjectSetupSuggestResp, sm.RequestID, protocol.ProjectSetupSuggestResponse{Command: command}, err)
		return true
	}
	return false
}

// suggestProjectSetup is the command that would install the dependencies of a project in its new worktrees. A repository with setup commands of its own gets none, as those run instead of the project's.
func (d *Daemon) suggestProjectSetup(id string) (string, error) {
	proj, ok, err := d.store.GetProject(id)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("project %q not found", id)
	}
	if !proj.IsGitRepo {
		return "", nil
	}
	cfg, err := worktree.Load(proj.Path)
	if err != nil || len(cfg.Setup) > 0 {
		return "", err
	}
	return worktree.SuggestSetup(proj.Path, append(cfg.SharedDirectories, proj.SharedPaths...))
}

// projectIcon finds the icon among the files of the project id names (files.ProjectIcon). The icon may be a link, so a read-only session only gets one that lies in a registered workspace.
func (d *Daemon) projectIcon(ctx context.Context, client *wsClient, id string) (protocol.ProjectIconResponse, error) {
	proj, ok, err := d.store.GetProject(id)
	if err != nil {
		return protocol.ProjectIconResponse{}, err
	}
	if !ok {
		return protocol.ProjectIconResponse{}, fmt.Errorf("project %q not found", id)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	icon, err := files.ProjectIcon(ctx, proj.Path)
	if err != nil || icon.Path == "" || client.permissions().has(protocol.PermWorkspaceWrite) {
		return icon, err
	}
	if err := d.checkReadable(ctx, proj.Path, icon.Path); err != nil {
		return protocol.ProjectIconResponse{}, err
	}
	return icon, nil
}

func (d *Daemon) listProjectSuggestions(ctx context.Context, req protocol.ProjectSuggestionsRequest, now time.Time) (protocol.ProjectSuggestionsResponse, error) {
	since, err := parseSuggestionSince(req.Since, now)
	if err != nil {
		return protocol.ProjectSuggestionsResponse{}, err
	}
	var sessions []protocol.ProviderSessionSummary
	if len(req.Providers) > 0 {
		// Query only the requested providers in parallel instead of scanning every provider's session history on disk.
		seen := make(map[string]struct{}, len(req.Providers))
		unique := make([]string, 0, len(req.Providers))
		for _, id := range req.Providers {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				unique = append(unique, id)
			}
		}
		if len(unique) == 1 {
			if p, ok := d.providers.Get(unique[0]); ok {
				if list, err := p.ListProviderSessions(ctx, ""); err == nil {
					sessions = list
				}
			}
		} else {
			results := make([][]protocol.ProviderSessionSummary, len(unique))
			var wg sync.WaitGroup
			for i, id := range unique {
				p, ok := d.providers.Get(id)
				if !ok {
					continue
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					if list, err := p.ListProviderSessions(ctx, ""); err == nil {
						results[i] = list
					}
				}()
			}
			wg.Wait()
			total := 0
			for _, r := range results {
				total += len(r)
			}
			sessions = make([]protocol.ProviderSessionSummary, 0, total)
			for _, r := range results {
				sessions = append(sessions, r...)
			}
		}
	} else {
		sessions = d.providers.ListAllSessions(ctx, "")
	}

	home, _ := os.UserHomeDir()
	var projectPaths []string
	if projects, err := d.store.ListProjects(); err == nil && len(projects) > 0 {
		projectPaths = make([]string, 0, len(projects))
		for _, p := range projects {
			projectPaths = append(projectPaths, p.Path)
		}
	}
	excluded := suggestionExclusions(home, projectPaths)

	// Deduplicate candidate cwds and resolve their git repo roots with bounded parallelism.
	cwdSet := make(map[string]struct{}, len(sessions))
	uniqueCwds := make([]string, 0, len(sessions))
	for _, s := range sessions {
		if s.Cwd == "" || s.UpdatedAt.Before(since) {
			continue
		}
		cwd := filepath.Clean(s.Cwd)
		if _, dup := cwdSet[cwd]; !dup {
			cwdSet[cwd] = struct{}{}
			uniqueCwds = append(uniqueCwds, cwd)
		}
	}
	type resolvedRoot struct {
		root string
		ok   bool
	}
	resolved := make(map[string]resolvedRoot, len(uniqueCwds))
	if len(uniqueCwds) > 0 {
		out := make([]resolvedRoot, len(uniqueCwds))
		workers := min(len(uniqueCwds), 8)
		if workers == 1 {
			out[0].root, out[0].ok = d.resolveSuggestionCwd(ctx, uniqueCwds[0])
		} else {
			ch := make(chan int, len(uniqueCwds))
			for i := range uniqueCwds {
				ch <- i
			}
			close(ch)
			var wg sync.WaitGroup
			wg.Add(workers)
			for range workers {
				go func() {
					defer wg.Done()
					for i := range ch {
						out[i].root, out[i].ok = d.resolveSuggestionCwd(ctx, uniqueCwds[i])
					}
				}()
			}
			wg.Wait()
		}
		for i, cwd := range uniqueCwds {
			resolved[cwd] = out[i]
		}
	}

	resolve := func(cwd string) (string, bool) {
		r := resolved[cwd]
		return r.root, r.ok
	}

	return protocol.ProjectSuggestionsResponse{
		Suggestions:    buildProjectSuggestions(sessions, since, req.Limit, excluded, resolve),
		ProviderErrors: []protocol.ProviderSuggestionError{},
	}, nil
}

func (d *Daemon) resolveSuggestionCwd(ctx context.Context, cwd string) (string, bool) {
	if !isDir(cwd) {
		return "", false
	}
	root := cwd
	if main, ok := d.git.MainRepoRoot(ctx, cwd); ok {
		root = main
	}
	if root != cwd && !isDir(root) {
		return "", false
	}
	return root, true
}

// suggestionExclusions returns the folders never suggested: the home directory, the filesystem root and the added projects. Each is keyed both as written and with symlinks resolved, because git reports repository roots with symlinks resolved (/var is /private/var on macOS) while projects keep the path they were added with.
func suggestionExclusions(home string, projectPaths []string) map[string]bool {
	excluded := map[string]bool{}
	add := func(p string) {
		c := filepath.Clean(p)
		excluded[c] = true
		if resolved, err := filepath.EvalSymlinks(c); err == nil {
			excluded[resolved] = true
		}
	}
	if home != "" {
		add(home)
		excluded[filepath.VolumeName(home)+string(filepath.Separator)] = true
	}
	for _, p := range projectPaths {
		if p != "" {
			add(p)
		}
	}
	return excluded
}

func parseSuggestionSince(raw string, now time.Time) (time.Time, error) {
	if strings.TrimSpace(raw) == "" {
		return now.Add(-projectSuggestionWindow), nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid since timestamp: %s", raw)
	}
	return t, nil
}

// buildProjectSuggestions groups sessions by the folder a project would be added at, most recent first. resolve maps a session cwd to that folder and reports false when it no longer exists; each cwd is resolved once.
func buildProjectSuggestions(sessions []protocol.ProviderSessionSummary, since time.Time, limit int, excluded map[string]bool, resolve func(cwd string) (string, bool)) []protocol.ProjectSuggestion {
	if limit <= 0 {
		limit = projectSuggestionDefaultLimit
	}
	if limit > projectSuggestionMaxLimit {
		limit = projectSuggestionMaxLimit
	}
	type group struct {
		root      string
		count     int
		providers map[string]bool
		last      time.Time
	}
	roots := map[string]string{}
	unresolved := map[string]bool{}
	groups := map[string]*group{}
	for _, s := range sessions {
		if s.Cwd == "" || s.UpdatedAt.Before(since) {
			continue
		}
		cwd := filepath.Clean(s.Cwd)
		if unresolved[cwd] {
			continue
		}
		root, ok := roots[cwd]
		if !ok {
			r, found := resolve(cwd)
			if !found {
				unresolved[cwd] = true
				continue
			}
			root = filepath.Clean(r)
			roots[cwd] = root
		}
		if excluded[root] {
			continue
		}
		g := groups[root]
		if g == nil {
			g = &group{root: root, providers: map[string]bool{}}
			groups[root] = g
		}
		g.count++
		if s.Provider != "" {
			g.providers[s.Provider] = true
		}
		if s.UpdatedAt.After(g.last) {
			g.last = s.UpdatedAt
		}
	}

	list := make([]*group, 0, len(groups))
	for _, g := range groups {
		list = append(list, g)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].last.Equal(list[j].last) {
			return list[i].last.After(list[j].last)
		}
		return list[i].root < list[j].root
	})
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]protocol.ProjectSuggestion, 0, len(list))
	for _, g := range list {
		providers := make([]string, 0, len(g.providers))
		for p := range g.providers {
			providers = append(providers, p)
		}
		sort.Strings(providers)
		name := filepath.Base(g.root)
		if name == "." || name == string(filepath.Separator) || name == "" {
			name = g.root
		}
		out = append(out, protocol.ProjectSuggestion{
			RootPath:       g.root,
			DisplayName:    name,
			SessionCount:   g.count,
			ProviderIDs:    providers,
			LastActivityAt: g.last.UTC().Format(time.RFC3339),
		})
	}
	return out
}

// createProjectDirectory creates req.Name inside req.ParentPath and registers it as a project, removing the new folder again when registration fails.
func (d *Daemon) createProjectDirectory(ctx context.Context, req protocol.ProjectCreateDirectoryRequest) protocol.ProjectCreateDirectoryResponse {
	fail := func(code, msg, dir string) protocol.ProjectCreateDirectoryResponse {
		return protocol.ProjectCreateDirectoryResponse{DirectoryPath: dir, Error: msg, ErrorCode: code}
	}
	if msg := validateDirectoryName(req.Name); msg != "" {
		return fail(protocol.CreateDirInvalidName, msg, "")
	}
	parentRaw := strings.TrimSpace(req.ParentPath)
	if parentRaw == "" {
		return fail(protocol.CreateDirParentNotFound, "Parent directory is required", "")
	}
	parent, err := filepath.Abs(expandHome(parentRaw))
	if err != nil {
		return fail(protocol.CreateDirParentNotFound, "Parent directory not found: "+parentRaw, "")
	}
	dir := filepath.Join(parent, req.Name)
	if rel, err := filepath.Rel(parent, dir); err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fail(protocol.CreateDirInvalidName, "Directory name must resolve inside the selected parent", "")
	}
	info, err := os.Stat(parent)
	switch {
	case err == nil && !info.IsDir():
		return fail(protocol.CreateDirParentNotFound, "Parent directory not found: "+parent, "")
	case errors.Is(err, fs.ErrPermission):
		return fail(protocol.CreateDirPermissionDenied, "Permission denied reading parent directory: "+parent, "")
	case errors.Is(err, fs.ErrNotExist):
		return fail(protocol.CreateDirParentNotFound, "Parent directory not found: "+parent, "")
	case err != nil:
		return fail(protocol.CreateDirFilesystemError, "Failed to inspect parent directory: "+err.Error(), "")
	}

	if err := os.Mkdir(dir, 0o755); err != nil {
		switch {
		case errors.Is(err, fs.ErrExist):
			return fail(protocol.CreateDirExists, "Directory already exists: "+dir, dir)
		case errors.Is(err, fs.ErrPermission):
			return fail(protocol.CreateDirPermissionDenied, "Permission denied creating directory: "+dir, dir)
		case errors.Is(err, fs.ErrNotExist):
			return fail(protocol.CreateDirParentNotFound, "Parent directory not found: "+parent, dir)
		default:
			return fail(protocol.CreateDirFilesystemError, "Failed to create directory: "+err.Error(), dir)
		}
	}

	proj, err := d.createProject(ctx, protocol.CreateProjectRequest{Path: dir})
	if err != nil {
		if rmErr := os.Remove(dir); rmErr != nil {
			return fail(protocol.CreateDirRegistrationFailed, "Failed to register project and roll back directory: "+rmErr.Error(), dir)
		}
		return fail(protocol.CreateDirRegistrationFailed, "Failed to register project: "+err.Error(), dir)
	}
	return protocol.ProjectCreateDirectoryResponse{DirectoryPath: dir, Project: &proj}
}

// validateDirectoryName returns why name cannot be a single new folder name, or "" when it can.
func validateDirectoryName(name string) string {
	switch {
	case strings.TrimSpace(name) == "":
		return "Directory name cannot be empty"
	case name != strings.TrimSpace(name):
		return "Directory name cannot start or end with whitespace"
	case name == "." || name == "..":
		return "Directory name cannot be . or .."
	case strings.ContainsAny(name, "/\\\x00"):
		return "Directory name must be a single name without path separators"
	case filepath.IsAbs(name) || filepath.VolumeName(name) != "" || (len(name) >= 2 && name[1] == ':'):
		return "Directory name cannot be an absolute path"
	}
	return ""
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}
