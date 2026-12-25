//go:build !js

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Session search index: session_search_text holds the normalized text of every searchable timeline row (messages, tool calls) and one title row per session, never raw item JSON; session_search_fts is a trigram FTS5 index over it; session_files records the files each session changed, from edit and write tool calls and from finished turns' diffs.
const searchIndexSchema = `
CREATE TABLE IF NOT EXISTS session_search_text (
	session_id TEXT NOT NULL,
	seq INTEGER NOT NULL,
	kind TEXT NOT NULL,
	text TEXT NOT NULL,
	ts INTEGER NOT NULL,
	PRIMARY KEY (session_id, seq, kind)
);
CREATE TABLE IF NOT EXISTS session_files (
	session_id TEXT NOT NULL,
	workspace_id TEXT NOT NULL,
	path TEXT NOT NULL,
	turn_seq INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	source TEXT NOT NULL,
	PRIMARY KEY (session_id, path, turn_seq)
);
CREATE INDEX IF NOT EXISTS idx_session_files_path ON session_files(path, ts DESC);
CREATE TABLE IF NOT EXISTS store_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

// The FTS table mirrors session_search_text as external content, kept in step by triggers. Rows are only ever deleted and inserted, never replaced, because REPLACE does not fire delete triggers.
const searchFTSSchema = `
CREATE VIRTUAL TABLE IF NOT EXISTS session_search_fts USING fts5(text, content='session_search_text', content_rowid='rowid', tokenize='trigram');
CREATE TRIGGER IF NOT EXISTS session_search_text_ai AFTER INSERT ON session_search_text BEGIN
	INSERT INTO session_search_fts(rowid, text) VALUES (new.rowid, new.text);
END;
CREATE TRIGGER IF NOT EXISTS session_search_text_ad AFTER DELETE ON session_search_text BEGIN
	INSERT INTO session_search_fts(session_search_fts, rowid, text) VALUES ('delete', old.rowid, old.text);
END;
CREATE TRIGGER IF NOT EXISTS session_search_text_au AFTER UPDATE ON session_search_text BEGIN
	INSERT INTO session_search_fts(session_search_fts, rowid, text) VALUES ('delete', old.rowid, old.text);
	INSERT INTO session_search_fts(rowid, text) VALUES (new.rowid, new.text);
END;
`

// searchBackfillKey is the store_meta row holding the last timeline_rows rowid the backfill indexed, or -1 once it is done.
const searchBackfillKey = "search_index_backfill_seq"

// searchBackfillBatch is how many timeline rows one backfill step indexes.
var searchBackfillBatch = 500

// sqlRunner is satisfied by *sql.DB and *sql.Tx, so index writes can join the statement that changes a timeline row.
type sqlRunner interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

func (s *Store) migrateSearchIndex() error {
	if _, err := s.db.Exec(searchIndexSchema); err != nil {
		return err
	}
	var hadFTS bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name = 'session_search_fts')`).Scan(&hadFTS); err != nil {
		return err
	}
	if _, err := s.db.Exec(searchFTSSchema); err != nil {
		var version string
		_ = s.db.QueryRow(`SELECT sqlite_version()`).Scan(&version)
		log.Printf("store: SQLite %s has no FTS5 trigram index (%v); session search falls back to scanning", version, err)
	} else {
		s.searchFTS = true
		if !hadFTS {
			// An index that ran without FTS before has rows the new FTS table has not seen.
			if _, err := s.db.Exec(`INSERT INTO session_search_fts(session_search_fts) VALUES ('rebuild')`); err != nil {
				return err
			}
		}
	}
	// A database that predates the index is backfilled from its first timeline row.
	_, err := s.db.Exec(`INSERT INTO store_meta(key, value) VALUES (?, '0') ON CONFLICT(key) DO NOTHING`, searchBackfillKey)
	return err
}

// searchEntry is the kind and raw text a timeline item contributes to the index; kind is "" for items that are not searched. A message still streaming is indexed once it settles.
func searchEntry(item protocol.TimelineItem) (kind, text string) {
	switch item.Type {
	case protocol.TimelineUserMessage, protocol.TimelineAssistantMessage:
		if item.Streaming {
			return "", ""
		}
		return protocol.SearchKindMessage, item.Text
	case protocol.TimelineToolCall:
		parts := []string{item.ToolName}
		if d := item.Detail; d != nil {
			parts = append(parts, d.Description, d.Command, d.Query, d.URL, d.FilePath)
		}
		return protocol.SearchKindTool, strings.Join(parts, " ")
	}
	return "", ""
}

