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

// Agent search index: agent_search_text holds the normalized text of every searchable timeline row (messages, tool calls) and one title row per agent, never raw item JSON; agent_search_fts is a trigram FTS5 index over it; agent_files records the files each agent changed, from edit and write tool calls and from finished turns' diffs.
const searchIndexSchema = `
CREATE TABLE IF NOT EXISTS agent_search_text (
	agent_id TEXT NOT NULL,
	seq INTEGER NOT NULL,
	kind TEXT NOT NULL,
	text TEXT NOT NULL,
	ts INTEGER NOT NULL,
	PRIMARY KEY (agent_id, seq, kind)
);
CREATE TABLE IF NOT EXISTS agent_files (
	agent_id TEXT NOT NULL,
	workspace_id TEXT NOT NULL,
	path TEXT NOT NULL,
	turn_seq INTEGER NOT NULL,
	ts INTEGER NOT NULL,
	source TEXT NOT NULL,
	PRIMARY KEY (agent_id, path, turn_seq)
);
CREATE INDEX IF NOT EXISTS idx_agent_files_path ON agent_files(path, ts DESC);
CREATE TABLE IF NOT EXISTS store_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

// The FTS table mirrors agent_search_text as external content, kept in step by triggers. Rows are only ever deleted and inserted, never replaced, because REPLACE does not fire delete triggers.
const searchFTSSchema = `
CREATE VIRTUAL TABLE IF NOT EXISTS agent_search_fts USING fts5(text, content='agent_search_text', content_rowid='rowid', tokenize='trigram');
CREATE TRIGGER IF NOT EXISTS agent_search_text_ai AFTER INSERT ON agent_search_text BEGIN
	INSERT INTO agent_search_fts(rowid, text) VALUES (new.rowid, new.text);
END;
CREATE TRIGGER IF NOT EXISTS agent_search_text_ad AFTER DELETE ON agent_search_text BEGIN
	INSERT INTO agent_search_fts(agent_search_fts, rowid, text) VALUES ('delete', old.rowid, old.text);
END;
CREATE TRIGGER IF NOT EXISTS agent_search_text_au AFTER UPDATE ON agent_search_text BEGIN
	INSERT INTO agent_search_fts(agent_search_fts, rowid, text) VALUES ('delete', old.rowid, old.text);
	INSERT INTO agent_search_fts(rowid, text) VALUES (new.rowid, new.text);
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
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name = 'agent_search_fts')`).Scan(&hadFTS); err != nil {
		return err
	}
	if _, err := s.db.Exec(searchFTSSchema); err != nil {
		var version string
		_ = s.db.QueryRow(`SELECT sqlite_version()`).Scan(&version)
		log.Printf("store: SQLite %s has no FTS5 trigram index (%v); agent search falls back to scanning", version, err)
	} else {
		s.searchFTS = true
		if !hadFTS {
			// An index that ran without FTS before has rows the new FTS table has not seen.
			if _, err := s.db.Exec(`INSERT INTO agent_search_fts(agent_search_fts) VALUES ('rebuild')`); err != nil {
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

// toolFilePath is the file an edit or write tool call changed, relative to the agent's directory when it lies inside it; "" for other calls and for calls that failed.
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
func indexTimelineRow(q sqlRunner, agentID string, seq int64, ts time.Time, retired bool, item protocol.TimelineItem) error {
	if _, err := q.Exec(`DELETE FROM agent_search_text WHERE agent_id = ? AND seq = ? AND kind != ?`, agentID, seq, protocol.SearchKindTitle); err != nil {
		return err
	}
	if _, err := q.Exec(`DELETE FROM agent_files WHERE agent_id = ? AND turn_seq = ? AND source = ?`, agentID, seq, protocol.AgentFileSourceTool); err != nil {
		return err
	}
	if retired {
		return nil
	}
	if kind, raw := searchEntry(item); kind != "" {
		if text := protocol.NormalizeSearchText(raw); text != "" {
			if _, err := q.Exec(`INSERT INTO agent_search_text(agent_id, seq, kind, text, ts) VALUES (?, ?, ?, ?, ?)`, agentID, seq, kind, text, ts.UnixNano()); err != nil {
				return err
			}
		}
	}
	if item.Type != protocol.TimelineToolCall || item.Detail == nil || item.Detail.FilePath == "" {
		return nil
	}
	var workspaceID, cwd string
	if err := q.QueryRow(`SELECT workspace_id, cwd FROM agents WHERE id = ?`, agentID).Scan(&workspaceID, &cwd); err != nil {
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
		INSERT INTO agent_files(agent_id, workspace_id, path, turn_seq, ts, source) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(agent_id, path, turn_seq) DO NOTHING
	`, agentID, workspaceID, p, seq, ts.UnixNano(), protocol.AgentFileSourceTool)
	return err
}

