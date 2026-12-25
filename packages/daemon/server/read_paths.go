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
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// errReadOutside answers a read-only session that names a path outside the registered workspaces. It never says whether the path exists.
var errReadOutside = errors.New("permission denied: a read-only session can only read registered workspaces and projects")

// readOnlyPermissions is the most a session without write access reads with. Every request it allows needs an entry in readPathScopes.
var readOnlyPermissions = newSessionPermissions([]protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceRead})

// readPathScope says which paths a read request names, so checkReadPaths can keep a read-only session inside the registered workspaces.
type readPathScope int

const (
	// readNoPath requests identify what they read by ID; a payload that names a path anyway is refused.
	readNoPath readPathScope = iota
	// readCwd requests run in cwd. Their other paths are Git pathspecs, which only reach the repository's own objects.
	readCwd
	// readCwdOrNone requests work without a cwd too, answering from the host's own data or a workspace ID.
	readCwdOrNone
	// readCwdFile requests read path inside cwd.
	readCwdFile
	// readDir requests walk dir, and readDirFiles requests read paths inside it.
	readDir
	readDirFiles
	// readKilnModel requests read a model file by its absolute path, from the Kiln output directory or a registered workspace.
	readKilnModel
	// readRecordedPath requests match path against recorded timelines and never touch the file system.
	readRecordedPath
)

