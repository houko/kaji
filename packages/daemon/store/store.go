//go:build !js

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	_ "modernc.org/sqlite"
)

// Store is the daemon's SQLite-backed persistence engine for projects, workspaces,
// workspace labels, managed sessions, append-only session timelines, schedules, and plugins.
type Store struct {
	mu         sync.Mutex
	db         *sql.DB
	generation int64
	projSeq    int64
	wsSeq      int64
	sessionSeq int64
	labelSeq   int64
	// searchFTS is set when SQLite offers the FTS5 trigram index the session search uses (see search_index.go).
	searchFTS bool
	// toldUnreadable holds the rows already logged as unreadable (see damage.go).
	toldUnreadable sync.Map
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
	if _, err := db.Exec(`PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA foreign_keys=ON;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite pragmas: %w", err)
	}
	s := &Store{
		db:         db,
		generation: time.Now().UnixNano(),
	}
	if dsn != ":memory:" {
		if abs, err := filepath.Abs(dsn); err == nil {
			dsn = abs
		}
		openStores.Store(s, dsn)
	}
	return s, nil
}

// Close closes the database once the statement or transaction that is using it ends. The database files are closed when it returns, unless that takes more than five seconds.
func (s *Store) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// sql.DB.Close does not wait for a connection that is in use. Taking the only one does.
	conn, _ := s.db.Conn(ctx)
	defer openStores.Delete(s)
	err := s.db.Close()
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

CREATE TABLE IF NOT EXISTS timeline_rows (
	session_id TEXT NOT NULL,
	epoch INTEGER NOT NULL,
	seq INTEGER NOT NULL,
	retired INTEGER NOT NULL DEFAULT 0,
	ts INTEGER NOT NULL,
	item_json TEXT NOT NULL,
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
	if err := s.migrateSearchIndex(); err != nil {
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
	if err := s.migrateReviewRuns(); err != nil {
		return err
	}
	if err := s.migrateRestacks(); err != nil {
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
	return s.migrateMirrors()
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
	now := time.Now().UTC()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	s.projSeq++
	p.Sequence = s.projSeq
	b, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	_, err = s.db.Exec(`
		INSERT INTO projects(id, path, name, data, seq, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET path=excluded.path, name=excluded.name, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at
	`, p.ID, p.Path, p.Name, string(b), p.Sequence, now.UnixNano())
	return p, err
}

func (s *Store) GetProject(id string) (protocol.Project, bool, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM projects WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Project{}, false, nil
	}
	if err != nil {
		return protocol.Project{}, false, err
	}
	var p protocol.Project
	return p, true, json.Unmarshal([]byte(raw), &p)
}

func (s *Store) FindProjectByPath(path string) (protocol.Project, bool, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM projects WHERE path = ?`, path).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Project{}, false, nil
	}
	if err != nil {
		return protocol.Project{}, false, err
	}
	var p protocol.Project
	return p, true, json.Unmarshal([]byte(raw), &p)
}

// ListProjects lists the projects, without those whose record cannot be read.
func (s *Store) ListProjects() ([]protocol.Project, error) {
	list, _, err := s.ScanProjects()
	return list, err
}

// ScanProjects is ListProjects that also returns the projects it leaves out.
func (s *Store) ScanProjects() ([]protocol.Project, []UnreadableRow, error) {
	rows, err := s.db.Query(`SELECT id, '', path, data FROM projects ORDER BY name ASC`)
	if err != nil {
		return nil, nil, err
	}
	return scanRecords[protocol.Project](s, "projects", rows)
}