// writeSearchTitle keeps an agent's title row (its title, its workspace's title and branch) in step, writing only when the text changed.
func writeSearchTitle(q sqlRunner, agentID, agentTitle, workspaceID string, created time.Time) error {
	parts := []string{agentTitle}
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
	err := q.QueryRow(`SELECT text FROM agent_search_text WHERE agent_id = ? AND seq = 0 AND kind = ?`, agentID, protocol.SearchKindTitle).Scan(&cur)
	switch {
	case err == nil && cur == text:
		return nil
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if _, err := q.Exec(`DELETE FROM agent_search_text WHERE agent_id = ? AND seq = 0 AND kind = ?`, agentID, protocol.SearchKindTitle); err != nil {
		return err
	}
	if text == "" {
		return nil
	}
	_, err = q.Exec(`INSERT INTO agent_search_text(agent_id, seq, kind, text, ts) VALUES (?, 0, ?, ?, ?)`, agentID, protocol.SearchKindTitle, text, created.UnixNano())
	return err
}

// writeAgentSearchTitles refreshes the title rows of every agent in a workspace, or of every agent when workspaceID is empty.
func writeAgentSearchTitles(q sqlRunner, workspaceID string) error {
	query, args := `SELECT data FROM agents`, []any{}
	if workspaceID != "" {
		query += ` WHERE workspace_id = ?`
		args = append(args, workspaceID)
	}
	rows, err := q.Query(query, args...)
	if err != nil {
		return err
	}
	var agents []protocol.AgentSnapshot
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		var a protocol.AgentSnapshot
		if json.Unmarshal([]byte(raw), &a) == nil {
			agents = append(agents, a)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range agents {
		if err := writeSearchTitle(q, a.ID, a.Title, a.WorkspaceID, a.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

// RecordAgentFiles adds the files a turn changed, as listed by its diff, to the files index under the turn's opening row turnSeq. Files of a row that has since been retired by a rewind are not recorded.
func (s *Store) RecordAgentFiles(agentID string, turnSeq int64, ts time.Time, paths []string, source string) error {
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
			INSERT INTO agent_files(agent_id, workspace_id, path, turn_seq, ts, source)
			SELECT a.id, a.workspace_id, ?, ?, ?, ? FROM agents a
			WHERE a.id = ? AND EXISTS(SELECT 1 FROM timeline_rows t WHERE t.agent_id = a.id AND t.seq = ? AND t.retired = 0)
			ON CONFLICT(agent_id, path, turn_seq) DO NOTHING
		`, p, turnSeq, ts.UnixNano(), source, agentID, turnSeq); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SearchTextQuery is a text search over the index, run after the caller narrowed the agents it may read and filtered them by fields. Terms and Exclude are normalized; an entry matches when it holds every term and none of the excluded ones.
type SearchTextQuery struct {
	AgentIDs []string
	Terms    []string
	Exclude  []string
	// Kinds limits matches to protocol.SearchKindTitle, SearchKindMessage or SearchKindTool entries.
	Kinds  []string
	After  time.Time
	Before time.Time
	Offset int
	Limit  int
}

// SearchHit is one matching index entry. Snippet is cut from the original text for message and tool entries and left empty for titles.
type SearchHit struct {
	AgentID   string
	Seq       int64
	Kind      string
	ItemType  string
	Snippet   string
	Timestamp time.Time
}

// SearchText returns the entries matching q: entries of agents whose title matches come first, title entries before others, then newest first. hasMore reports matches past the page.
func (s *Store) SearchText(q SearchTextQuery) ([]SearchHit, bool, error) {
	if len(q.AgentIDs) == 0 || (len(q.Terms) == 0 && len(q.Exclude) == 0) {
		return nil, false, nil
	}
	ids, err := json.Marshal(q.AgentIDs)
	if err != nil {
		return nil, false, err
	}
	where := []string{`s.agent_id IN (SELECT value FROM json_each(?))`}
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
		where = append(where, `s.rowid IN (SELECT rowid FROM agent_search_fts WHERE agent_search_fts MATCH ?)`)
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
			SELECT s.agent_id, s.seq, s.kind, s.ts FROM agent_search_text s WHERE `+strings.Join(where, " AND ")+`
		), page AS (
			SELECT h.agent_id, h.seq, h.kind, h.ts, titled.agent_id IS NOT NULL AS titled
			FROM hits h
			LEFT JOIN (SELECT DISTINCT agent_id FROM hits WHERE kind = 'title') titled ON titled.agent_id = h.agent_id
			ORDER BY titled DESC, h.kind = 'title' DESC, h.ts DESC, h.seq DESC
			LIMIT ? OFFSET ?
		)
		SELECT p.agent_id, p.seq, p.kind, p.ts, COALESCE(t.item_json, '')
		FROM page p
		LEFT JOIN timeline_rows t ON p.kind != 'title' AND t.agent_id = p.agent_id AND t.seq = p.seq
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
		if err := rows.Scan(&h.AgentID, &h.Seq, &h.Kind, &ts, &itemJSON); err != nil {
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

// AgentFilesQuery selects files index rows of the given agents whose path matches any of Patterns (protocol.MatchSearchPath).
type AgentFilesQuery struct {
	AgentIDs []string
	Patterns []string
	After    time.Time
	Before   time.Time
}

// AgentFiles returns each agent's latest change to every matching file, newest first. AgentTitle is left for the caller to fill.
func (s *Store) AgentFiles(q AgentFilesQuery) ([]protocol.AgentFileTouch, error) {
	if len(q.AgentIDs) == 0 || len(q.Patterns) == 0 {
		return nil, nil
	}
	ids, err := json.Marshal(q.AgentIDs)
	if err != nil {
		return nil, err
	}
	where := []string{`agent_id IN (SELECT value FROM json_each(?))`}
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
	rows, err := s.db.Query(`SELECT agent_id, workspace_id, path, turn_seq, ts, source FROM agent_files WHERE `+strings.Join(where, " AND ")+` ORDER BY ts DESC, turn_seq DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := make(map[[2]string]bool)
	var out []protocol.AgentFileTouch
	for rows.Next() {
		var r protocol.AgentFileTouch
		var ts int64
		if err := rows.Scan(&r.AgentID, &r.WorkspaceID, &r.Path, &r.TurnSeq, &ts, &r.Source); err != nil {
			return nil, err
		}
		key := [2]string{r.AgentID, r.Path}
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
	agentID, cwd, from, to string
	seq                    int64
	ts                     time.Time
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
		if err := s.RecordAgentFiles(d.agentID, d.seq, d.ts, names, protocol.AgentFileSourceDiff); err != nil {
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

// indexBackfillRows indexes the batch of rows after cursor in one transaction, writing every agent's title row with the last batch. Callers hold s.mu.
func (s *Store) indexBackfillRows(cursor int64) (last int64, finished bool, diffs []backfillDiff, err error) {
	rows, err := s.db.Query(`
		SELECT t.rowid, t.agent_id, t.seq, t.retired, t.ts, t.item_json, COALESCE(a.cwd, '')
		FROM timeline_rows t LEFT JOIN agents a ON a.id = t.agent_id
		WHERE t.rowid > ? ORDER BY t.rowid ASC LIMIT ?
	`, cursor, searchBackfillBatch)
	if err != nil {
		return 0, false, nil, err
	}
	type pending struct {
		agentID, cwd string
		seq          int64
		retired      bool
		ts           time.Time
		item         protocol.TimelineItem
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
		if err := rows.Scan(&last, &p.agentID, &p.seq, &retired, &ts, &itemJSON, &p.cwd); err != nil {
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
		if err := indexTimelineRow(tx, p.agentID, p.seq, p.ts, p.retired, p.item); err != nil {
			return 0, false, nil, err
		}
		if !p.retired && p.item.CheckpointRef != "" && p.item.EndCheckpointRef != "" && p.cwd != "" {
			diffs = append(diffs, backfillDiff{agentID: p.agentID, cwd: p.cwd, from: p.item.CheckpointRef, to: p.item.EndCheckpointRef, seq: p.seq, ts: p.ts})
		}
	}
	if finished {
		if err := writeAgentSearchTitles(tx, ""); err != nil {
			return 0, false, nil, err
		}
	}
	return last, finished, diffs, tx.Commit()
}
