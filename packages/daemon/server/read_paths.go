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
	"sync"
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
		protocol.MsgCheckoutStatusReq, protocol.MsgCheckoutDiffReq, protocol.MsgCheckoutDiffRankReq, protocol.MsgCheckoutDiffSubscribeReq, protocol.MsgCheckoutCommitsReq, protocol.MsgCheckoutBranchesReq, protocol.MsgFolderRepositoriesReq,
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
		protocol.MsgSessionSearchReq, protocol.MsgSessionFilesReq, protocol.MsgFetchSessionsReq, protocol.MsgFetchSessionReq, protocol.MsgCreationSubscribeReq, protocol.MsgWaitForFinishReq, protocol.MsgFetchTimelineReq, protocol.MsgTimelineSetSubscriptionReq, protocol.MsgTimelineListPromptsReq,
		protocol.MsgCanvasWatchReq, protocol.MsgCanvasUnwatchReq, protocol.MsgSessionReadReq, protocol.MsgSessionActivityReq, protocol.MsgSessionBriefReq, protocol.MsgAgentWorkerReq, protocol.MsgBackgroundWorkListReq, protocol.MsgProviderSubagentsListReq, protocol.MsgProviderSubagentTimelineReq, protocol.MsgSessionLockListReq, protocol.MsgSwarmStatusReq, protocol.MsgSwarmEventsReq,
		protocol.MsgSessionMoveEstimateReq, protocol.MsgSessionMoveListReq, protocol.MsgSessionImportPreflightReq, protocol.MsgMirrorListReq, protocol.MsgWorkspaceMirrorPackageReq, protocol.MsgWorkspaceMirrorUnsubscribeReq,
		// Projects, workspaces, reviews and boards
		protocol.MsgArenaStandingsReq, protocol.MsgProjectListReq, protocol.MsgProjectIconReq, protocol.MsgProjectSuggestReq, protocol.MsgFetchWorkspacesReq, protocol.MsgWorkspaceEnvGetReq, protocol.MsgSecretListReq, protocol.MsgMcpServerListReq, protocol.MsgLabelListReq, protocol.MsgDirectoryChangesReq,
		protocol.MsgWorkspaceSetupStatusReq, protocol.MsgWorkspaceRecoveryInspectReq, protocol.MsgWorkspaceArchiveInspectReq, protocol.MsgWorkspaceCleanupPreviewReq, protocol.MsgWorkspaceCleanupReportReq, protocol.MsgWorkspaceSpaceScanReq,
		protocol.MsgReviewNoteListReq, protocol.MsgReviewListReq, protocol.MsgReviewChecksReq, protocol.MsgPromptListReq, protocol.MsgPromptRenderReq, protocol.MsgRuleListReq, protocol.MsgBoardListReq, protocol.MsgBoardCardListReq, protocol.MsgBoardProjectListReq,
		protocol.MsgCheckoutDiffUnsubscribeReq, protocol.MsgFileUnsubscribeReq, protocol.MsgScriptRunningReq, protocol.MsgTerminalListReq, protocol.MsgTerminalAttachReq, protocol.MsgTerminalCaptureReq, protocol.MsgTerminalFocusReq, protocol.MsgTerminalRunningReq,
		// Forges and issue trackers by account
		protocol.MsgForgeRepoSearchReq, protocol.MsgForgeAccountsReq, protocol.MsgGitHubStatusReq, protocol.MsgGitHubRepoListReq, protocol.MsgSessionPRRefListReq, protocol.MsgChangeRequestWatchListReq, protocol.MsgLinearIssueListReq, protocol.MsgJiraIssueListReq,
		// Bots. Scanning a folder to import walks another app's directory and follows its links, so a read-only session can only have a pasted reply scanned.
		protocol.MsgBotImportScanReq, protocol.MsgBotListReq, protocol.MsgBotGetReq, protocol.MsgBotTemplatesReq, protocol.MsgBotMemoryGetReq, protocol.MsgBotItemListReq, protocol.MsgBotLookAroundReq, protocol.MsgBotSuggestionListReq,
		protocol.MsgBotGroupListReq, protocol.MsgBotGroupMessagesReq, protocol.MsgBotGroupMemoryGetReq, protocol.MsgBotConnectorListReq, protocol.MsgStudioOperationsReq, protocol.MsgStudioReportsReq, protocol.MsgStudioStaffReq,
		// Host, providers and connections
		protocol.MsgDaemonStatusReq, protocol.MsgDaemonConfigGetReq, protocol.MsgDiagnosticsReq, protocol.MsgDaemonLogsReq, protocol.MsgDaemonBusyReq, protocol.MsgClusterStatusReq, protocol.MsgHostLoadReq, protocol.MsgPlacementStatusReq, protocol.MsgCloudStatusReq, protocol.MsgCloudActivityReq, protocol.MsgControlWatchReq, protocol.MsgControlStatusReq, protocol.MsgControlSessionsReq, protocol.MsgControlHostReq, protocol.MsgControlDigestReq, protocol.MsgControlPagesReq, protocol.MsgTaskListReq, protocol.MsgTaskGetReq, protocol.MsgTaskSyncReq, protocol.MsgMachineStatusReq, protocol.MsgResourcesSnapshotReq, protocol.MsgRemoteDesktopStatusReq, protocol.MsgKeepAwakeGetReq,
		protocol.MsgProfileListReq, protocol.MsgAgentSkillsStatusReq, protocol.MsgRepositorySkillListReq, protocol.MsgSessionPreferencesGetReq, protocol.MsgProvidersListReq, protocol.MsgProviderCheckUpdatesReq, protocol.MsgProviderRefreshReq, protocol.MsgProviderDiagnosticReq, protocol.MsgProviderUpdateCheckReq, protocol.MsgACPCatalogListReq, protocol.MsgUsageSnapshotReq, protocol.MsgUsageHistoryReq,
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
	d.rootRealCache[strings.Clone(dir)] = cachedRealPath{real: real, ok: ok, expiresAt: now.Add(rootRealCacheTTL)}
	d.rootRealMu.Unlock()
	return real, ok
}