func (s *Store) DeleteProject(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM projects WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM secrets WHERE scope = 'project' AND scope_id = ?`, id)
	return err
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
	w, ok, err := s.GetWorkspace(id)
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
	b, err := json.Marshal(w)
	if err != nil {
		return w, err
	}
	arch := 0
	if w.Archived {
		arch = 1
	}
	_, err = s.db.Exec(`
		INSERT INTO workspaces(id, project_id, cwd, archived, data, seq, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, cwd=excluded.cwd, archived=excluded.archived, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at
	`, w.ID, w.ProjectID, w.Cwd, arch, string(b), w.Sequence, now.UnixNano())
	if err != nil {
		return w, err
	}
	return w, writeSessionSearchTitles(s.db, w.ID)
}

func (s *Store) GetWorkspace(id string) (protocol.Workspace, bool, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM workspaces WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Workspace{}, false, nil
	}
	if err != nil {
		return protocol.Workspace{}, false, err
	}
	var w protocol.Workspace
	return w, true, json.Unmarshal([]byte(raw), &w)
}

// ListWorkspaces lists the workspaces, without those whose record cannot be read.
func (s *Store) ListWorkspaces(includeArchived bool) ([]protocol.Workspace, error) {
	list, _, err := s.ScanWorkspaces(includeArchived)
	return list, err
}

// ScanWorkspaces is ListWorkspaces that also returns the workspaces it leaves out.
func (s *Store) ScanWorkspaces(includeArchived bool) ([]protocol.Workspace, []UnreadableRow, error) {
	query := `SELECT id, project_id, cwd, data FROM workspaces`
	if !includeArchived {
		query += ` WHERE archived = 0`
	}
	query += ` ORDER BY updated_at DESC`
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, nil, err
	}
	return scanRecords[protocol.Workspace](s, "workspaces", rows)
}

func (s *Store) DeleteWorkspace(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM workspaces WHERE id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM review_notes WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM review_runs WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM restacks WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM secrets WHERE scope = 'workspace' AND scope_id = ?`, id)
	return err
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
	rows, err := s.db.Query(`SELECT id, name, color, seq FROM workspace_labels ORDER BY name ASC`)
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
	// Strip label from all workspaces in the same atomic transaction.
	rows, err := tx.Query(`SELECT id, data FROM workspaces`)
	if err != nil {
		return err
	}
	type pair struct {
		id  string
		raw string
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
	for _, item := range toUpdate {
		var w protocol.Workspace
		if err := json.Unmarshal([]byte(item.raw), &w); err != nil {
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
		}
	}
	return tx.Commit()
}

// --- Sessions ---

func (s *Store) SaveSession(a protocol.SessionSnapshot) (protocol.SessionSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if a.CreatedAt.IsZero() {
		a.CreatedAt = now
	}
	a.UpdatedAt = now
	s.sessionSeq++
	a.Sequence = s.sessionSeq
	b, err := json.Marshal(a)
	if err != nil {
		return a, err
	}
	arch := 0
	if a.Archived {
		arch = 1
	}
	_, err = s.db.Exec(`
		INSERT INTO sessions(id, workspace_id, cwd, archived, data, seq, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, cwd=excluded.cwd, archived=excluded.archived, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at
	`, a.ID, a.WorkspaceID, a.Cwd, arch, string(b), a.Sequence, now.UnixNano())
	if err != nil {
		return a, err
	}
	return a, writeSearchTitle(s.db, a.ID, a.Title, a.WorkspaceID, a.CreatedAt)
}

func (s *Store) GetSession(id string) (protocol.SessionSnapshot, bool, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM sessions WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.SessionSnapshot{}, false, nil
	}
	if err != nil {
		return protocol.SessionSnapshot{}, false, err
	}
	var a protocol.SessionSnapshot
	return a, true, json.Unmarshal([]byte(raw), &a)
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
	var where []string
	var args []any
	if workspaceID != "" {
		where = append(where, "workspace_id = ?")
		args = append(args, workspaceID)
	}
	if !includeArchived {
		where = append(where, "archived = 0")
	}
	q := `SELECT id, workspace_id, cwd, data FROM sessions`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	q += ` ORDER BY updated_at DESC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, nil, err
	}
	return scanRecords[protocol.SessionSnapshot](s, "sessions", rows)
}

func (s *Store) DeleteSession(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM timeline_rows WHERE session_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM session_parked_sessions WHERE session_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM session_search_text WHERE session_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM session_files WHERE session_id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM sessions WHERE id = ?`, id)
	return err
}

// --- Append-only Timeline ---

// AppendTimelineRow allocates the next monotonic sequence for sessionID and inserts the row, indexing it for search in the same transaction.
func (s *Store) AppendTimelineRow(sessionID string, epoch int, item protocol.TimelineItem) (protocol.TimelineRow, error) {
	item = protocol.BoundTimelineItem(item)
	s.mu.Lock()
	defer s.mu.Unlock()
	var maxSeq int64
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`, sessionID).Scan(&maxSeq)
	seq := maxSeq + 1
	now := time.Now().UTC()
	row := protocol.TimelineRow{
		SessionID: sessionID,
		Epoch:     epoch,
		Sequence:  seq,
		Timestamp: now,
		Item:      item,
	}
	b, err := json.Marshal(item)
	if err != nil {
		return row, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return row, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json)
		VALUES (?, ?, ?, 0, ?, ?)
	`, sessionID, epoch, seq, now.UnixNano(), string(b)); err != nil {
		return row, err
	}
	if err := indexTimelineRow(tx, sessionID, seq, now, false, item); err != nil {
		return row, err
	}
	return row, tx.Commit()
}