// readPathScopes classifies every request a read-only session may send. An unclassified one is refused, and TestReadOnlyRequestsCheckTheirPaths fails for it.
var readPathScopes = scopesByRequest(map[readPathScope][]string{
	readCwd: {
		protocol.MsgCheckoutStatusReq, protocol.MsgCheckoutDiffReq, protocol.MsgCheckoutDiffRankReq, protocol.MsgCheckoutDiffSubscribeReq, protocol.MsgCheckoutCommitsReq, protocol.MsgCheckoutBranchesReq,
		protocol.MsgCheckoutCommitDiffReq, protocol.MsgCheckoutCommitFileDiffReq, protocol.MsgCheckoutCheckDetailsReq, protocol.MsgPullRequestTimelineReq, protocol.MsgValidateBranchReq, protocol.MsgWorktreeListReq,
		protocol.MsgForgePRListReq, protocol.MsgForgePRChecksReq, protocol.MsgForgePRTimelineReq, protocol.MsgForgeIssueListReq, protocol.MsgForgeInfoReq, protocol.MsgForgeSearchReq, protocol.MsgForgeItemReq,
		protocol.MsgFileSearchReq,
		// Without a cwd these two answer for the whole host: every folder in it, and every provider session.
		protocol.MsgDirSuggestReq, protocol.MsgFetchProviderSessionsReq,
	},
	readCwdOrNone: {
		protocol.MsgFileContentSearchReq, protocol.MsgScriptListReq, protocol.MsgScriptOutputReq, protocol.MsgPortsListReq, protocol.MsgSkillListReq, protocol.MsgProviderCommandsReq, protocol.MsgListCommandsReq,
	},
	readCwdFile:      {protocol.MsgFileListReq, protocol.MsgFileReadReq, protocol.MsgFileVersionReq, protocol.MsgFileSubscribeReq},
	readDir:          {protocol.MsgDirSyncManifestReq},
	readDirFiles:     {protocol.MsgDirSyncReadReq},
	readKilnModel:    {protocol.MsgKilnReadModelReq},
	readRecordedPath: {protocol.MsgSessionFindByFileReq},
	readNoPath: {
		// Sessions and their history
		protocol.MsgSessionSearchReq, protocol.MsgFetchSessionsReq, protocol.MsgFetchSessionReq, protocol.MsgCreationSubscribeReq, protocol.MsgWaitForFinishReq, protocol.MsgFetchTimelineReq, protocol.MsgTimelineSetSubscriptionReq, protocol.MsgTimelineListPromptsReq,
		protocol.MsgCanvasWatchReq, protocol.MsgCanvasUnwatchReq, protocol.MsgSessionReadReq, protocol.MsgSessionActivityReq, protocol.MsgSessionBriefReq, protocol.MsgAgentWorkerReq, protocol.MsgBackgroundWorkListReq, protocol.MsgProviderSubagentsListReq, protocol.MsgProviderSubagentTimelineReq, protocol.MsgSessionLockListReq,
		protocol.MsgSessionMoveEstimateReq, protocol.MsgSessionMoveListReq, protocol.MsgSessionImportPreflightReq, protocol.MsgMirrorListReq, protocol.MsgWorkspaceMirrorPackageReq, protocol.MsgWorkspaceMirrorUnsubscribeReq,
		// Projects, workspaces, reviews and boards
		protocol.MsgProjectListReq, protocol.MsgProjectIconReq, protocol.MsgProjectSuggestReq, protocol.MsgFetchWorkspacesReq, protocol.MsgWorkspaceEnvGetReq, protocol.MsgSecretListReq, protocol.MsgLabelListReq, protocol.MsgDirectoryChangesReq,
		protocol.MsgWorkspaceSetupStatusReq, protocol.MsgWorkspaceRecoveryInspectReq, protocol.MsgWorkspaceArchiveInspectReq, protocol.MsgWorkspaceCleanupPreviewReq, protocol.MsgWorkspaceCleanupReportReq, protocol.MsgWorkspaceSpaceScanReq,
		protocol.MsgReviewNoteListReq, protocol.MsgReviewListReq, protocol.MsgReviewChecksReq, protocol.MsgPromptListReq, protocol.MsgPromptRenderReq, protocol.MsgBoardListReq, protocol.MsgBoardCardListReq,
		protocol.MsgCheckoutDiffUnsubscribeReq, protocol.MsgFileUnsubscribeReq, protocol.MsgScriptRunningReq, protocol.MsgTerminalListReq, protocol.MsgTerminalAttachReq, protocol.MsgTerminalCaptureReq, protocol.MsgTerminalFocusReq,
		// Forges and issue trackers by account
		protocol.MsgForgeRepoSearchReq, protocol.MsgForgeAccountsReq, protocol.MsgSessionPRRefListReq, protocol.MsgChangeRequestWatchListReq, protocol.MsgLinearIssueListReq, protocol.MsgJiraIssueListReq,
		// Bots. Scanning a folder to import walks another app's directory and follows its links, so a read-only session can only have a pasted reply scanned.
		protocol.MsgBotImportScanReq, protocol.MsgBotListReq, protocol.MsgBotGetReq, protocol.MsgBotTemplatesReq, protocol.MsgBotMemoryGetReq, protocol.MsgBotItemListReq, protocol.MsgBotLookAroundReq, protocol.MsgBotSuggestionListReq,
		protocol.MsgBotGroupListReq, protocol.MsgBotGroupMessagesReq, protocol.MsgBotGroupMemoryGetReq, protocol.MsgBotConnectorListReq, protocol.MsgStudioOperationsReq, protocol.MsgStudioReportsReq, protocol.MsgStudioStaffReq,
		// Host, providers and connections
		protocol.MsgDaemonStatusReq, protocol.MsgDaemonConfigGetReq, protocol.MsgDiagnosticsReq, protocol.MsgDaemonLogsReq, protocol.MsgDaemonBusyReq, protocol.MsgClusterStatusReq, protocol.MsgHostLoadReq, protocol.MsgPlacementStatusReq, protocol.MsgMachineStatusReq, protocol.MsgResourcesSnapshotReq, protocol.MsgRemoteDesktopStatusReq, protocol.MsgKeepAwakeGetReq,
		protocol.MsgProfileListReq, protocol.MsgAgentSkillsStatusReq, protocol.MsgSessionPreferencesGetReq, protocol.MsgProvidersListReq, protocol.MsgProviderCheckUpdatesReq, protocol.MsgProviderRefreshReq, protocol.MsgProviderDiagnosticReq, protocol.MsgProviderUpdateCheckReq, protocol.MsgACPCatalogListReq, protocol.MsgUsageSnapshotReq,
		protocol.MsgTunnelStatusReq, protocol.MsgTunnelProvidersReq, protocol.MsgTunnelExposuresReq, protocol.MsgHubHostsReq, protocol.MsgPushRegisterReq, protocol.MsgPushUnregisterReq, protocol.MsgPushListReq, protocol.MsgPushTestReq, protocol.MsgSpeechStatusReq, protocol.MsgSpeechLocalModelsListReq,
		protocol.MsgKilnStatusReq, protocol.MsgGoogleWorkStatusReq, protocol.MsgGoogleWorkRecentReq, protocol.MsgGoogleWorkMailReviewReq,
		protocol.MsgUnsubscribeReq, protocol.MsgSessionEventsSetSubscriptionReq, protocol.MsgClientHeartbeat,
	},
})

func scopesByRequest(byScope map[readPathScope][]string) map[string]readPathScope {
	out := make(map[string]readPathScope)
	for scope, types := range byScope {
		for _, t := range types {
			out[t] = scope
		}
	}
	return out
}

// requestPaths decodes the path fields of any read request with the same JSON rules as its handler, so both see the same value of a repeated or differently cased key.
type requestPaths struct {
	Cwd       string   `json:"cwd"`
	Path      string   `json:"path"`
	Dir       string   `json:"dir"`
	Paths     []string `json:"paths"`
	SourceDir string   `json:"sourceDir"`
	RepoRoot  string   `json:"repoRoot"`
}