func (d *Daemon) lookupRootRealPath(dir string) (string, bool, bool) {
	now := time.Now()
	d.rootRealMu.RLock()
	entry, found := d.rootRealCache[dir]
	d.rootRealMu.RUnlock()
	if found && now.Before(entry.expiresAt) {
		return entry.real, entry.ok, true
	}
	return "", false, false
}

// decodeRequestPaths fast-parses flat JSON objects with plain string values for requestPaths fields,
// matching encoding/json's case-insensitive key matching. Returns ok=false to fall back to json.Unmarshal
// whenever escapes, nested structures, or "paths" arrays are present.
func decodeRequestPaths(data []byte) (requestPaths, bool) {
	var req requestPaths
	i := 0
	for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n') {
		i++
	}
	if i >= len(data) || data[i] != '{' {
		return req, false
	}
	i++
	for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n') {
		i++
	}
	if i < len(data) && data[i] == '}' {
		i++
		for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n') {
			i++
		}
		return req, i == len(data)
	}
	for {
		if i >= len(data) || data[i] != '"' {
			return req, false
		}
		i++
		kStart := i
		for i < len(data) && data[i] != '"' {
			if data[i] == '\\' || data[i] < 0x20 {
				return req, false
			}
			i++
		}
		if i >= len(data) {
			return req, false
		}
		key := data[kStart:i]
		i++ // skip '"'
		for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n') {
			i++
		}
		if i >= len(data) || data[i] != ':' {
			return req, false
		}
		i++
		for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n') {
			i++
		}
		if i >= len(data) {
			return req, false
		}

		// Identify target field (case-insensitive to match encoding/json).
		// Bail out on "paths" so json.Unmarshal handles slice decoding identically.
		var target *string
		switch len(key) {
		case 3:
			if strings.EqualFold(string(key), "cwd") {
				target = &req.Cwd
			} else if strings.EqualFold(string(key), "dir") {
				target = &req.Dir
			}
		case 4:
			if strings.EqualFold(string(key), "path") {
				target = &req.Path
			}
		case 5:
			if strings.EqualFold(string(key), "paths") {
				return req, false
			}
		case 8:
			if strings.EqualFold(string(key), "repoRoot") {
				target = &req.RepoRoot
			}
		case 9:
			if strings.EqualFold(string(key), "sourceDir") {
				target = &req.SourceDir
			}
		}

		if data[i] == '"' {
			i++
			vStart := i
			for i < len(data) && data[i] != '"' {
				if data[i] == '\\' || data[i] < 0x20 {
					return req, false
				}
				i++
			}
			if i >= len(data) {
				return req, false
			}
			if target != nil {
				*target = string(data[vStart:i])
			}
			i++ // skip '"'
		} else if target != nil {
			// Non-string value (e.g. null or type error) on a path field: let json.Unmarshal handle it.
			return req, false
		} else {
			// Skip simple scalar (number, bool, null) for unrelated fields; bail out on nested objects/arrays.
			switch data[i] {
			case '{', '[':
				return req, false
			case 't':
				if i+4 > len(data) || string(data[i:i+4]) != "true" {
					return req, false
				}
				i += 4
			case 'f':
				if i+5 > len(data) || string(data[i:i+5]) != "false" {
					return req, false
				}
				i += 5
			case 'n':
				if i+4 > len(data) || string(data[i:i+4]) != "null" {
					return req, false
				}
				i += 4
			default:
				start := i
				for i < len(data) {
					c := data[i]
					if (c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E' {
						i++
						continue
					}
					break
				}
				if i == start {
					return req, false
				}
			}
		}

		for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n') {
			i++
		}
		if i >= len(data) {
			return req, false
		}
		if data[i] == ',' {
			i++
			for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n') {
				i++
			}
			continue
		}
		if data[i] == '}' {
			i++
			for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\r' || data[i] == '\n') {
				i++
			}
			return req, i == len(data)
		}
		return req, false
	}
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
		if parsed, fastOK := decodeRequestPaths(sm.Data); fastOK {
			req = parsed
		} else if err := json.Unmarshal(sm.Data, &req); err != nil {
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

type readRootsScratch struct {
	seenRaw  map[string]struct{}
	seenReal map[string]struct{}
	roots    []string
}

var readRootsScratchPool = sync.Pool{
	New: func() any {
		return &readRootsScratch{
			seenRaw:  make(map[string]struct{}, 64),
			seenReal: make(map[string]struct{}, 64),
			roots:    make([]string, 0, 64),
		}
	},
}

// checkReadableInWorkspaces is the zero-SQLite fast path when dir matches an active registered workspace root
// and every rel is either empty or a plain single-component non-symlink entry inside it.
func (d *Daemon) checkReadableInWorkspaces(dir string, rels []string, workspaces []protocol.Workspace) bool {
	exactRoot := false
	for i := range workspaces {
		if workspaces[i].Cwd == dir || workspaces[i].OriginalWorkDir == dir {
			exactRoot = true
			break
		}
	}
	if !exactRoot {
		return false
	}
	realDir, ok := d.resolveRootRealPath(dir)
	if !ok {
		return false
	}
	for _, rel := range rels {
		if rel == "" {
			continue
		}
		if strings.ContainsAny(rel, `/\`) || rel == "." || rel == ".." {
			return false
		}
		candidate := realDir + string(filepath.Separator) + rel
		info, lerr := os.Lstat(candidate)
		if lerr != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

// checkReadableInActiveDir is the zero-clone fast path when dir exactly matches an active registered
// workspace directory and every rel is either empty or a plain single-component non-symlink entry inside it.
func (d *Daemon) checkReadableInActiveDir(dir string, rels []string) (bool, error) {
	exact, err := d.store.IsActiveWorkspaceDir(dir)
	if err != nil || !exact {
		return false, err
	}
	realDir, ok := d.resolveRootRealPath(dir)
	if !ok {
		return false, nil
	}
	for _, rel := range rels {
		if rel == "" {
			continue
		}
		if strings.ContainsAny(rel, `/\`) || rel == "." || rel == ".." {
			return false, nil
		}
		candidate := realDir + string(filepath.Separator) + rel
		info, lerr := os.Lstat(candidate)
		if lerr != nil || info.Mode()&os.ModeSymlink != 0 {
			return false, nil
		}
	}
	return true, nil
}

// checkReadable requires dir, and each of rels inside it, to lie in a registered workspace or project, or in another checkout of the same repository, once symbolic links are resolved.
func (d *Daemon) checkReadable(ctx context.Context, dir string, rels ...string) error {
	if !plainAbsPath(dir) {
		return errReadOutside
	}
	if ok, err := d.checkReadableInActiveDir(dir, rels); err != nil {
		return err
	} else if ok {
		return nil
	}
	workspaces, err := d.store.ListWorkspaces(false)
	if err != nil {
		return err
	}
	if d.checkReadableInWorkspaces(dir, rels, workspaces) {
		return nil
	}
	sc := readRootsScratchPool.Get().(*readRootsScratch)
	defer func() {
		clear(sc.seenRaw)
		clear(sc.seenReal)
		clear(sc.roots)
		sc.roots = sc.roots[:0]
		if cap(sc.roots) <= 2048 {
			readRootsScratchPool.Put(sc)
		}
	}()
	roots, err := d.fillReadRoots(sc, workspaces)
	if err != nil {
		return err
	}
	var realDir string
	if cachedReal, cachedOK, hit := d.lookupRootRealPath(dir); hit {
		if !cachedOK {
			return errReadOutside
		}
		realDir = cachedReal
	} else {
		realDir, err = realReadPath(dir)
		if err != nil {
			return errReadOutside
		}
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

// fillReadRoots populates sc.roots with registered directories (projects + non-archived workspaces) with links resolved.
func (d *Daemon) fillReadRoots(sc *readRootsScratch, workspaces []protocol.Workspace) ([]string, error) {
	projects, err := d.store.ListProjects()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	seenRaw := sc.seenRaw
	seenReal := sc.seenReal
	roots := sc.roots[:0]
	var misses []string

	d.rootRealMu.RLock()
	collectCached := func(dir string) {
		if !filepath.IsAbs(dir) {
			return
		}
		if _, dup := seenRaw[dir]; dup {
			return
		}
		seenRaw[dir] = struct{}{}
		if entry, found := d.rootRealCache[dir]; found && now.Before(entry.expiresAt) {
			if entry.ok {
				if _, dup := seenReal[entry.real]; !dup {
					seenReal[entry.real] = struct{}{}
					roots = append(roots, entry.real)
				}
			}
			return
		}
		misses = append(misses, dir)
	}
	for i := range projects {
		collectCached(projects[i].Path)
	}
	for i := range workspaces {
		collectCached(workspaces[i].Cwd)
		collectCached(workspaces[i].OriginalWorkDir)
		for _, dir := range workspaces[i].ExtraDirs {
			collectCached(dir)
		}
	}
	d.rootRealMu.RUnlock()

	for _, dir := range misses {
		if real, ok := d.resolveRootRealPath(dir); ok {
			if _, dup := seenReal[real]; !dup {
				seenReal[real] = struct{}{}
				roots = append(roots, real)
			}
		}
	}
	sc.roots = roots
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
