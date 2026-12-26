//go:build !js

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	_ "modernc.org/sqlite"
)

// Store is the daemon's SQLite-backed persistence engine for projects, workspaces,
// workspace labels, managed sessions, append-only session timelines, schedules, and plugins.
type Store struct {
	mu         sync.Mutex
	db         *sql.DB
	readDB     *sql.DB
	cache      *storeCache
	stmts      *preparedStmts
	generation int64
	projSeq    int64
	wsSeq      int64
	sessionSeq int64
	labelSeq   int64
	// profileChanges counts the writes to session_profiles (see ProfileChanges).
	profileChanges atomic.Uint64
	// searchFTS is set when SQLite offers the FTS5 trigram index the session search uses (see search_index.go).
	searchFTS bool
	// toldUnreadable holds the rows already logged as unreadable (see damage.go).
	toldUnreadable sync.Map
}

func (s *Store) roDB() *sql.DB {
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}

// Open opens or initializes the SQLite database in homeDir/kaji.db (or ":memory:").
func Open(homeDir string) (*Store, error) { return open(homeDir, "") }

// open opens and migrates the database, for the program of the given version unless that is empty (see OpenVersion).
func open(homeDir, version string) (*Store, error) {
	s, err := openDatabase(homeDir)
	if err != nil {
		return nil, err
	}
	if err := s.refuseAgentDatabase(homeDir); err != nil {
		_ = s.Close()
		return nil, err
	}
	if version != "" {
		s.copyBeforeUpgrade(homeDir, version)
	}
	if err := s.migrate(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.migrateAccess(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.migrateProviderSubagents(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.migrateParkedSessions(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.migrateBots(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if version != "" {
		if err := s.rememberVersion(version); err != nil {
			_ = s.Close()
			return nil, err
		}
	}
	s.loadSequences()
	if err := s.prepareHotStmts(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// ErrAgentDatabase reports a database from a Kaji that still stored sessions as agents. This version cannot read it and leaves it unchanged.
var ErrAgentDatabase = errors.New("the database is from an earlier Kaji that stored sessions as agents, and this version cannot read it")

func (s *Store) refuseAgentDatabase(homeDir string) error {
	var old bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'agents')`).Scan(&old); err != nil {
		return err
	}
	if old {
		return fmt.Errorf("%w: nothing was changed. Go back to the earlier version, or move %s away to start fresh", ErrAgentDatabase, homeDir)
	}
	return nil
}

// CheckReadable reports ErrAgentDatabase when this version cannot read the database of homeDir. Ask it before a running daemon is stopped for one of this version. A home without a database is fine.
func CheckReadable(homeDir string) error {
	if _, err := os.Stat(filepath.Join(homeDir, "kaji.db")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	s, err := openDatabase(homeDir)
	if err != nil {
		return err
	}
	defer s.Close()
	return s.refuseAgentDatabase(homeDir)
}

// OpenSecrets opens just the sealed records for the offline config CLI, without running unrelated daemon migrations.
func OpenSecrets(homeDir string) (*Store, error) {
	s, err := openDatabase(homeDir)
	if err != nil {
		return nil, err
	}
	if err := s.migrateSecrets(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func openDatabase(homeDir string) (*Store, error) {
	dsn := ":memory:"
	if homeDir != "" && homeDir != ":memory:" {
		dsn = filepath.Join(homeDir, "kaji.db")
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(0)
	db.SetConnMaxLifetime(0)
	if _, err := db.Exec(`PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA foreign_keys=ON; PRAGMA temp_store=MEMORY; PRAGMA cache_size=-65536; PRAGMA mmap_size=268435456;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite pragmas: %w", err)
	}
	readDB := db
	if dsn != ":memory:" {
		absPath, absErr := filepath.Abs(dsn)
		if absErr == nil {
			dsn = absPath
		}
		roPath := filepath.ToSlash(dsn)
		if !strings.HasPrefix(roPath, "/") {
			roPath = "/" + roPath
		}
		roURL := url.URL{
			Scheme:   "file",
			Path:     roPath,
			RawQuery: "_pragma=busy_timeout(5000)&_pragma=query_only(ON)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-32768)&_pragma=mmap_size(268435456)",
		}
		rdb, err := sql.Open("sqlite", roURL.String())
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("open sqlite reader pool: %w", err)
		}
		rdb.SetMaxOpenConns(4)
		rdb.SetMaxIdleConns(4)
		rdb.SetConnMaxIdleTime(0)
		rdb.SetConnMaxLifetime(0)
		readDB = rdb
	}
	s := &Store{
		db:         db,
		readDB:     readDB,
		cache:      newStoreCache(),
		generation: time.Now().UnixNano(),
	}
	if dsn != ":memory:" {
		openStores.Store(s, dsn)
	}
	return s, nil
}

func (s *Store) canUseDirectWriteTx() bool {
	return s.readDB != s.db && s.stmts != nil && s.stmts.beginTx != nil && s.stmts.commitTx != nil && s.stmts.rollbackTx != nil
}

// Close closes the database once the statement or transaction that is using it ends. The database files are closed when it returns, unless that takes more than five seconds.
func (s *Store) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var err error
	if s.stmts != nil {
		s.stmts.closeReadStmts()
	}
	if s.readDB != nil && s.readDB != s.db {
		err = errors.Join(err, s.readDB.Close())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// sql.DB.Close does not wait for a connection that is in use. Taking the only one does.
	conn, _ := s.db.Conn(ctx)
	defer openStores.Delete(s)
	err = errors.Join(err, s.db.Close())
	if conn != nil {
		err = errors.Join(err, conn.Close())
	}
	return err
}

func (s *Store) Generation() int64 { return s.generation }

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS projects (
	id TEXT PRIMARY KEY,
	path TEXT NOT NULL UNIQUE,
	name TEXT NOT NULL,
	data TEXT NOT NULL,
	seq INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS workspaces (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL DEFAULT '',
	cwd TEXT NOT NULL,
	archived INTEGER NOT NULL DEFAULT 0,
	data TEXT NOT NULL,
	seq INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_workspaces_archived_updated ON workspaces(archived, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_workspaces_updated ON workspaces(updated_at DESC);

CREATE TABLE IF NOT EXISTS workspace_labels (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	color TEXT NOT NULL,
	seq INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	workspace_id TEXT NOT NULL DEFAULT '',
	cwd TEXT NOT NULL,
	archived INTEGER NOT NULL DEFAULT 0,
	data TEXT NOT NULL,
	seq INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_ws_archived_updated ON sessions(workspace_id, archived, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_archived_updated ON sessions(archived, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_updated ON sessions(updated_at DESC);

CREATE TABLE IF NOT EXISTS timeline_rows (
	session_id TEXT NOT NULL,
	epoch INTEGER NOT NULL,
	seq INTEGER NOT NULL,
	retired INTEGER NOT NULL DEFAULT 0,
	ts INTEGER NOT NULL,
	item_json TEXT NOT NULL,
	item_type TEXT NOT NULL DEFAULT '',
	turn_id TEXT NOT NULL DEFAULT '',
	item_id TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (session_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_timeline_session_active ON timeline_rows(session_id, retired, seq);

CREATE TABLE IF NOT EXISTS schedules (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS schedule_runs (
	id TEXT PRIMARY KEY,
	schedule_id TEXT NOT NULL,
	data TEXT NOT NULL,
	started_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_schedule_runs_sched ON schedule_runs(schedule_id, started_at DESC);

CREATE TABLE IF NOT EXISTS plugins (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS plugin_settings (
	plugin_id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS session_profiles (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS workflows (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS workflow_runs (
	id TEXT PRIMARY KEY,
	workflow_id TEXT NOT NULL,
	data TEXT NOT NULL,
	started_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_wf ON workflow_runs(workflow_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_started ON workflow_runs(started_at DESC);

CREATE TABLE IF NOT EXISTS connected_hosts (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS push_devices (
	token TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	registered_at INTEGER NOT NULL
);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	if err := s.migrateReceipts(); err != nil {
		return err
	}
	if err := s.migrateScheduleHooks(); err != nil {
		return err
	}
	if err := s.migrateWebhooks(); err != nil {
		return err
	}
	if err := s.migrateArena(); err != nil {
		return err
	}
	if err := s.migrateSearchIndex(); err != nil {
		return err
	}
	if err := s.migrateTimelineColumns(); err != nil {
		return err
	}
	if err := s.migrateSessionPRRefs(); err != nil {
		return err
	}
	if err := s.migrateReviewNotes(); err != nil {
		return err
	}
	if err := s.migrateSavedPrompts(); err != nil {
		return err
	}
	if err := s.migrateSecrets(); err != nil {
		return err
	}
	if err := s.migrateSettledRules(); err != nil {
		return err
	}
	if err := s.migrateRules(); err != nil {
		return err
	}
	if err := s.migrateMcpServers(); err != nil {
		return err
	}
	if err := s.migrateReviewRuns(); err != nil {
		return err
	}
	if err := s.migrateRestacks(); err != nil {
		return err
	}
	if err := s.migrateUsageRecords(); err != nil {
		return err
	}
	if err := s.migrateBoards(); err != nil {
		return err
	}
	if err := s.migrateWorkspaceCleanup(); err != nil {
		return err
	}
	if err := s.migrateOrchestration(); err != nil {
		return err
	}
	if err := s.migrateSessionLocks(); err != nil {
		return err
	}
	if err := s.migrateSessionMoves(); err != nil {
		return err
	}
	if err := s.migrateTitleSources(); err != nil {
		return err
	}
	if err := s.migrateRestartHold(); err != nil {
		return err
	}
	if err := s.migrateControlTasks(); err != nil {
		return err
	}
	if err := s.migrateMirrors(); err != nil {
		return err
	}
	if err := s.migrateCloudNodes(); err != nil {
		return err
	}
	if err := s.migrateTaskRecords(); err != nil {
		return err
	}
	return s.migrateFleetMembers()
}

func (s *Store) migrateTimelineColumns() error {
	rows, err := s.db.Query(`PRAGMA table_info(timeline_rows)`)
	if err != nil {
		return err
	}
	cols := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		cols[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	added := false
	for _, col := range []string{"item_type", "turn_id", "item_id"} {
		if !cols[col] {
			if _, err := s.db.Exec(`ALTER TABLE timeline_rows ADD COLUMN ` + col + ` TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
			added = true
		}
	}
	const metaKey = "timeline_cols_backfilled"
	if added {
		_, _ = s.db.Exec(`DELETE FROM store_meta WHERE key = ?`, metaKey)
	}
	var done string
	_ = s.db.QueryRow(`SELECT value FROM store_meta WHERE key = ?`, metaKey).Scan(&done)
	if done != "1" {
		if _, err := s.db.Exec(`
			UPDATE timeline_rows
			SET item_type = COALESCE(json_extract(item_json, '$.type'), ''),
			    turn_id = COALESCE(json_extract(item_json, '$.turnId'), ''),
			    item_id = COALESCE(json_extract(item_json, '$.id'), '')
			WHERE item_type = '' AND json_valid(item_json)
		`); err != nil {
			return err
		}
		if _, err := s.db.Exec(`INSERT INTO store_meta(key, value) VALUES (?, '1') ON CONFLICT(key) DO UPDATE SET value = '1'`, metaKey); err != nil {
			return err
		}
	}
	_, err = s.db.Exec(`
CREATE INDEX IF NOT EXISTS idx_timeline_user_msg ON timeline_rows(session_id, retired, seq) WHERE item_type = 'user_message';
CREATE INDEX IF NOT EXISTS idx_timeline_first_user ON timeline_rows(session_id, seq) WHERE item_type = 'user_message';
CREATE INDEX IF NOT EXISTS idx_timeline_turn ON timeline_rows(session_id, turn_id, seq, retired) WHERE turn_id != '';
CREATE INDEX IF NOT EXISTS idx_timeline_item_id ON timeline_rows(session_id, item_id, retired, seq DESC) WHERE item_id != '';
`)
	return err
}

func (s *Store) loadSequences() {
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM projects`).Scan(&s.projSeq)
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM workspaces`).Scan(&s.wsSeq)
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM sessions`).Scan(&s.sessionSeq)
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM workspace_labels`).Scan(&s.labelSeq)
}

// --- Projects ---

func (s *Store) SaveProject(p protocol.Project) (protocol.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveProject(p)
}

// UpdateProject is UpdateWorkspace for a project.
func (s *Store) UpdateProject(id string, change func(*protocol.Project) bool) (protocol.Project, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok, err := s.GetProject(id)
	if err != nil || !ok || !change(&p) {
		return p, false, err
	}
	saved, err := s.saveProject(p)
	return saved, err == nil, err
}

func (s *Store) saveProject(p protocol.Project) (protocol.Project, error) {
	now := time.Now().UTC()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	s.projSeq++
	p.Sequence = s.projSeq
	pb, b, err := encodePooledJSON(&p)
	if err != nil {
		return p, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertProject != nil {
		_, err = s.stmts.upsertProject.Exec(p.ID, p.Path, p.Name, bytesToString(b), p.Sequence, now.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO projects(id, path, name, data, seq, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET path=excluded.path, name=excluded.name, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at
		`, p.ID, p.Path, p.Name, bytesToString(b), p.Sequence, now.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.setProject(p.ID, p.Path, p.Name, b)
	}
	return p, err
}

func (s *Store) GetProject(id string) (protocol.Project, bool, error) {
	if s.cache != nil {
		if raw, ok := s.cache.getProject(id); ok {
			var p protocol.Project
			return p, true, json.Unmarshal(raw, &p)
		}
	}
	var raw []byte
	var err error
	if s.stmts != nil && s.stmts.getProject != nil {
		err = s.stmts.getProject.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM projects WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Project{}, false, nil
	}
	if err != nil {
		return protocol.Project{}, false, err
	}
	var p protocol.Project
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, true, err
	}
	if s.cache != nil {
		s.cache.setProject(p.ID, p.Path, p.Name, raw)
	}
	return p, true, nil
}

func (s *Store) FindProjectByPath(path string) (protocol.Project, bool, error) {
	if s.cache != nil {
		if raw, ok := s.cache.getProjectByPath(path); ok {
			var p protocol.Project
			return p, true, json.Unmarshal(raw, &p)
		}
	}
	var raw []byte
	var err error
	if s.stmts != nil && s.stmts.findProjectByPath != nil {
		err = s.stmts.findProjectByPath.QueryRow(path).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM projects WHERE path = ?`, path).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Project{}, false, nil
	}
	if err != nil {
		return protocol.Project{}, false, err
	}
	var p protocol.Project
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, true, err
	}
	if s.cache != nil {
		s.cache.setProject(p.ID, p.Path, p.Name, raw)
	}
	return p, true, nil
}

// ListProjects lists the projects, without those whose record cannot be read.
func (s *Store) ListProjects() ([]protocol.Project, error) {
	list, _, err := s.ScanProjects()
	return list, err
}

// ScanProjects is ListProjects that also returns the projects it leaves out.
func (s *Store) ScanProjects() ([]protocol.Project, []UnreadableRow, error) {
	rows, err := s.roDB().Query(`SELECT id, '', path, data FROM projects ORDER BY name ASC`)
	if err != nil {
		return nil, nil, err
	}
	return scanRecords[protocol.Project](s, "projects", rows)
}

func (s *Store) DeleteProject(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM projects WHERE id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM secrets WHERE scope = 'project' AND scope_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM settled_rules WHERE scope_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM rules WHERE project_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM mcp_servers WHERE scope = 'project' AND scope_id = ?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteProject(id)
	}
	return nil
}

// --- Workspaces ---

func (s *Store) SaveWorkspace(w protocol.Workspace) (protocol.Workspace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveWorkspace(w)
}

// UpdateWorkspace conditionally updates the latest saved workspace and reports whether it did, so two changes made at the same time both last. The callback runs under the store lock and must not call the store.
func (s *Store) UpdateWorkspace(id string, change func(*protocol.Workspace) bool) (protocol.Workspace, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok, err := s.getWorkspace(id, s.db)
	if err != nil || !ok || !change(&w) {
		return w, false, err
	}
	saved, err := s.saveWorkspace(w)
	return saved, err == nil, err
}

func (s *Store) saveWorkspace(w protocol.Workspace) (protocol.Workspace, error) {
	now := time.Now().UTC()
	if w.CreatedAt.IsZero() {
		w.CreatedAt = now
	}
	w.UpdatedAt = now
	s.wsSeq++
	w.Sequence = s.wsSeq
	bp := getTimelineJSONBuf()
	b, err := marshalWorkspaceBuf((*bp)[:0], &w)
	if err != nil {
		putTimelineJSONBuf(bp)
		return w, err
	}
	*bp = b
	defer putTimelineJSONBuf(bp)
	arch := 0
	if w.Archived {
		arch = 1
	}
	if s.stmts != nil && s.stmts.upsertWorkspace != nil {
		_, err = s.stmts.upsertWorkspace.Exec(w.ID, w.ProjectID, w.Cwd, arch, bytesToString(b), w.Sequence, now.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO workspaces(id, project_id, cwd, archived, data, seq, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, cwd=excluded.cwd, archived=excluded.archived, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at
		`, w.ID, w.ProjectID, w.Cwd, arch, bytesToString(b), w.Sequence, now.UnixNano())
	}
	if err != nil {
		return w, err
	}
	metaChanged := true
	if s.cache != nil {
		metaChanged = s.cache.setWorkspace(w)
	}
	if !metaChanged {
		return w, nil
	}
	return w, s.writeSessionSearchTitlesForWorkspace(w.ID, w.Title, w.Branch)
}

func (s *Store) GetWorkspace(id string) (protocol.Workspace, bool, error) {
	return s.getWorkspace(id, s.roDB())
}

func (s *Store) getWorkspace(id string, db *sql.DB) (protocol.Workspace, bool, error) {
	if s.cache != nil {
		if w, ok := s.cache.getWorkspaceParsed(id); ok {
			return w, true, nil
		}
	}
	var raw string
	var err error
	if db == s.roDB() && s.stmts != nil && s.stmts.getWorkspace != nil {
		err = s.stmts.getWorkspace.QueryRow(id).Scan(&raw)
	} else {
		err = db.QueryRow(`SELECT data FROM workspaces WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Workspace{}, false, nil
	}
	if err != nil {
		return protocol.Workspace{}, false, err
	}
	var w protocol.Workspace
	if err := unmarshalWorkspaceFast(raw, &w); err != nil {
		return w, true, err
	}
	if s.cache != nil {
		s.cache.cacheWorkspaceRead(w)
	}
	return w, true, nil
}

// IsActiveWorkspaceDir reports whether dir exactly matches any active (non-archived) workspace's
// Cwd or OriginalWorkDir without cloning workspace records.
func (s *Store) IsActiveWorkspaceDir(dir string) (bool, error) {
	if dir == "" {
		return false, nil
	}
	if s.cache != nil {
		if matched, valid := s.cache.isActiveWorkspaceDir(dir); valid {
			return matched, nil
		}
	}
	list, err := s.ListWorkspaces(false)
	if err != nil {
		return false, err
	}
	for i := range list {
		if list[i].Cwd == dir || list[i].OriginalWorkDir == dir {
			return true, nil
		}
	}
	return false, nil
}

// ExactActiveWorkspaceBaseBranch returns the trimmed BaseBranch for an active workspace whose
// stored Cwd exactly equals cwd, in O(1) without cloning workspace records when cached.
func (s *Store) ExactActiveWorkspaceBaseBranch(cwd string) (string, bool, error) {
	if cwd == "" {
		return "", false, nil
	}
	if s.cache != nil {
		if base, found, valid := s.cache.exactActiveWorkspaceBase(cwd); valid {
			return base, found, nil
		}
	}
	list, err := s.ListWorkspaces(false)
	if err != nil {
		return "", false, err
	}
	for i := range list {
		if list[i].Cwd == cwd {
			if base := strings.TrimSpace(list[i].BaseBranch); base != "" {
				return base, true, nil
			}
		}
	}
	return "", false, nil
}

// VisitActiveWorkspaceBases invokes fn with (cwd, trimmedBaseBranch) for each active workspace
// that has a non-empty BaseBranch, without cloning workspace records when cached.
func (s *Store) VisitActiveWorkspaceBases(fn func(cwd, baseBranch string) bool) error {
	if s.cache != nil {
		if valid := s.cache.visitActiveWorkspaceBases(fn); valid {
			return nil
		}
	}
	list, err := s.ListWorkspaces(false)
	if err != nil {
		return err
	}
	for i := range list {
		base := strings.TrimSpace(list[i].BaseBranch)
		if base == "" || list[i].Cwd == "" {
			continue
		}
		if !fn(list[i].Cwd, base) {
			break
		}
	}
	return nil
}

// ListWorkspaces lists the workspaces, without those whose record cannot be read.
func (s *Store) ListWorkspaces(includeArchived bool) ([]protocol.Workspace, error) {
	list, _, err := s.ScanWorkspaces(includeArchived)
	return list, err
}

// ScanWorkspaces is ListWorkspaces that also returns the workspaces it leaves out.
func (s *Store) ScanWorkspaces(includeArchived bool) ([]protocol.Workspace, []UnreadableRow, error) {
	var gen uint64
	if s.cache != nil {
		if list, unreadable, hit, g := s.cache.getWorkspaceList(includeArchived); hit {
			return list, unreadable, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil {
		if includeArchived && s.stmts.listWorkspacesAll != nil {
			rows, err = s.stmts.listWorkspacesAll.Query()
		} else if !includeArchived && s.stmts.listWorkspacesActive != nil {
			rows, err = s.stmts.listWorkspacesActive.Query()
		}
	}
	if rows == nil && err == nil {
		query := `SELECT rowid, data FROM workspaces`
		if !includeArchived {
			query += ` WHERE archived = 0`
		}
		query += ` ORDER BY updated_at DESC`
		rows, err = s.roDB().Query(query)
	}
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var list []protocol.Workspace
	var unreadable []UnreadableRow
	var badRowIDs []int64
	var badErrs []error
	var rowid int64
	var raw string
	scanArgs := []any{&rowid, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, nil, err
		}
		if list == nil {
			list = make([]protocol.Workspace, 0, 48)
		}
		list = append(list, protocol.Workspace{})
		if err := unmarshalWorkspaceFast(raw, &list[len(list)-1]); err != nil {
			list = list[:len(list)-1]
			badRowIDs = append(badRowIDs, rowid)
			badErrs = append(badErrs, err)
			continue
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for i, id := range badRowIDs {
		var row UnreadableRow
		// Whoever asks may be about to delete a folder that this row uses, so the row is not left out without a word.
		if err := s.roDB().QueryRow(`SELECT id, project_id, cwd FROM workspaces WHERE rowid = ?`, id).Scan(&row.ID, &row.ParentID, &row.Cwd); errors.Is(err, sql.ErrNoRows) {
			continue // deleted in the meantime
		} else if err != nil {
			return nil, nil, errors.Join(badErrs[i], err)
		}
		s.tellUnreadable("workspaces", row.ID, badErrs[i])
		unreadable = append(unreadable, row)
	}
	if s.cache != nil {
		s.cache.setWorkspaceList(includeArchived, gen, list, unreadable)
	}
	return list, unreadable, nil
}

func (s *Store) DeleteWorkspace(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM workspaces WHERE id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM review_notes WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM review_runs WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM restacks WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM secrets WHERE scope = 'workspace' AND scope_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM settled_rules WHERE scope_id = ?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteWorkspace(id)
	}
	return nil
}

// --- Workspace Labels ---

func (s *Store) SaveLabel(l protocol.WorkspaceLabel) (protocol.WorkspaceLabel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.labelSeq++
	l.Sequence = s.labelSeq
	_, err := s.db.Exec(`
		INSERT INTO workspace_labels(id, name, color, seq)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, color=excluded.color, seq=excluded.seq
	`, l.ID, l.Name, l.Color, l.Sequence)
	return l, err
}

func (s *Store) ListLabels() ([]protocol.WorkspaceLabel, error) {
	rows, err := s.roDB().Query(`SELECT id, name, color, seq FROM workspace_labels ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.WorkspaceLabel
	for rows.Next() {
		var l protocol.WorkspaceLabel
		if err := rows.Scan(&l.ID, &l.Name, &l.Color, &l.Sequence); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) DeleteLabel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM workspace_labels WHERE id = ?`, id); err != nil {
		return err
	}
	// Strip label from matching workspaces in the same atomic transaction.
	rows, err := tx.Query(`SELECT id, data FROM workspaces WHERE instr(data, ?) > 0`, id)
	if err != nil {
		return err
	}
	type pair struct {
		id  string
		raw []byte
	}
	var toUpdate []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.raw); err != nil {
			rows.Close()
			return err
		}
		toUpdate = append(toUpdate, p)
	}
	rows.Close()
	type updatedWS struct {
		w   protocol.Workspace
		raw []byte
	}
	var changedWS []updatedWS
	for _, item := range toUpdate {
		var w protocol.Workspace
		if err := json.Unmarshal(item.raw, &w); err != nil {
			continue
		}
		changed := false
		filtered := w.LabelIDs[:0]
		for _, lid := range w.LabelIDs {
			if lid == id {
				changed = true
				continue
			}
			filtered = append(filtered, lid)
		}
		if changed {
			w.LabelIDs = filtered
			s.wsSeq++
			w.Sequence = s.wsSeq
			b, _ := json.Marshal(w)
			if _, err := tx.Exec(`UPDATE workspaces SET data = ?, seq = ? WHERE id = ?`, string(b), w.Sequence, w.ID); err != nil {
				return err
			}
			changedWS = append(changedWS, updatedWS{w: w, raw: b})
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		for _, u := range changedWS {
			s.cache.setWorkspace(u.w)
		}
	}
	return nil
}

// --- Sessions ---

// sessionFinish is the Finish of a session that is saved at now. Every change of a session is saved here, so this is where it is found to be done; a later save, as of a new title or by the next daemon, keeps the time. Leaving the archive starts the time anew.
func sessionFinish(a *protocol.SessionSnapshot, now time.Time) *protocol.SessionFinish {
	f := a.Finish
	switch state := protocol.SessionHookState(*a); {
	case state == protocol.HookStateArchived:
		if f != nil && f.AutoArchived {
			return f
		}
		return nil
	case !protocol.SessionStateFinished(state):
		return nil
	case f == nil || f.AutoArchived:
		return &protocol.SessionFinish{At: now}
	}
	return f
}

func (s *Store) SaveSession(a protocol.SessionSnapshot) (protocol.SessionSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	a.UpdatedAt = now
	return s.saveSessionLocked(a, now)
}

// SaveFinishedSession saves what the daemon itself did with a finished session: that it archived it, or why it keeps it. Nobody used the session, so its UpdatedAt stays.
func (s *Store) SaveFinishedSession(a protocol.SessionSnapshot) (protocol.SessionSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveSessionLocked(a, time.Now().UTC())
}

func (s *Store) saveSessionLocked(a protocol.SessionSnapshot, now time.Time) (protocol.SessionSnapshot, error) {
	if a.CreatedAt.IsZero() {
		a.CreatedAt = now
	}
	a.Finish = sessionFinish(&a, now)
	s.sessionSeq++
	a.Sequence = s.sessionSeq
	bp := getTimelineJSONBuf()
	b, err := marshalSessionSnapshotBuf((*bp)[:0], &a)
	if err != nil {
		putTimelineJSONBuf(bp)
		return a, err
	}
	*bp = b
	defer putTimelineJSONBuf(bp)
	arch := 0
	if a.Archived {
		arch = 1
	}
	if s.stmts != nil && s.stmts.upsertAgent != nil {
		_, err = s.stmts.upsertAgent.Exec(a.ID, a.WorkspaceID, a.Cwd, arch, bytesToString(b), a.Sequence, a.UpdatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO sessions(id, workspace_id, cwd, archived, data, seq, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, cwd=excluded.cwd, archived=excluded.archived, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at
		`, a.ID, a.WorkspaceID, a.Cwd, arch, bytesToString(b), a.Sequence, a.UpdatedAt.UnixNano())
	}
	if err != nil {
		return a, err
	}
	if s.cache != nil {
		s.cache.setAgent(a, b, true)
	}
	return a, s.writeSearchTitleCached(a.ID, a.Title, a.WorkspaceID, a.Cwd, a.CreatedAt)
}

func (s *Store) GetSession(id string) (protocol.SessionSnapshot, bool, error) {
	if s.cache != nil {
		if entry, ok := s.cache.getAgent(id); ok {
			if entry.hasRaw {
				var a protocol.SessionSnapshot
				return a, true, json.Unmarshal(entry.raw, &a)
			}
			return entry.snap, true, nil
		}
	}
	var raw string
	var err error
	if s.stmts != nil && s.stmts.getAgent != nil {
		err = s.stmts.getAgent.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM sessions WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.SessionSnapshot{}, false, nil
	}
	if err != nil {
		return protocol.SessionSnapshot{}, false, err
	}
	var a protocol.SessionSnapshot
	if err := unmarshalSessionSnapshotFast(raw, &a); err != nil {
		return a, true, err
	}
	if s.cache != nil {
		s.cache.setAgent(a, stringBytes(raw), false)
	}
	return a, true, nil
}

// ReadStoppedSessions lists an existing daemon's snapshots without initializing or migrating its database. It fails when one cannot be read, as the caller needs to know that every session is idle. The caller holds the instance lock.
func ReadStoppedSessions(homeDir string) ([]protocol.SessionSnapshot, error) {
	path, err := filepath.Abs(filepath.Join(homeDir, "kaji.db"))
	if err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	sessions, unreadable, err := (&Store{db: db}).ScanSessions("", true)
	if err == nil && len(unreadable) > 0 {
		err = fmt.Errorf("the record of session %s cannot be read", unreadable[0].ID)
	}
	return sessions, err
}

// ListSessions lists the sessions, without those whose record cannot be read.
func (s *Store) ListSessions(workspaceID string, includeArchived bool) ([]protocol.SessionSnapshot, error) {
	list, _, err := s.ScanSessions(workspaceID, includeArchived)
	return list, err
}

// ScanSessions is ListSessions that also returns the sessions it leaves out.
func (s *Store) ScanSessions(workspaceID string, includeArchived bool) ([]protocol.SessionSnapshot, []UnreadableRow, error) {
	var gen uint64
	if s.cache != nil {
		if out, rawByIdx, unreadable, hit, g := s.cache.getAgentList(workspaceID, includeArchived); hit {
			if rawByIdx != nil {
				for i, raw := range rawByIdx {
					if raw != nil {
						if err := json.Unmarshal(raw, &out[i]); err != nil {
							return nil, nil, err
						}
					}
				}
			}
			return out, unreadable, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil {
		switch {
		case workspaceID != "" && !includeArchived && s.stmts.listAgentsByWSActive != nil:
			rows, err = s.stmts.listAgentsByWSActive.Query(workspaceID)
		case workspaceID != "" && includeArchived && s.stmts.listAgentsByWSAll != nil:
			rows, err = s.stmts.listAgentsByWSAll.Query(workspaceID)
		case workspaceID == "" && !includeArchived && s.stmts.listAgentsActive != nil:
			rows, err = s.stmts.listAgentsActive.Query()
		case workspaceID == "" && includeArchived && s.stmts.listAgentsAll != nil:
			rows, err = s.stmts.listAgentsAll.Query()
		}
	}
	if rows == nil && err == nil {
		var where []string
		var args []any
		if workspaceID != "" {
			where = append(where, "workspace_id = ?")
			args = append(args, workspaceID)
		}
		if !includeArchived {
			where = append(where, "archived = 0")
		}
		q := `SELECT rowid, data FROM sessions`
		if len(where) > 0 {
			q += ` WHERE ` + strings.Join(where, " AND ")
		}
		q += ` ORDER BY updated_at DESC`
		rows, err = s.roDB().Query(q, args...)
	}
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []protocol.SessionSnapshot
	var unreadable []UnreadableRow
	var entries []cachedAgent
	var badRowIDs []int64
	var badErrs []error
	var rowid int64
	var raw string
	scanArgs := []any{&rowid, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, nil, err
		}
		if out == nil {
			out = make([]protocol.SessionSnapshot, 0, 8)
		}
		out = append(out, protocol.SessionSnapshot{})
		if err := unmarshalSessionSnapshotFast(raw, &out[len(out)-1]); err != nil {
			out = out[:len(out)-1]
			badRowIDs = append(badRowIDs, rowid)
			badErrs = append(badErrs, err)
			continue
		}
		if s.cache != nil {
			if entries == nil {
				entries = make([]cachedAgent, 0, 8)
			}
			entries = append(entries, makeCachedAgent(out[len(out)-1], stringBytes(raw)))
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for i, id := range badRowIDs {
		var row UnreadableRow
		// Whoever asks may be about to delete a folder that this row uses, so the row is not left out without a word.
		if err := s.roDB().QueryRow(`SELECT id, workspace_id, cwd FROM sessions WHERE rowid = ?`, id).Scan(&row.ID, &row.ParentID, &row.Cwd); errors.Is(err, sql.ErrNoRows) {
			continue // deleted in the meantime
		} else if err != nil {
			return nil, nil, errors.Join(badErrs[i], err)
		}
		s.tellUnreadable("sessions", row.ID, badErrs[i])
		unreadable = append(unreadable, row)
	}
	if s.cache != nil {
		s.cache.setAgentList(workspaceID, includeArchived, gen, entries, unreadable)
	}
	return out, unreadable, nil
}

func (s *Store) DeleteSession(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM timeline_rows WHERE session_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM session_parked_sessions WHERE session_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM session_search_text WHERE session_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM session_files WHERE session_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM settled_rules WHERE scope_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE id = ?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteAgent(id)
	}
	return nil
}

// --- Append-only Timeline ---

func (s *Store) timelineMaxSeqFor(sessionID string) int64 {
	if s.cache != nil {
		if maxSeq, ok := s.cache.getTimelineMaxSeq(sessionID); ok {
			return maxSeq
		}
	}
	var maxSeq int64
	if s.stmts != nil && s.stmts.timelineMaxSeq != nil {
		_ = s.stmts.timelineMaxSeq.QueryRow(sessionID).Scan(&maxSeq)
	} else {
		_ = s.roDB().QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`, sessionID).Scan(&maxSeq)
	}
	if s.cache != nil {
		s.cache.setTimelineMaxSeq(sessionID, maxSeq)
	}
	return maxSeq
}

// AppendTimelineRow allocates the next monotonic sequence for sessionID and inserts the row, indexing it for search in the same transaction.
func (s *Store) AppendTimelineRow(sessionID string, epoch int, item protocol.TimelineItem) (protocol.TimelineRow, error) {
	item = protocol.BoundTimelineItem(item)
	bp := getTimelineJSONBuf()
	b, err := marshalTimelineItemBuf((*bp)[:0], &item)
	if err != nil {
		putTimelineJSONBuf(bp)
		return protocol.TimelineRow{SessionID: sessionID, Epoch: epoch, Item: item}, err
	}
	*bp = b
	defer putTimelineJSONBuf(bp)
	jsonStr := bytesToString(b)

	kind, rawText := searchEntry(item)
	var normText string
	if kind != "" {
		normText = protocol.NormalizeSearchText(rawText)
	}
	needsFile := isToolFileCandidate(item)

	s.mu.Lock()
	defer s.mu.Unlock()
	var maxSeq int64
	if s.cache != nil {
		if cached, ok := s.cache.getTimelineMaxSeq(sessionID); ok {
			maxSeq = cached
		} else {
			_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`, sessionID).Scan(&maxSeq)
		}
	} else {
		_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`, sessionID).Scan(&maxSeq)
	}
	seq := maxSeq + 1
	now := time.Now().UTC()
	tsNano := now.UnixNano()
	row := protocol.TimelineRow{
		SessionID: sessionID,
		Epoch:     epoch,
		Sequence:  seq,
		Timestamp: now,
		Item:      item,
	}

	// Fast path: non-indexed rows (e.g. streaming messages, reasoning, system markers)
	// need only a single prepared INSERT with no explicit transaction or index deletes.
	if normText == "" && !needsFile {
		if s.stmts != nil && s.stmts.insertTimeline != nil {
			_, err = s.stmts.insertTimeline.Exec(sessionID, epoch, seq, tsNano, jsonStr, string(item.Type), item.TurnID, item.ID)
		} else {
			_, err = s.db.Exec(`
				INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id)
				VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?)
			`, sessionID, epoch, seq, tsNano, jsonStr, string(item.Type), item.TurnID, item.ID)
		}
		if err != nil {
			return row, err
		}
		if s.cache != nil {
			s.cache.setTimelineMaxSeq(sessionID, seq)
			s.cache.setTimelineHeadSeq(sessionID, seq)
			s.cache.setTimelineRowMeta(sessionID, seq, timelineRowMeta{
				ts:       tsNano,
				itemType: string(item.Type),
				turnID:   item.TurnID,
				itemID:   item.ID,
			})
			s.cache.invalidateTimeline(sessionID)
		}
		return row, nil
	}

	var fileInserted bool
	if s.canUseDirectWriteTx() && s.stmts.insertTimeline != nil {
		if _, err = s.stmts.beginTx.Exec(); err != nil {
			return row, err
		}
		committed := false
		defer func() {
			if !committed {
				_, _ = s.stmts.rollbackTx.Exec()
			}
		}()
		if _, err = s.stmts.insertTimeline.Exec(sessionID, epoch, seq, tsNano, jsonStr, string(item.Type), item.TurnID, item.ID); err != nil {
			return row, err
		}
		fileInserted, err = s.indexNewTimelineRowDirect(sessionID, seq, now, item, kind, normText, needsFile)
		if err != nil {
			return row, err
		}
		if _, err = s.stmts.commitTx.Exec(); err != nil {
			return row, err
		}
		committed = true
	} else {
		tx, err := s.db.Begin()
		if err != nil {
			return row, err
		}
		defer tx.Rollback()
		if s.stmts != nil && s.stmts.insertTimeline != nil {
			ins := tx.Stmt(s.stmts.insertTimeline)
			_, err = ins.Exec(sessionID, epoch, seq, tsNano, jsonStr, string(item.Type), item.TurnID, item.ID)
			_ = ins.Close()
		} else {
			_, err = tx.Exec(`
				INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id)
				VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?)
			`, sessionID, epoch, seq, tsNano, jsonStr, string(item.Type), item.TurnID, item.ID)
		}
		if err != nil {
			return row, err
		}
		fileInserted, err = s.indexNewTimelineRow(tx, sessionID, seq, now, item, kind, normText, needsFile)
		if err != nil {
			return row, err
		}
		if err := tx.Commit(); err != nil {
			return row, err
		}
	}
	if s.cache != nil {
		s.cache.setTimelineMaxSeq(sessionID, seq)
		s.cache.setTimelineHeadSeq(sessionID, seq)
		var sk string
		if normText != "" {
			sk = kind
		}
		s.cache.setTimelineRowMeta(sessionID, seq, timelineRowMeta{
			ts:          tsNano,
			itemType:    string(item.Type),
			turnID:      item.TurnID,
			itemID:      item.ID,
			searchKind:  sk,
			searchText:  normText,
			hadToolFile: fileInserted,
		})
		s.cache.invalidateTimeline(sessionID)
		if normText != "" {
			s.cache.invalidateSearch()
		}
		if fileInserted {
			s.cache.invalidateSessionFiles()
		}
	}
	return row, nil
}

// AppendTimelineRows allocates monotonic sequences for all items in a single SQLite transaction,
// inserting the timeline rows and updating the search and file indexes with prepared multi-row statements.
func (s *Store) AppendTimelineRows(sessionID string, epoch int, items []protocol.TimelineItem) ([]protocol.TimelineRow, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if len(items) == 1 {
		row, err := s.AppendTimelineRow(sessionID, epoch, items[0])
		if err != nil {
			return nil, err
		}
		return []protocol.TimelineRow{row}, nil
	}

	type preparedItem struct {
		item      protocol.TimelineItem
		jsonOff   int
		jsonEnd   int
		kind      string
		normText  string
		needsFile bool
	}
	prep := make([]preparedItem, len(items))
	bp := getTimelineJSONBuf()
	arena := (*bp)[:0]
	if wantCap := len(items) * 256; cap(arena) < wantCap {
		arena = make([]byte, 0, wantCap)
	}
	defer func() {
		*bp = arena
		putTimelineJSONBuf(bp)
	}()

	searchCount := 0
	hasFile := false
	for i := range items {
		bounded := protocol.BoundTimelineItem(items[i])
		off := len(arena)
		var err error
		arena, err = marshalTimelineItemBuf(arena, &bounded)
		if err != nil {
			return nil, err
		}
		end := len(arena)
		kind, rawText := searchEntry(bounded)
		var normText string
		if kind != "" {
			normText = protocol.NormalizeSearchText(rawText)
			if normText != "" {
				searchCount++
			}
		}
		needsFile := isToolFileCandidate(bounded)
		if needsFile {
			hasFile = true
		}
		prep[i] = preparedItem{
			item:      bounded,
			jsonOff:   off,
			jsonEnd:   end,
			kind:      kind,
			normText:  normText,
			needsFile: needsFile,
		}
	}
	arenaStr := bytesToString(arena)

	s.mu.Lock()
	defer s.mu.Unlock()
	var maxSeq int64
	if s.cache != nil {
		if cached, ok := s.cache.getTimelineMaxSeq(sessionID); ok {
			maxSeq = cached
		} else {
			_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`, sessionID).Scan(&maxSeq)
		}
	} else {
		_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`, sessionID).Scan(&maxSeq)
	}

	var (
		useDirectTx    = s.canUseDirectWriteTx() && s.stmts.insertTimeline != nil
		tx             *sql.Tx
		directCommit   bool
		err            error
		workspaceID    string
		cwd            string
		hasSession     bool
		insRow         *sql.Stmt
		insRowBatch    *sql.Stmt
		insSearch      *sql.Stmt
		insSearchBatch *sql.Stmt
		insFile        *sql.Stmt
		insFileBatch   *sql.Stmt
	)
	const batchN = 64

	if useDirectTx {
		if _, err = s.stmts.beginTx.Exec(); err != nil {
			return nil, err
		}
		defer func() {
			if !directCommit {
				_, _ = s.stmts.rollbackTx.Exec()
			}
		}()
		if hasFile {
			workspaceID, cwd, hasSession, err = s.sessionWorkspaceAndCwd(s.db, sessionID)
			if err != nil {
				return nil, err
			}
		}
		insRow = s.stmts.insertTimeline
		if len(prep) >= batchN {
			insRowBatch = s.stmts.insertTimelineBatch64
		}
		if searchCount > 0 {
			insSearch = s.stmts.insertSearchText
			if searchCount >= batchN {
				insSearchBatch = s.stmts.insertSearchTextBatch64
			}
		}
		if hasFile && hasSession {
			insFile = s.stmts.insertAgentFile
			if len(prep) >= batchN {
				insFileBatch = s.stmts.insertAgentFileBatch64
			}
		}
	} else {
		tx, err = s.db.Begin()
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()

		if hasFile {
			workspaceID, cwd, hasSession, err = s.sessionWorkspaceAndCwd(tx, sessionID)
			if err != nil {
				return nil, err
			}
		}

		if s.stmts != nil && s.stmts.insertTimeline != nil {
			insRow = tx.Stmt(s.stmts.insertTimeline)
		} else {
			insRow, err = tx.Prepare(`INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?)`)
			if err != nil {
				return nil, err
			}
		}
		defer insRow.Close()
		if len(prep) >= batchN && s.stmts != nil && s.stmts.insertTimelineBatch64 != nil {
			insRowBatch = tx.Stmt(s.stmts.insertTimelineBatch64)
			defer insRowBatch.Close()
		}

		if searchCount > 0 {
			if s.stmts != nil && s.stmts.insertSearchText != nil {
				insSearch = tx.Stmt(s.stmts.insertSearchText)
			} else {
				insSearch, err = tx.Prepare(`INSERT INTO session_search_text(session_id, seq, kind, text, ts) VALUES (?, ?, ?, ?, ?)`)
				if err != nil {
					return nil, err
				}
			}
			defer insSearch.Close()
			if searchCount >= batchN && s.stmts != nil && s.stmts.insertSearchTextBatch64 != nil {
				insSearchBatch = tx.Stmt(s.stmts.insertSearchTextBatch64)
				defer insSearchBatch.Close()
			}
		}

		if hasFile && hasSession {
			if s.stmts != nil && s.stmts.insertAgentFile != nil {
				insFile = tx.Stmt(s.stmts.insertAgentFile)
			} else {
				insFile, err = tx.Prepare(`INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)
				if err != nil {
					return nil, err
				}
			}
			defer insFile.Close()
			if len(prep) >= batchN && s.stmts != nil && s.stmts.insertAgentFileBatch64 != nil {
				insFileBatch = tx.Stmt(s.stmts.insertAgentFileBatch64)
				defer insFileBatch.Close()
			}
		}
	}

	now := time.Now().UTC()
	tsNano := now.UnixNano()
	out := make([]protocol.TimelineRow, len(prep))

	// 1. Batch-insert timeline_rows (64 rows per statement when available).
	i := 0
	if insRowBatch != nil {
		var rowArgs [batchN * 8]any
		for ; i+batchN <= len(prep); i += batchN {
			off := 0
			for j := 0; j < batchN; j++ {
				idx := i + j
				p := &prep[idx]
				seq := maxSeq + int64(idx+1)
				rowArgs[off] = sessionID
				rowArgs[off+1] = epoch
				rowArgs[off+2] = seq
				rowArgs[off+3] = tsNano
				rowArgs[off+4] = arenaStr[p.jsonOff:p.jsonEnd]
				rowArgs[off+5] = string(p.item.Type)
				rowArgs[off+6] = p.item.TurnID
				rowArgs[off+7] = p.item.ID
				off += 8
				out[idx] = protocol.TimelineRow{
					SessionID: sessionID,
					Epoch:     epoch,
					Sequence:  seq,
					Timestamp: now,
					Item:      p.item,
				}
			}
			if _, err := insRowBatch.Exec(rowArgs[:]...); err != nil {
				return nil, err
			}
		}
	}
	for ; i < len(prep); i++ {
		p := &prep[i]
		seq := maxSeq + int64(i+1)
		if _, err := insRow.Exec(sessionID, epoch, seq, tsNano, arenaStr[p.jsonOff:p.jsonEnd], string(p.item.Type), p.item.TurnID, p.item.ID); err != nil {
			return nil, err
		}
		out[i] = protocol.TimelineRow{
			SessionID: sessionID,
			Epoch:     epoch,
			Sequence:  seq,
			Timestamp: now,
			Item:      p.item,
		}
	}

	// 2. Batch-insert session_search_text (64 rows per statement when available).
	if searchCount > 0 {
		var sArgs [batchN * 5]any
		sCount := 0
		for idx := range prep {
			p := &prep[idx]
			if p.normText == "" {
				continue
			}
			seq := maxSeq + int64(idx+1)
			if insSearchBatch != nil {
				off := sCount * 5
				sArgs[off] = sessionID
				sArgs[off+1] = seq
				sArgs[off+2] = p.kind
				sArgs[off+3] = p.normText
				sArgs[off+4] = tsNano
				sCount++
				if sCount == batchN {
					if _, err := insSearchBatch.Exec(sArgs[:]...); err != nil {
						return nil, err
					}
					sCount = 0
				}
			} else {
				if _, err := insSearch.Exec(sessionID, seq, p.kind, p.normText, tsNano); err != nil {
					return nil, err
				}
			}
		}
		for k := 0; k < sCount; k++ {
			off := k * 5
			if _, err := insSearch.Exec(sArgs[off], sArgs[off+1], sArgs[off+2], sArgs[off+3], sArgs[off+4]); err != nil {
				return nil, err
			}
		}
	}

	// 3. Batch-insert session_files entries for edit/write tool calls.
	fileInserted := false
	if insFile != nil {
		var fArgs [batchN * 6]any
		fCount := 0
		for idx := range prep {
			p := &prep[idx]
			if !p.needsFile {
				continue
			}
			fp := toolFilePath(p.item, cwd)
			if fp == "" {
				continue
			}
			fileInserted = true
			seq := maxSeq + int64(idx+1)
			if insFileBatch != nil {
				off := fCount * 6
				fArgs[off] = sessionID
				fArgs[off+1] = workspaceID
				fArgs[off+2] = fp
				fArgs[off+3] = seq
				fArgs[off+4] = tsNano
				fArgs[off+5] = protocol.SessionFileSourceTool
				fCount++
				if fCount == batchN {
					if _, err := insFileBatch.Exec(fArgs[:]...); err != nil {
						return nil, err
					}
					fCount = 0
				}
			} else {
				if _, err := insFile.Exec(sessionID, workspaceID, fp, seq, tsNano, protocol.SessionFileSourceTool); err != nil {
					return nil, err
				}
			}
		}
		for k := 0; k < fCount; k++ {
			off := k * 6
			if _, err := insFile.Exec(fArgs[off], fArgs[off+1], fArgs[off+2], fArgs[off+3], fArgs[off+4], fArgs[off+5]); err != nil {
				return nil, err
			}
		}
	}

	if useDirectTx {
		if _, err := s.stmts.commitTx.Exec(); err != nil {
			return nil, err
		}
		directCommit = true
	} else {
		_ = insRow.Close()
		if insRowBatch != nil {
			_ = insRowBatch.Close()
		}
		if insSearch != nil {
			_ = insSearch.Close()
		}
		if insSearchBatch != nil {
			_ = insSearchBatch.Close()
		}
		if insFile != nil {
			_ = insFile.Close()
		}
		if insFileBatch != nil {
			_ = insFileBatch.Close()
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	}
	lastSeq := maxSeq + int64(len(prep))
	if s.cache != nil {
		s.cache.setTimelineMaxSeq(sessionID, lastSeq)
		s.cache.setTimelineHeadSeq(sessionID, lastSeq)
		s.cache.invalidateTimeline(sessionID)
		if searchCount > 0 {
			s.cache.invalidateSearch()
		}
		if fileInserted {
			s.cache.invalidateSessionFiles()
		}
	}
	return out, nil
}

// UpdateTimelineRow updates an in-progress streaming row in place (e.g. tool call completion or streaming text chunk), re-indexing it for search in the same transaction. Chunks of a message still streaming leave the index alone until the message settles.
func (s *Store) UpdateTimelineRow(row protocol.TimelineRow) error {
	item := protocol.BoundTimelineItem(row.Item)
	bp := getTimelineJSONBuf()
	b, err := marshalTimelineItemBuf((*bp)[:0], &item)
	if err != nil {
		putTimelineJSONBuf(bp)
		return err
	}
	*bp = b
	defer putTimelineJSONBuf(bp)
	jsonStr := bytesToString(b)

	// Fast path for streaming chunks: no index update needed, so avoid transaction and meta SELECT.
	if item.Streaming {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.stmts != nil && s.stmts.updateTimelineStreaming != nil {
			_, err = s.stmts.updateTimelineStreaming.Exec(jsonStr, row.SessionID, row.Sequence)
		} else {
			_, err = s.db.Exec(`UPDATE timeline_rows SET item_json = ? WHERE session_id = ? AND seq = ?`, jsonStr, row.SessionID, row.Sequence)
		}
		if err == nil && s.cache != nil {
			s.cache.invalidateTimeline(row.SessionID)
		}
		return err
	}

	var wantKind, wantText string
	if k, raw := searchEntry(item); k != "" {
		if norm := protocol.NormalizeSearchText(raw); norm != "" {
			wantKind, wantText = k, norm
		}
	}
	isToolFile := isToolFileCandidate(item)

	s.mu.Lock()
	defer s.mu.Unlock()

	var (
		hasMeta           bool
		meta              timelineRowMeta
		ts                int64
		retired           bool
		oldType           string
		oldTurnID         string
		oldItemID         string
		hasExistingSearch bool
		curKind           string
		curText           string
	)
	if s.cache != nil {
		meta, hasMeta = s.cache.getTimelineRowMeta(row.SessionID, row.Sequence)
	}
	if hasMeta {
		ts = meta.ts
		retired = meta.retired
		oldType = meta.itemType
		oldTurnID = meta.turnID
		oldItemID = meta.itemID
		curKind = meta.searchKind
		curText = meta.searchText
		hasExistingSearch = curKind != ""
		if retired {
			wantKind, wantText = "", ""
		}
		// Zero-tx fast path: metadata columns, search index, and file index are all unchanged
		// (e.g. Read/Search/Shell tool call completing with output/status update).
		if oldType == string(item.Type) && oldTurnID == item.TurnID && oldItemID == item.ID &&
			curKind == wantKind && curText == wantText && !meta.hadToolFile && (!isToolFile || retired) {
			if s.stmts != nil && s.stmts.updateTimelineStreaming != nil {
				_, err = s.stmts.updateTimelineStreaming.Exec(jsonStr, row.SessionID, row.Sequence)
			} else {
				_, err = s.db.Exec(`UPDATE timeline_rows SET item_json = ? WHERE session_id = ? AND seq = ?`, jsonStr, row.SessionID, row.Sequence)
			}
			if err == nil && s.cache != nil {
				s.cache.invalidateTimeline(row.SessionID)
			}
			return err
		}
	}

	var (
		searchChanged  bool
		hasToolFileNow bool
		fileTouched    bool
	)
	knowNoToolFile := hasMeta && !meta.hadToolFile
	if s.canUseDirectWriteTx() && s.stmts.updateTimelineStreaming != nil {
		if _, err = s.stmts.beginTx.Exec(); err != nil {
			return err
		}
		committed := false
		defer func() {
			if !committed {
				_, _ = s.stmts.rollbackTx.Exec()
			}
		}()
		if !hasMeta {
			var retiredInt int
			var nullKind, nullText sql.NullString
			err = s.stmts.selectTimelineMetaAndSearch.QueryRow(protocol.SearchKindTitle, row.SessionID, row.Sequence).Scan(&ts, &retiredInt, &oldType, &oldTurnID, &oldItemID, &nullKind, &nullText)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil
				}
				return err
			}
			retired = retiredInt != 0
			if nullKind.Valid {
				hasExistingSearch = true
				curKind = nullKind.String
				curText = nullText.String
			}
			if retired {
				wantKind, wantText = "", ""
			}
		}
		if oldType == string(item.Type) && oldTurnID == item.TurnID && oldItemID == item.ID {
			_, err = s.stmts.updateTimelineStreaming.Exec(jsonStr, row.SessionID, row.Sequence)
		} else {
			_, err = s.stmts.updateTimelineFull.Exec(jsonStr, string(item.Type), item.TurnID, item.ID, row.SessionID, row.Sequence)
		}
		if err != nil {
			return err
		}
		searchChanged, hasToolFileNow, fileTouched, err = s.indexUpdatedTimelineRowWithCurDirect(
			row.SessionID, row.Sequence, time.Unix(0, ts).UTC(), retired, item, oldType,
			hasExistingSearch, curKind, curText, wantKind, wantText, knowNoToolFile,
		)
		if err != nil {
			return err
		}
		if _, err = s.stmts.commitTx.Exec(); err != nil {
			return err
		}
		committed = true
	} else {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()

		if !hasMeta {
			var retiredInt int
			var nullKind, nullText sql.NullString
			if s.stmts != nil && s.stmts.selectTimelineMetaAndSearch != nil {
				sel := tx.Stmt(s.stmts.selectTimelineMetaAndSearch)
				err = sel.QueryRow(protocol.SearchKindTitle, row.SessionID, row.Sequence).Scan(&ts, &retiredInt, &oldType, &oldTurnID, &oldItemID, &nullKind, &nullText)
				_ = sel.Close()
			} else {
				err = tx.QueryRow(`
					SELECT t.ts, t.retired, t.item_type, t.turn_id, t.item_id, s.kind, s.text
					FROM timeline_rows t
					LEFT JOIN session_search_text s ON s.session_id = t.session_id AND s.seq = t.seq AND s.kind != ?
					WHERE t.session_id = ? AND t.seq = ?
				`, protocol.SearchKindTitle, row.SessionID, row.Sequence).Scan(&ts, &retiredInt, &oldType, &oldTurnID, &oldItemID, &nullKind, &nullText)
			}
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil
				}
				return err
			}
			retired = retiredInt != 0
			if nullKind.Valid {
				hasExistingSearch = true
				curKind = nullKind.String
				curText = nullText.String
			}
			if retired {
				wantKind, wantText = "", ""
			}
		}

		if oldType == string(item.Type) && oldTurnID == item.TurnID && oldItemID == item.ID {
			if s.stmts != nil && s.stmts.updateTimelineStreaming != nil {
				upd := tx.Stmt(s.stmts.updateTimelineStreaming)
				_, err = upd.Exec(jsonStr, row.SessionID, row.Sequence)
				_ = upd.Close()
			} else {
				_, err = tx.Exec(`UPDATE timeline_rows SET item_json = ? WHERE session_id = ? AND seq = ?`, jsonStr, row.SessionID, row.Sequence)
			}
		} else {
			_, err = tx.Exec(`UPDATE timeline_rows SET item_json = ?, item_type = ?, turn_id = ?, item_id = ? WHERE session_id = ? AND seq = ?`,
				jsonStr, string(item.Type), item.TurnID, item.ID, row.SessionID, row.Sequence)
		}
		if err != nil {
			return err
		}
		searchChanged, hasToolFileNow, fileTouched, err = s.indexUpdatedTimelineRowWithCur(
			tx, row.SessionID, row.Sequence, time.Unix(0, ts).UTC(), retired, item, oldType,
			hasExistingSearch, curKind, curText, wantKind, wantText, knowNoToolFile,
		)
		if err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if s.cache != nil {
		s.cache.setTimelineRowMeta(row.SessionID, row.Sequence, timelineRowMeta{
			ts:          ts,
			retired:     retired,
			itemType:    string(item.Type),
			turnID:      item.TurnID,
			itemID:      item.ID,
			searchKind:  wantKind,
			searchText:  wantText,
			hadToolFile: hasToolFileNow,
		})
		s.cache.invalidateTimeline(row.SessionID)
		if searchChanged || oldType != string(item.Type) {
			s.cache.invalidateSearch()
		}
		if fileTouched {
			s.cache.invalidateSessionFiles()
		}
	}
	return nil
}

// FetchTimeline returns paged timeline rows after afterSeq (default limit 200 per Paseo spec).
func (s *Store) FetchTimeline(sessionID string, afterSeq int64, limit int, includeRetired bool) ([]protocol.TimelineRow, bool, int64, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	var (
		cacheKey timelinePageKey
		cacheGen uint64
	)
	if s.cache != nil {
		cacheKey = timelinePageKey{
			agentID: sessionID,
			cursor:  afterSeq,
			limit:   limit,
			flag:    includeRetired,
		}
		if cached, hasMore, hit, gen := s.cache.getTimelinePage(cacheKey); hit {
			return cached, hasMore, s.timelineMaxSeqFor(sessionID), nil
		} else {
			cacheGen = gen
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil {
		if includeRetired && s.stmts.fetchTimelineAll != nil {
			rows, err = s.stmts.fetchTimelineAll.Query(sessionID, afterSeq, limit+1)
		} else if !includeRetired && s.stmts.fetchTimelineActive != nil {
			rows, err = s.stmts.fetchTimelineActive.Query(sessionID, afterSeq, limit+1)
		}
	}
	if rows == nil && err == nil {
		var query string
		if includeRetired {
			query = `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND seq > ? ORDER BY seq ASC LIMIT ?`
		} else {
			query = `SELECT epoch, seq, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq > ? ORDER BY seq ASC LIMIT ?`
		}
		rows, err = s.roDB().Query(query, sessionID, afterSeq, limit+1)
	}
	if err != nil {
		return nil, false, 0, err
	}
	defer rows.Close()
	out := make([]protocol.TimelineRow, 0, min(limit+1, 256))
	var (
		epoch    int
		seq      int64
		retired  int
		tsNano   int64
		itemJSON string
		slab     detailSlab
	)
	var scanArgs []any
	if includeRetired {
		scanArgs = []any{&epoch, &seq, &retired, &tsNano, &itemJSON}
	} else {
		scanArgs = []any{&epoch, &seq, &tsNano, &itemJSON}
	}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, false, 0, err
		}
		out = append(out, protocol.TimelineRow{
			SessionID: sessionID,
			Epoch:     epoch,
			Sequence:  seq,
			Retired:   includeRetired && retired != 0,
			Timestamp: time.Unix(0, tsNano).UTC(),
		})
		if err := unmarshalTimelineItemFast(itemJSON, &out[len(out)-1].Item, &slab); err != nil {
			return nil, false, 0, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, 0, err
	}
	hasMore := false
	if len(out) > limit {
		hasMore = true
		out = out[:limit]
	}
	if s.cache != nil {
		s.cache.setTimelinePage(cacheKey, cacheGen, out, hasMore)
	}
	lastSeq := s.timelineMaxSeqFor(sessionID)
	return out, hasMore, lastSeq, nil
}

// RetireTimelineRow marks one timeline row as retired and drops it from the search index.
func (s *Store) RetireTimelineRow(sessionID string, seq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE timeline_rows SET retired = 1 WHERE session_id = ? AND seq = ?`, sessionID, seq); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM session_search_text WHERE session_id = ? AND seq = ? AND kind != ?`, sessionID, seq, protocol.SearchKindTitle); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.invalidateTimelineHeadSeq(sessionID)
		s.cache.invalidateTimelineRowMetaForSession(sessionID)
		s.cache.invalidateTimeline(sessionID)
		s.cache.invalidateSearch()
	}
	return nil
}

// RetireTimelineAfter marks all timeline rows with seq > toSeq as retired (used by rewind) and drops them from the search and files indexes.
func (s *Store) RetireTimelineAfter(sessionID string, toSeq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE timeline_rows SET retired = 1 WHERE session_id = ? AND seq > ?`, sessionID, toSeq); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM session_search_text WHERE session_id = ? AND seq > ? AND kind != ?`, sessionID, toSeq, protocol.SearchKindTitle); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM session_files WHERE session_id = ? AND turn_seq > ?`, sessionID, toSeq); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.invalidateTimelineHeadSeq(sessionID)
		s.cache.invalidateTimelineRowMetaForSession(sessionID)
		s.cache.invalidateTimeline(sessionID)
		s.cache.invalidateSearch()
		s.cache.invalidateSessionFiles()
	}
	return nil
}

// --- Schedules ---

func (s *Store) SaveSchedule(sc protocol.Schedule) (protocol.Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if sc.CreatedAt.IsZero() {
		sc.CreatedAt = now
	}
	sc.UpdatedAt = now
	pb, b, err := encodePooledJSON(&sc)
	if err != nil {
		return sc, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertSchedule != nil {
		_, err = s.stmts.upsertSchedule.Exec(sc.ID, bytesToString(b), now.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO schedules(id, data, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, sc.ID, bytesToString(b), now.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.setSchedule(sc)
	}
	return sc, err
}

// GetSchedule returns a single schedule by ID using the in-memory cache or indexed PK lookup.
func (s *Store) GetSchedule(id string) (protocol.Schedule, bool, error) {
	var gen uint64
	if s.cache != nil {
		if sc, ok, g := s.cache.getSchedule(id); ok {
			return sc, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw []byte
		err error
	)
	if s.stmts != nil && s.stmts.getSchedule != nil {
		err = s.stmts.getSchedule.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM schedules WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Schedule{}, false, nil
	}
	if err != nil {
		return protocol.Schedule{}, false, err
	}
	var sc protocol.Schedule
	if err := json.Unmarshal(raw, &sc); err != nil {
		return protocol.Schedule{}, false, err
	}
	if s.cache != nil {
		s.cache.cacheScheduleRead(gen, sc)
	}
	return sc, true, nil
}

func (s *Store) ListSchedules() ([]protocol.Schedule, error) {
	var gen uint64
	if s.cache != nil {
		if list, ok, g := s.cache.getScheduleList(); ok {
			return list, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listSchedules != nil {
		rows, err = s.stmts.listSchedules.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM schedules ORDER BY updated_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	out, err := scanJSONRows[protocol.Schedule](s, "schedules", rows)
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setScheduleList(gen, out)
	}
	return out, nil
}

func (s *Store) DeleteSchedule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, _ = tx.Exec(`DELETE FROM schedule_runs WHERE schedule_id = ?`, id)
	_, _ = tx.Exec(`DELETE FROM schedule_hook_outages WHERE schedule_id = ?`, id)
	if _, err := tx.Exec(`DELETE FROM schedules WHERE id = ?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteSchedule(id)
	}
	return nil
}

// SaveScheduleRun saves a run of a schedule that exists. One that ends after its schedule was deleted leaves no record, as nothing would ever list or delete it.
func (s *Store) SaveScheduleRun(r protocol.ScheduleRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO schedule_runs(id, schedule_id, data, started_at) SELECT ?1, ?2, ?3, ?4 WHERE EXISTS (SELECT 1 FROM schedules WHERE id = ?2)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data
	`, r.ID, r.ScheduleID, string(b), r.StartedAt.UnixNano())
	return err
}

func (s *Store) ListScheduleRuns(scheduleID string, limit int) ([]protocol.ScheduleRun, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.roDB().Query(`SELECT id, data FROM schedule_runs WHERE schedule_id = ? ORDER BY started_at DESC LIMIT ?`, scheduleID, limit)
	if err != nil {
		return nil, err
	}
	return scanJSONRows[protocol.ScheduleRun](s, "schedule_runs", rows)
}

// --- Plugins ---

func (s *Store) SavePlugin(p protocol.PluginManifest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	pb, b, err := encodePooledJSON(&p)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertPlugin != nil {
		_, err = s.stmts.upsertPlugin.Exec(p.ID, bytesToString(b), time.Now().UTC().UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO plugins(id, data, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, p.ID, bytesToString(b), time.Now().UTC().UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.setPlugin(p.ID, b)
	}
	return err
}

// GetPlugin returns a single plugin manifest by ID using the in-memory cache or indexed PK lookup.
func (s *Store) GetPlugin(id string) (protocol.PluginManifest, bool, error) {
	var gen uint64
	if s.cache != nil {
		if raw, ok, g := s.cache.getPlugin(id); ok {
			var p protocol.PluginManifest
			if err := json.Unmarshal(raw, &p); err != nil {
				return protocol.PluginManifest{}, false, err
			}
			return p, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw []byte
		err error
	)
	if s.stmts != nil && s.stmts.getPlugin != nil {
		err = s.stmts.getPlugin.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM plugins WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.PluginManifest{}, false, nil
	}
	if err != nil {
		return protocol.PluginManifest{}, false, err
	}
	var p protocol.PluginManifest
	if err := json.Unmarshal(raw, &p); err != nil {
		return protocol.PluginManifest{}, false, err
	}
	if s.cache != nil {
		s.cache.cachePluginRead(gen, id, raw)
	}
	return p, true, nil
}

func (s *Store) ListPlugins() ([]protocol.PluginManifest, error) {
	var gen uint64
	if s.cache != nil {
		if raws, ok, g := s.cache.getPluginList(); ok {
			if len(raws) == 0 {
				return nil, nil
			}
			out := make([]protocol.PluginManifest, len(raws))
			for i, raw := range raws {
				if err := json.Unmarshal(raw, &out[i]); err != nil {
					return nil, err
				}
			}
			return out, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listPlugins != nil {
		rows, err = s.stmts.listPlugins.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM plugins ORDER BY id ASC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var (
		out  []protocol.PluginManifest
		ids  []string
		raws [][]byte
		id   string
		raw  sql.RawBytes
	)
	for rows.Next() {
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var p protocol.PluginManifest
		if err := json.Unmarshal(raw, &p); err != nil {
			s.tellUnreadable("plugins", id, err)
			continue
		}
		out = append(out, p)
		if s.cache != nil {
			ids = append(ids, id)
			cp := make([]byte, len(raw))
			copy(cp, raw)
			raws = append(raws, cp)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setPluginList(gen, ids, raws)
	}
	return out, nil
}

func (s *Store) DeletePlugin(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM plugins WHERE id = ?`, id)
	if err == nil && s.cache != nil {
		s.cache.deletePlugin(id)
	}
	return deleted(res, err, "plugin", id)
}