func (p requestPaths) named() bool {
	return p.Cwd != "" || p.Path != "" || p.Dir != "" || p.SourceDir != "" || p.RepoRoot != "" || len(p.Paths) > 0
}

const (
	rootRealCacheTTL     = 5 * time.Second
	rootRealCacheMaxSize = 2048
)

type cachedRealPath struct {
	real      string
	ok        bool
	expiresAt time.Time
}

func (d *Daemon) resolveRootRealPath(dir string) (string, bool) {
	now := time.Now()
	d.rootRealMu.RLock()
	if entry, found := d.rootRealCache[dir]; found && now.Before(entry.expiresAt) {
		d.rootRealMu.RUnlock()
		return entry.real, entry.ok
	}
	d.rootRealMu.RUnlock()

	real, err := realReadPath(dir)
	ok := err == nil

	d.rootRealMu.Lock()
	if d.rootRealCache == nil || len(d.rootRealCache) >= rootRealCacheMaxSize {
		d.rootRealCache = make(map[string]cachedRealPath, 64)
	}
	d.rootRealCache[dir] = cachedRealPath{real: real, ok: ok, expiresAt: now.Add(rootRealCacheTTL)}
	d.rootRealMu.Unlock()
	return real, ok
}

// checkReadPaths refuses a request of a session without workspace.write that names a path outside the registered workspaces. Sessions that can write already run sessions and terminals on the host, so nothing changes for them.
func (d *Daemon) checkReadPaths(ctx context.Context, client *wsClient, sm protocol.SessionMessage) error {
	if client.permissions().has(protocol.PermWorkspaceWrite) {
		return nil
	}
	scope, ok := readPathScopes[sm.Type]
	if !ok {
		if readOnlyPermissions.allowsInbound(sm.Type) {
			return errReadOutside
		}
		// Whatever else the session may send has its own permission, such as creating a workspace.
		return nil
	}
	if scope == readRecordedPath {
		return nil
	}
	var req requestPaths
	if len(sm.Data) > 0 {
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			return err
		}
	}
	switch scope {
	case readCwd:
		return d.checkReadable(ctx, req.Cwd)
	case readCwdOrNone:
		if req.Cwd == "" {
			return nil
		}
		return d.checkReadable(ctx, req.Cwd)
	case readCwdFile:
		return d.checkReadable(ctx, req.Cwd, req.Path)
	case readDir:
		return d.checkReadable(ctx, req.Dir)
	case readDirFiles:
		return d.checkReadable(ctx, req.Dir, req.Paths...)
	case readKilnModel:
		if d.isKilnOutput(req.Path) {
			return nil
		}
		return d.checkReadable(ctx, req.Path)
	default:
		if req.named() {
			return errReadOutside
		}
		return nil
	}
}

// checkAbsoluteDir refuses a git or worktree request for a relative directory, which git would look for below the directory the daemon was started in and may find another repository there.
func checkAbsoluteDir(sm protocol.SessionMessage) error {
	if !strings.Contains(sm.Type, "checkout") && !strings.HasPrefix(sm.Type, "worktree.") && sm.Type != protocol.MsgPullRequestTimelineReq {
		return nil
	}
	var req requestPaths
	// What does not decode is left to the request's own handler.
	_ = json.Unmarshal(sm.Data, &req)
	for _, dir := range []string{req.Cwd, req.RepoRoot} {
		if dir != "" && !filepath.IsAbs(dir) {
			return fmt.Errorf("%q is not an absolute path on the daemon's computer", dir)
		}
	}
	return nil
}