// UpdateTimelineRow updates an in-progress streaming row in place (e.g. tool call completion or streaming text chunk), re-indexing it for search in the same transaction. Chunks of a message still streaming leave the index alone until the message settles.
func (s *Store) UpdateTimelineRow(row protocol.TimelineRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item := protocol.BoundTimelineItem(row.Item)
	b, err := json.Marshal(item)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ts int64
	var retired int
	if err := tx.QueryRow(`SELECT ts, retired FROM timeline_rows WHERE session_id = ? AND seq = ?`, row.SessionID, row.Sequence).Scan(&ts, &retired); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if _, err := tx.Exec(`
		UPDATE timeline_rows SET item_json = ? WHERE session_id = ? AND seq = ?
	`, string(b), row.SessionID, row.Sequence); err != nil {
		return err
	}
	if !item.Streaming {
		if err := indexTimelineRow(tx, row.SessionID, row.Sequence, time.Unix(0, ts).UTC(), retired != 0, item); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FetchTimeline returns paged timeline rows after afterSeq (default limit 200 per Paseo spec).
func (s *Store) FetchTimeline(sessionID string, afterSeq int64, limit int, includeRetired bool) ([]protocol.TimelineRow, bool, int64, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	query := `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND seq > ?`
	if !includeRetired {
		query += ` AND retired = 0`
	}
	query += ` ORDER BY seq ASC LIMIT ?`
	rows, err := s.db.Query(query, sessionID, afterSeq, limit+1)
	if err != nil {
		return nil, false, 0, err
	}
	defer rows.Close()
	var out []protocol.TimelineRow
	for rows.Next() {
		var r protocol.TimelineRow
		var retired int
		var tsNano int64
		var itemJSON string
		if err := rows.Scan(&r.Epoch, &r.Sequence, &retired, &tsNano, &itemJSON); err != nil {
			return nil, false, 0, err
		}
		r.SessionID = sessionID
		r.Retired = retired != 0
		r.Timestamp = time.Unix(0, tsNano).UTC()
		if err := json.Unmarshal([]byte(itemJSON), &r.Item); err != nil {
			return nil, false, 0, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, 0, err
	}
	hasMore := false
	if len(out) > limit {
		hasMore = true
		out = out[:limit]
	}
	var lastSeq int64
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`, sessionID).Scan(&lastSeq)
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
	return tx.Commit()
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
	return tx.Commit()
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
	b, err := json.Marshal(sc)
	if err != nil {
		return sc, err
	}
	_, err = s.db.Exec(`
		INSERT INTO schedules(id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, sc.ID, string(b), now.UnixNano())
	return sc, err
}

func (s *Store) ListSchedules() ([]protocol.Schedule, error) {
	rows, err := s.db.Query(`SELECT data FROM schedules ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Schedule
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var sc protocol.Schedule
		if err := json.Unmarshal([]byte(raw), &sc); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSchedule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.db.Exec(`DELETE FROM schedule_runs WHERE schedule_id = ?`, id)
	_, _ = s.db.Exec(`DELETE FROM schedule_hook_outages WHERE schedule_id = ?`, id)
	_, err := s.db.Exec(`DELETE FROM schedules WHERE id = ?`, id)
	return err
}

func (s *Store) SaveScheduleRun(r protocol.ScheduleRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO schedule_runs(id, schedule_id, data, started_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data
	`, r.ID, r.ScheduleID, string(b), r.StartedAt.UnixNano())
	return err
}

func (s *Store) ListScheduleRuns(scheduleID string, limit int) ([]protocol.ScheduleRun, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT data FROM schedule_runs WHERE schedule_id = ? ORDER BY started_at DESC LIMIT ?`, scheduleID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.ScheduleRun
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r protocol.ScheduleRun
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- Plugins ---

func (s *Store) SavePlugin(p protocol.PluginManifest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO plugins(id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, p.ID, string(b), time.Now().UTC().UnixNano())
	return err
}

func (s *Store) ListPlugins() ([]protocol.PluginManifest, error) {
	rows, err := s.db.Query(`SELECT data FROM plugins ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.PluginManifest
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var p protocol.PluginManifest
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) DeletePlugin(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM plugins WHERE id = ?`, id)
	return deleted(res, err, "plugin", id)
}