// toolFilePath is the file an edit or write tool call changed, relative to the session's directory when it lies inside it; "" for other calls and for calls that failed.
func toolFilePath(item protocol.TimelineItem, cwd string) string {
	d := item.Detail
	if item.Type != protocol.TimelineToolCall || d == nil || d.FilePath == "" {
		return ""
	}
	if d.Type != protocol.ToolDetailEdit && d.Type != protocol.ToolDetailWrite {
		return ""
	}
	if item.ToolStatus == protocol.ToolCallFailed || item.ToolStatus == protocol.ToolCallCanceled {
		return ""
	}
	p := d.FilePath
	if filepath.IsAbs(p) && cwd != "" {
		if rel, err := filepath.Rel(cwd, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			p = rel
		}
	}
	return protocol.CleanSearchPath(filepath.ToSlash(p))
}

// indexTimelineRow replaces a row's index entries: its searchable text and, for an edit or write tool call, the file it changed. A retired row only loses its entries.
func indexTimelineRow(q sqlRunner, sessionID string, seq int64, ts time.Time, retired bool, item protocol.TimelineItem) error {
	if _, err := q.Exec(`DELETE FROM session_search_text WHERE session_id = ? AND seq = ? AND kind != ?`, sessionID, seq, protocol.SearchKindTitle); err != nil {
		return err
	}
	if _, err := q.Exec(`DELETE FROM session_files WHERE session_id = ? AND turn_seq = ? AND source = ?`, sessionID, seq, protocol.SessionFileSourceTool); err != nil {
		return err
	}
	if retired {
		return nil
	}
	if kind, raw := searchEntry(item); kind != "" {
		if text := protocol.NormalizeSearchText(raw); text != "" {
			if _, err := q.Exec(`INSERT INTO session_search_text(session_id, seq, kind, text, ts) VALUES (?, ?, ?, ?, ?)`, sessionID, seq, kind, text, ts.UnixNano()); err != nil {
				return err
			}
		}
	}
	if item.Type != protocol.TimelineToolCall || item.Detail == nil || item.Detail.FilePath == "" {
		return nil
	}
	var workspaceID, cwd string
	if err := q.QueryRow(`SELECT workspace_id, cwd FROM sessions WHERE id = ?`, sessionID).Scan(&workspaceID, &cwd); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	p := toolFilePath(item, cwd)
	if p == "" {
		return nil
	}
	_, err := q.Exec(`
		INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_id, path, turn_seq) DO NOTHING
	`, sessionID, workspaceID, p, seq, ts.UnixNano(), protocol.SessionFileSourceTool)
	return err
}