// checkReadable requires dir, and each of rels inside it, to lie in a registered workspace or project, or in another checkout of the same repository, once symbolic links are resolved.
func (d *Daemon) checkReadable(ctx context.Context, dir string, rels ...string) error {
	if !plainAbsPath(dir) {
		return errReadOutside
	}
	roots, err := d.readRoots()
	if err != nil {
		return err
	}
	realDir, err := realReadPath(dir)
	if err != nil {
		return errReadOutside
	}
	if !withinAny(roots, realDir) {
		checkouts := d.registeredRepoCheckouts(ctx, roots, realDir)
		if !withinAny(checkouts, realDir) {
			return errReadOutside
		}
		roots = append(roots, checkouts...)
	}
	for _, rel := range rels {
		if rel == "" {
			continue
		}
		// Fast path for a single plain path component (no separators, not "." or ".."):
		// one Lstat on realDir/rel avoids re-walking all parent symlinks above dir.
		if !strings.ContainsAny(rel, `/\`) && rel != "." && rel != ".." {
			candidate := realDir + string(filepath.Separator) + rel
			if info, lerr := os.Lstat(candidate); lerr == nil && info.Mode()&os.ModeSymlink == 0 {
				if withinAny(roots, candidate) {
					continue
				}
				checkouts := d.registeredRepoCheckouts(ctx, roots, candidate)
				if !withinAny(checkouts, candidate) {
					return errReadOutside
				}
				roots = append(roots, checkouts...)
				continue
			}
		}
		var stack [2]string
		n := 1
		stack[0] = filepath.Join(dir, filepath.FromSlash(rel))
		// The file requests take an absolute path for itself, and resolve its .. before any link as well.
		if filepath.IsAbs(rel) {
			stack[1] = filepath.Clean(rel)
			n = 2
		}
		for _, p := range stack[:n] {
			real, err := realReadPath(p)
			if err != nil {
				return errReadOutside
			}
			if withinAny(roots, real) {
				continue
			}
			checkouts := d.registeredRepoCheckouts(ctx, roots, real)
			if !withinAny(checkouts, real) {
				return errReadOutside
			}
			roots = append(roots, checkouts...)
		}
	}
	return nil
}

// readRoots lists the registered directories with links resolved: every project, and every workspace that is not archived with the checkout its worktree came from.
func (d *Daemon) readRoots() ([]string, error) {
	projects, err := d.store.ListProjects()
	if err != nil {
		return nil, err
	}
	workspaces, err := d.store.ListWorkspaces(false)
	if err != nil {
		return nil, err
	}
	capHint := len(projects) + len(workspaces)
	seenRaw := make(map[string]struct{}, capHint)
	seenReal := make(map[string]struct{}, capHint)
	roots := make([]string, 0, capHint)
	addDir := func(dir string) {
		if !filepath.IsAbs(dir) {
			return
		}
		if _, dup := seenRaw[dir]; dup {
			return
		}
		seenRaw[dir] = struct{}{}
		if real, ok := d.resolveRootRealPath(dir); ok {
			if _, dup := seenReal[real]; !dup {
				seenReal[real] = struct{}{}
				roots = append(roots, real)
			}
		}
	}
	for _, p := range projects {
		addDir(p.Path)
	}
	for _, ws := range workspaces {
		addDir(ws.Cwd)
		addDir(ws.OriginalWorkDir)
	}
	return roots, nil
}

// registeredRepoCheckouts returns the main checkout and worktrees of the repository path is in when one of them is in roots, so a worktree made outside Kaji and a directory shared from an unregistered main checkout stay readable.
func (d *Daemon) registeredRepoCheckouts(ctx context.Context, roots []string, path string) []string {
	dir := path
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	entries, err := d.git.ListWorktrees(ctx, dir)
	if err != nil {
		return nil
	}
	var checkouts []string
	registered := false
	for _, e := range entries {
		real, err := realReadPath(e.Path)
		if err != nil || e.Bare {
			continue
		}
		checkouts = append(checkouts, real)
		registered = registered || slices.Contains(roots, real)
	}
	if !registered {
		return nil
	}
	return checkouts
}

// isKilnOutput reports whether path is in the directory Kiln builds write to.
func (d *Daemon) isKilnOutput(path string) bool {
	root, err := d.resolveKilnOutputRoot()
	if err != nil || !plainAbsPath(path) {
		return false
	}
	realRoot, rootErr := realReadPath(root)
	real, err := realReadPath(path)
	return rootErr == nil && err == nil && pathWithin(realRoot, real)
}

// plainAbsPath reports whether p means the same to every reader: absolute, without ".." (which the system resolves after links and filepath.Clean before them) or outer spaces (which some handlers trim).
func plainAbsPath(p string) bool {
	if !filepath.IsAbs(p) || p != strings.TrimSpace(p) {
		return false
	}
	for i := 0; i < len(p); {
		j := i
		for j < len(p) && p[j] != '/' && p[j] != '\\' {
			j++
		}
		if j-i == 2 && p[i] == '.' && p[i+1] == '.' {
			return false
		}
		i = j + 1
	}
	return true
}

// realReadPath resolves the links of p. The part of p that does not exist is kept as written, so the request itself reports a missing file; a link to nothing is an error, since its target may appear later.
func realReadPath(p string) (string, error) {
	rest := ""
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			if rest == "" {
				return real, nil
			}
			return filepath.Join(real, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if _, lerr := os.Lstat(p); lerr == nil {
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", err
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func withinAny(roots []string, path string) bool {
	for _, root := range roots {
		if pathWithin(root, path) {
			return true
		}
	}
	return false
}

// pathWithin reports whether path is root or below it; both must have their links resolved.
func pathWithin(root, path string) bool {
	if path == root {
		return true
	}
	if len(root) == 0 || len(path) < len(root) {
		return false
	}
	if root[len(root)-1] == filepath.Separator {
		return strings.HasPrefix(path, root)
	}
	return len(path) > len(root) && path[len(root)] == filepath.Separator && strings.HasPrefix(path, root)
}