// writeSearchTitle keeps a session's title row (its title, its workspace's title and branch) in step, writing only when the text changed.
func writeSearchTitle(q sqlRunner, sessionID, sessionTitle, workspaceID string, created time.Time) error {
	parts := []string{sessionTitle}
	if workspaceID != "" {
		var wsTitle, branch sql.NullString
		err := q.QueryRow(`SELECT json_extract(data, '$.title'), json_extract(data, '$.branch') FROM workspaces WHERE id = ? AND json_valid(data)`, workspaceID).Scan(&wsTitle, &branch)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		parts = append(parts, wsTitle.String, branch.String)
	}
	text := protocol.NormalizeSearchText(strings.Join(parts, " "))
	var cur string
	err := q.QueryRow(`SELECT text FROM session_search_text WHERE session_id = ? AND seq = 0 AND kind = ?`, sessionID, protocol.SearchKindTitle).Scan(&cur)
	switch {
	case err == nil && cur == text:
		return nil
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if _, err := q.Exec(`DELETE FROM session_search_text WHERE session_id = ? AND seq = 0 AND kind = ?`, sessionID, protocol.SearchKindTitle); err != nil {
		return err
	}
	if text == "" {
		return nil
	}
	_, err = q.Exec(`INSERT INTO session_search_text(session_id, seq, kind, text, ts) VALUES (?, 0, ?, ?, ?)`, sessionID, protocol.SearchKindTitle, text, created.UnixNano())
	return err
}

// writeSessionSearchTitles refreshes the title rows of every session in a workspace, or of every session when workspaceID is empty.
func writeSessionSearchTitles(q sqlRunner, workspaceID string) error {
	query, args := `SELECT data FROM sessions`, []any{}
	if workspaceID != "" {
		query += ` WHERE workspace_id = ?`
		args = append(args, workspaceID)
	}
	rows, err := q.Query(query, args...)
	if err != nil {
		return err
	}
	var sessions []protocol.SessionSnapshot
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		var a protocol.SessionSnapshot
		if json.Unmarshal([]byte(raw), &a) == nil {
			sessions = append(sessions, a)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range sessions {
		if err := writeSearchTitle(q, a.ID, a.Title, a.WorkspaceID, a.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

// RecordSessionFiles adds the files a turn changed, as listed by its diff, to the files index under the turn's opening row turnSeq. Files of a row that has since been retired by a rewind are not recorded.
func (s *Store) RecordSessionFiles(sessionID string, turnSeq int64, ts time.Time, paths []string, source string) error {
	if len(paths) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, raw := range paths {
		p := protocol.CleanSearchPath(raw)
		if p == "" {
			continue
		}
		if _, err := tx.Exec(`
			INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source)
			SELECT a.id, a.workspace_id, ?, ?, ?, ? FROM sessions a
			WHERE a.id = ? AND EXISTS(SELECT 1 FROM timeline_rows t WHERE t.session_id = a.id AND t.seq = ? AND t.retired = 0)
			ON CONFLICT(session_id, path, turn_seq) DO NOTHING
		`, p, turnSeq, ts.UnixNano(), source, sessionID, turnSeq); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SearchTextQuery is a text search over the index, run after the caller narrowed the sessions it may read and filtered them by fields. Terms and Exclude are normalized; an entry matches when it holds every term and none of the excluded ones.
type SearchTextQuery struct {
	SessionIDs []string
	Terms      []string
	Exclude    []string
	// Kinds limits matches to protocol.SearchKindTitle, SearchKindMessage or SearchKindTool entries.
	Kinds  []string
	After  time.Time
	Before time.Time
	Offset int
	Limit  int
}

// SearchHit is one matching index entry. Snippet is cut from the original text for message and tool entries and left empty for titles.
type SearchHit struct {
	SessionID string
	Seq       int64
	Kind      string
	ItemType  string
	Snippet   string
	Timestamp time.Time
}

// SearchText returns the entries matching q: entries of sessions whose title matches come first, title entries before others, then newest first. hasMore reports matches past the page.
func (s *Store) SearchText(q SearchTextQuery) ([]SearchHit, bool, error) {
	if len(q.SessionIDs) == 0 || (len(q.Terms) == 0 && len(q.Exclude) == 0) {
		return nil, false, nil
	}
	ids, err := json.Marshal(q.SessionIDs)
	if err != nil {
		return nil, false, err
	}
	where := []string{`s.session_id IN (SELECT value FROM json_each(?))`}
	args := []any{string(ids)}
	if len(q.Kinds) > 0 {
		where = append(where, `s.kind IN (`+strings.TrimSuffix(strings.Repeat("?,", len(q.Kinds)), ",")+`)`)
		for _, k := range q.Kinds {
			args = append(args, k)
		}
	}
	var trigrams []string
	for _, t := range q.Terms {
		where = append(where, `instr(s.text, ?) > 0`)
		args = append(args, t)
		// Trigram FTS needs three characters; shorter terms (two-character CJK words) are matched by instr over the rows the other filters leave.
		if utf8.RuneCountInString(t) >= 3 {
			trigrams = append(trigrams, `"`+strings.ReplaceAll(t, `"`, `""`)+`"`)
		}
	}
	if s.searchFTS && len(trigrams) > 0 {
		where = append(where, `s.rowid IN (SELECT rowid FROM session_search_fts WHERE session_search_fts MATCH ?)`)
		args = append(args, strings.Join(trigrams, " AND "))
	}
	for _, t := range q.Exclude {
		where = append(where, `instr(s.text, ?) = 0`)
		args = append(args, t)
	}
	if !q.After.IsZero() {
		where = append(where, `s.ts >= ?`)
		args = append(args, q.After.UnixNano())
	}
	if !q.Before.IsZero() {
		where = append(where, `s.ts < ?`)
		args = append(args, q.Before.UnixNano())
	}
	limit := q.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	args = append(args, limit+1, max(q.Offset, 0))
	// The page is sorted and cut before the timeline rows are joined, so a broad query does not carry every hit's item JSON through the sort.
	rows, err := s.db.Query(`
		WITH hits AS MATERIALIZED (
			SELECT s.session_id, s.seq, s.kind, s.ts FROM session_search_text s WHERE `+strings.Join(where, " AND ")+`
		), page AS (
			SELECT h.session_id, h.seq, h.kind, h.ts, titled.session_id IS NOT NULL AS titled
			FROM hits h
			LEFT JOIN (SELECT DISTINCT session_id FROM hits WHERE kind = 'title') titled ON titled.session_id = h.session_id
			ORDER BY titled DESC, h.kind = 'title' DESC, h.ts DESC, h.seq DESC
			LIMIT ? OFFSET ?
		)
		SELECT p.session_id, p.seq, p.kind, p.ts, COALESCE(t.item_json, '')
		FROM page p
		LEFT JOIN timeline_rows t ON p.kind != 'title' AND t.session_id = p.session_id AND t.seq = p.seq
		ORDER BY p.titled DESC, p.kind = 'title' DESC, p.ts DESC, p.seq DESC
	`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() {
		var h SearchHit
		var ts int64
		var itemJSON string
		if err := rows.Scan(&h.SessionID, &h.Seq, &h.Kind, &ts, &itemJSON); err != nil {
			return nil, false, err
		}
		h.Timestamp = time.Unix(0, ts).UTC()
		if itemJSON != "" {
			var item protocol.TimelineItem
			if err := json.Unmarshal([]byte(itemJSON), &item); err != nil {
				return nil, false, err
			}
			h.ItemType = string(item.Type)
			_, raw := searchEntry(item)
			h.Snippet = protocol.SearchSnippet(raw, q.Terms, 140)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

// SessionFilesQuery selects files index rows of the given sessions whose path matches any of Patterns (protocol.MatchSearchPath).
type SessionFilesQuery struct {
	SessionIDs []string
	Patterns   []string
	After      time.Time
	Before     time.Time
}

// SessionFiles returns each session's latest change to every matching file, newest first. SessionTitle is left for the caller to fill.
func (s *Store) SessionFiles(q SessionFilesQuery) ([]protocol.SessionFileTouch, error) {
	if len(q.SessionIDs) == 0 || len(q.Patterns) == 0 {
		return nil, nil
	}
	ids, err := json.Marshal(q.SessionIDs)
	if err != nil {
		return nil, err
	}
	where := []string{`session_id IN (SELECT value FROM json_each(?))`}
	args := []any{string(ids)}
	// Patterns that all sit under a literal directory narrow the scan; one that may match anywhere (a bare name or glob) reads every row.
	var prefixes []string
	for _, p := range q.Patterns {
		prefix := protocol.SearchPathPrefix(p)
		if prefix == "" {
			prefixes = nil
			break
		}
		prefixes = append(prefixes, prefix)
	}
	if len(prefixes) > 0 {
		var ors []string
		for _, prefix := range prefixes {
			ors = append(ors, `substr(path, 1, ?) = ?`)
			args = append(args, len(prefix), prefix)
		}
		where = append(where, `(`+strings.Join(ors, " OR ")+`)`)
	}
	if !q.After.IsZero() {
		where = append(where, `ts >= ?`)
		args = append(args, q.After.UnixNano())
	}
	if !q.Before.IsZero() {
		where = append(where, `ts < ?`)
		args = append(args, q.Before.UnixNano())
	}
	rows, err := s.db.Query(`SELECT session_id, workspace_id, path, turn_seq, ts, source FROM session_files WHERE `+strings.Join(where, " AND ")+` ORDER BY ts DESC, turn_seq DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := make(map[[2]string]bool)
	var out []protocol.SessionFileTouch
	for rows.Next() {
		var r protocol.SessionFileTouch
		var ts int64
		if err := rows.Scan(&r.SessionID, &r.WorkspaceID, &r.Path, &r.TurnSeq, &ts, &r.Source); err != nil {
			return nil, err
		}
		key := [2]string{r.SessionID, r.Path}
		if seen[key] || !matchesAnyPath(q.Patterns, r.Path) {
			continue
		}
		seen[key] = true
		r.Timestamp = time.Unix(0, ts).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func matchesAnyPath(patterns []string, p string) bool {
	for _, pattern := range patterns {
		if protocol.MatchSearchPath(pattern, p) {
			return true
		}
	}
	return false
}

// DiffNamesFunc lists the files changed between two checkpoints of the checkout at cwd, giving up when ctx ends; an error (a checkpoint git has since pruned) skips the turn.
type DiffNamesFunc func(ctx context.Context, cwd, from, to string) ([]string, error)

// BackfillSearchIndex indexes timeline rows written before the search index existed, a batch at a time, and records the files each finished turn changed through diffNames. Progress is kept in store_meta, so an interrupted backfill resumes where it stopped; it returns at once when the index is complete.
func (s *Store) BackfillSearchIndex(ctx context.Context, diffNames DiffNamesFunc) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		done, err := s.backfillSearchBatch(ctx, diffNames)
		if err != nil || done {
			return err
		}
	}
}

type backfillDiff struct {
	sessionID, cwd, from, to string
	seq                      int64
	ts                       time.Time
}

// backfillSearchBatch indexes the next batch of rows and only then advances the cursor, so a batch cut short is indexed again; re-indexing is idempotent.
func (s *Store) backfillSearchBatch(ctx context.Context, diffNames DiffNamesFunc) (bool, error) {
	s.mu.Lock()
	var raw string
	if err := s.db.QueryRow(`SELECT value FROM store_meta WHERE key = ?`, searchBackfillKey).Scan(&raw); err != nil {
		s.mu.Unlock()
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil
		}
		return false, err
	}
	cursor, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || cursor < 0 {
		s.mu.Unlock()
		return true, nil
	}
	last, finished, diffs, err := s.indexBackfillRows(cursor)
	s.mu.Unlock()
	if err != nil {
		return false, err
	}
	for _, d := range diffs {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		names, err := diffNames(ctx, d.cwd, d.from, d.to)
		if err != nil {
			continue
		}
		if err := s.RecordSessionFiles(d.sessionID, d.seq, d.ts, names, protocol.SessionFileSourceDiff); err != nil {
			return false, err
		}
	}
	next := strconv.FormatInt(last, 10)
	if finished {
		next = "-1"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`UPDATE store_meta SET value = ? WHERE key = ?`, next, searchBackfillKey); err != nil {
		return false, err
	}
	return finished, nil
}

// indexBackfillRows indexes the batch of rows after cursor in one transaction, writing every session's title row with the last batch. Callers hold s.mu.
func (s *Store) indexBackfillRows(cursor int64) (last int64, finished bool, diffs []backfillDiff, err error) {
	rows, err := s.db.Query(`
		SELECT t.rowid, t.session_id, t.seq, t.retired, t.ts, t.item_json, COALESCE(a.cwd, '')
		FROM timeline_rows t LEFT JOIN sessions a ON a.id = t.session_id
		WHERE t.rowid > ? ORDER BY t.rowid ASC LIMIT ?
	`, cursor, searchBackfillBatch)
	if err != nil {
		return 0, false, nil, err
	}
	type pending struct {
		sessionID, cwd string
		seq            int64
		retired        bool
		ts             time.Time
		item           protocol.TimelineItem
	}
	var batch []pending
	last = cursor
	scanned := 0
	for rows.Next() {
		scanned++
		var p pending
		var retired int
		var ts int64
		var itemJSON string
		if err := rows.Scan(&last, &p.sessionID, &p.seq, &retired, &ts, &itemJSON, &p.cwd); err != nil {
			rows.Close()
			return 0, false, nil, err
		}
		p.retired, p.ts = retired != 0, time.Unix(0, ts).UTC()
		if json.Unmarshal([]byte(itemJSON), &p.item) != nil {
			continue
		}
		batch = append(batch, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, nil, err
	}
	finished = scanned < searchBackfillBatch
	tx, err := s.db.Begin()
	if err != nil {
		return 0, false, nil, err
	}
	defer tx.Rollback()
	for _, p := range batch {
		if err := indexTimelineRow(tx, p.sessionID, p.seq, p.ts, p.retired, p.item); err != nil {
			return 0, false, nil, err
		}
		if !p.retired && p.item.CheckpointRef != "" && p.item.EndCheckpointRef != "" && p.cwd != "" {
			diffs = append(diffs, backfillDiff{sessionID: p.sessionID, cwd: p.cwd, from: p.item.CheckpointRef, to: p.item.EndCheckpointRef, seq: p.seq, ts: p.ts})
		}
	}
	if finished {
		if err := writeSessionSearchTitles(tx, ""); err != nil {
			return 0, false, nil, err
		}
	}
	return last, finished, diffs, tx.Commit()
}
