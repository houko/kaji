//go:build !js

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"slices"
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
CREATE INDEX IF NOT EXISTS idx_agent_files_agent_turn ON agent_files(agent_id, turn_seq);
CREATE INDEX IF NOT EXISTS idx_agent_files_agent_ts ON agent_files(agent_id, ts DESC, turn_seq DESC);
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

// isToolFileCandidate reports whether item is a non-failed edit/write tool call with a file path.
func isToolFileCandidate(item protocol.TimelineItem) bool {
	d := item.Detail
	if item.Type != protocol.TimelineToolCall || d == nil || d.FilePath == "" {
		return false
	}
	if d.Type != protocol.ToolDetailEdit && d.Type != protocol.ToolDetailWrite {
		return false
	}
	return item.ToolStatus != protocol.ToolCallFailed && item.ToolStatus != protocol.ToolCallCanceled
}

// toolFilePath is the file an edit or write tool call changed, relative to the agent's directory when it lies inside it; "" for other calls and for calls that failed.
func toolFilePath(item protocol.TimelineItem, cwd string) string {
	if !isToolFileCandidate(item) {
		return ""
	}
	p := item.Detail.FilePath
	if filepath.IsAbs(p) && cwd != "" {
		if rel, err := filepath.Rel(cwd, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			p = rel
		}
	}
	return protocol.CleanSearchPath(filepath.ToSlash(p))
}

func (s *Store) agentWorkspaceAndCwd(q sqlRunner, agentID string) (workspaceID, cwd string, ok bool, err error) {
	if s.cache != nil {
		if am, found := s.cache.getAgentMeta(agentID); found && (am.workspaceID != "" || am.cwd != "") {
			return am.workspaceID, am.cwd, true, nil
		}
	}
	err = q.QueryRow(`SELECT workspace_id, cwd FROM agents WHERE id = ?`, agentID).Scan(&workspaceID, &cwd)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return workspaceID, cwd, true, nil
}

// indexNewTimelineRow indexes a freshly appended row (no prior entries can exist for seq, so DELETEs are skipped).
func (s *Store) indexNewTimelineRow(tx *sql.Tx, agentID string, seq int64, ts time.Time, item protocol.TimelineItem, kind, normText string, needsFile bool) error {
	if normText != "" {
		var err error
		if s.stmts != nil && s.stmts.insertSearchText != nil {
			ins := tx.Stmt(s.stmts.insertSearchText)
			_, err = ins.Exec(agentID, seq, kind, normText, ts.UnixNano())
			_ = ins.Close()
		} else {
			_, err = tx.Exec(`INSERT INTO agent_search_text(agent_id, seq, kind, text, ts) VALUES (?, ?, ?, ?, ?)`, agentID, seq, kind, normText, ts.UnixNano())
		}
		if err != nil {
			return err
		}
	}
	if !needsFile {
		return nil
	}
	workspaceID, cwd, ok, err := s.agentWorkspaceAndCwd(tx, agentID)
	if err != nil || !ok {
		return err
	}
	p := toolFilePath(item, cwd)
	if p == "" {
		return nil
	}
	if s.stmts != nil && s.stmts.insertAgentFile != nil {
		ins := tx.Stmt(s.stmts.insertAgentFile)
		_, err = ins.Exec(agentID, workspaceID, p, seq, ts.UnixNano(), protocol.AgentFileSourceTool)
		_ = ins.Close()
		return err
	}
	_, err = tx.Exec(`
		INSERT INTO agent_files(agent_id, workspace_id, path, turn_seq, ts, source) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(agent_id, path, turn_seq) DO NOTHING
	`, agentID, workspaceID, p, seq, ts.UnixNano(), protocol.AgentFileSourceTool)
	return err
}

// indexUpdatedTimelineRow updates search & file index entries for an existing timeline row, skipping FTS5 deletes/inserts when the normalized text did not change.
func (s *Store) indexUpdatedTimelineRow(tx *sql.Tx, agentID string, seq int64, ts time.Time, retired bool, item protocol.TimelineItem, oldType string) error {
	var wantKind, wantText string
	if !retired {
		if k, raw := searchEntry(item); k != "" {
			if norm := protocol.NormalizeSearchText(raw); norm != "" {
				wantKind, wantText = k, norm
			}
		}
	}
	// Check existing search entry via PK lookup to avoid redundant FTS5 trigram rebuilds
	// (e.g. tool call completion updating only ToolStatus/Output, which are not indexed).
	var curKind, curText string
	var selErr error
	if s.stmts != nil && s.stmts.selectSearchText != nil {
		sel := tx.Stmt(s.stmts.selectSearchText)
		selErr = sel.QueryRow(agentID, seq, protocol.SearchKindTitle).Scan(&curKind, &curText)
		_ = sel.Close()
	} else {
		selErr = tx.QueryRow(`SELECT kind, text FROM agent_search_text WHERE agent_id = ? AND seq = ? AND kind != ?`, agentID, seq, protocol.SearchKindTitle).Scan(&curKind, &curText)
	}
	hasExisting := selErr == nil
	if selErr != nil && !errors.Is(selErr, sql.ErrNoRows) {
		return selErr
	}
	if !hasExisting || curKind != wantKind || curText != wantText {
		if hasExisting && curKind == wantKind && wantText != "" {
			// In-place UPDATE fires agent_search_text_au once without PK B-tree delete+reinsert.
			var err error
			if s.stmts != nil && s.stmts.updateSearchText != nil {
				upd := tx.Stmt(s.stmts.updateSearchText)
				_, err = upd.Exec(wantText, ts.UnixNano(), agentID, seq, wantKind)
				_ = upd.Close()
			} else {
				_, err = tx.Exec(`UPDATE agent_search_text SET text = ?, ts = ? WHERE agent_id = ? AND seq = ? AND kind = ?`, wantText, ts.UnixNano(), agentID, seq, wantKind)
			}
			if err != nil {
				return err
			}
		} else {
			if hasExisting {
				var err error
				if s.stmts != nil && s.stmts.deleteSearchText != nil {
					del := tx.Stmt(s.stmts.deleteSearchText)
					_, err = del.Exec(agentID, seq, protocol.SearchKindTitle)
					_ = del.Close()
				} else {
					_, err = tx.Exec(`DELETE FROM agent_search_text WHERE agent_id = ? AND seq = ? AND kind != ?`, agentID, seq, protocol.SearchKindTitle)
				}
				if err != nil {
					return err
				}
			}
			if wantText != "" {
				var err error
				if s.stmts != nil && s.stmts.insertSearchText != nil {
					ins := tx.Stmt(s.stmts.insertSearchText)
					_, err = ins.Exec(agentID, seq, wantKind, wantText, ts.UnixNano())
					_ = ins.Close()
				} else {
					_, err = tx.Exec(`INSERT INTO agent_search_text(agent_id, seq, kind, text, ts) VALUES (?, ?, ?, ?, ?)`, agentID, seq, wantKind, wantText, ts.UnixNano())
				}
				if err != nil {
					return err
				}
			}
		}
	}

	// Only touch agent_files when the row could have or create an edit/write file entry.
	wasTool := oldType == string(protocol.TimelineToolCall)
	isTool := item.Type == protocol.TimelineToolCall
	if !wasTool && !isTool {
		return nil
	}
	mayHaveToolFile := !isTool || item.Detail == nil || item.Detail.Type == protocol.ToolDetailEdit || item.Detail.Type == protocol.ToolDetailWrite
	if wasTool && mayHaveToolFile {
		var err error
		if s.stmts != nil && s.stmts.deleteAgentFileTool != nil {
			del := tx.Stmt(s.stmts.deleteAgentFileTool)
			_, err = del.Exec(agentID, seq, protocol.AgentFileSourceTool)
			_ = del.Close()
		} else {
			_, err = tx.Exec(`DELETE FROM agent_files WHERE agent_id = ? AND turn_seq = ? AND source = ?`, agentID, seq, protocol.AgentFileSourceTool)
		}
		if err != nil {
			return err
		}
	}
	if retired || !isToolFileCandidate(item) {
		return nil
	}
	workspaceID, cwd, ok, err := s.agentWorkspaceAndCwd(tx, agentID)
	if err != nil || !ok {
		return err
	}
	p := toolFilePath(item, cwd)
	if p == "" {
		return nil
	}
	if s.stmts != nil && s.stmts.insertAgentFile != nil {
		ins := tx.Stmt(s.stmts.insertAgentFile)
		_, err = ins.Exec(agentID, workspaceID, p, seq, ts.UnixNano(), protocol.AgentFileSourceTool)
		_ = ins.Close()
		return err
	}
	_, err = tx.Exec(`
		INSERT INTO agent_files(agent_id, workspace_id, path, turn_seq, ts, source) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(agent_id, path, turn_seq) DO NOTHING
	`, agentID, workspaceID, p, seq, ts.UnixNano(), protocol.AgentFileSourceTool)
	return err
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
	if !isToolFileCandidate(item) {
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

func normalizeAgentTitleText(agentTitle, wsTitle, wsBranch string) string {
	if wsTitle == "" && wsBranch == "" {
		return protocol.NormalizeSearchText(agentTitle)
	}
	return protocol.NormalizeSearchText(agentTitle + " " + wsTitle + " " + wsBranch)
}

func (s *Store) workspaceTitleBranch(workspaceID string) (string, string, error) {
	if workspaceID == "" {
		return "", "", nil
	}
	if s.cache != nil {
		if m, ok := s.cache.getWorkspaceMeta(workspaceID); ok {
			return m.title, m.branch, nil
		}
	}
	var wsTitle, branch sql.NullString
	err := s.db.QueryRow(`SELECT json_extract(data, '$.title'), json_extract(data, '$.branch') FROM workspaces WHERE id = ? AND json_valid(data)`, workspaceID).Scan(&wsTitle, &branch)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}
	if err == nil && s.cache != nil {
		s.cache.setWorkspaceMeta(workspaceID, wsTitleMeta{title: wsTitle.String, branch: branch.String})
	}
	return wsTitle.String, branch.String, nil
}

// writeSearchTitleCached keeps an agent's title row in step using cached metadata to skip redundant SQL queries when the normalized title text is unchanged.
func (s *Store) writeSearchTitleCached(agentID, agentTitle, workspaceID, cwd string, created time.Time) error {
	wsTitle, wsBranch, err := s.workspaceTitleBranch(workspaceID)
	if err != nil {
		return err
	}
	text := normalizeAgentTitleText(agentTitle, wsTitle, wsBranch)
	if s.cache != nil {
		if am, ok := s.cache.getAgentMeta(agentID); ok && am.hasTitle && am.searchTitle == text {
			return nil
		}
	}
	if err := writeSearchTitleDirect(s.db, agentID, text, created); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.setAgentSearchTitle(agentID, workspaceID, cwd, text)
		s.cache.invalidateSearch()
	}
	return nil
}

// writeAgentSearchTitlesForWorkspace refreshes the title rows of every agent in workspaceID using already-known workspace title and branch inside a single transaction.
func (s *Store) writeAgentSearchTitlesForWorkspace(workspaceID, wsTitle, wsBranch string) error {
	rows, err := s.db.Query(`SELECT data FROM agents WHERE workspace_id = ?`, workspaceID)
	if err != nil {
		return err
	}
	var agents []protocol.AgentSnapshot
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		var a protocol.AgentSnapshot
		if json.Unmarshal(raw, &a) == nil {
			agents = append(agents, a)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(agents) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, a := range agents {
		text := normalizeAgentTitleText(a.Title, wsTitle, wsBranch)
		if err := writeSearchTitleDirect(tx, a.ID, text, a.CreatedAt); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		for _, a := range agents {
			s.cache.setAgentSearchTitle(a.ID, a.WorkspaceID, a.Cwd, normalizeAgentTitleText(a.Title, wsTitle, wsBranch))
		}
		s.cache.invalidateSearch()
	}
	return nil
}

func writeSearchTitleDirect(q sqlRunner, agentID, text string, created time.Time) error {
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

// writeSearchTitle keeps an agent's title row (its title, its workspace's title and branch) in step, writing only when the text changed.
func writeSearchTitle(q sqlRunner, agentID, agentTitle, workspaceID string, created time.Time) error {
	var wsTitle, branch sql.NullString
	if workspaceID != "" {
		err := q.QueryRow(`SELECT json_extract(data, '$.title'), json_extract(data, '$.branch') FROM workspaces WHERE id = ? AND json_valid(data)`, workspaceID).Scan(&wsTitle, &branch)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	text := normalizeAgentTitleText(agentTitle, wsTitle.String, branch.String)
	return writeSearchTitleDirect(q, agentID, text, created)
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
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		var a protocol.AgentSnapshot
		if json.Unmarshal(raw, &a) == nil {
			agents = append(agents, a)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	wsCache := make(map[string]wsTitleMeta)
	for _, a := range agents {
		var wm wsTitleMeta
		if a.WorkspaceID != "" {
			var ok bool
			if wm, ok = wsCache[a.WorkspaceID]; !ok {
				var wsTitle, branch sql.NullString
				err := q.QueryRow(`SELECT json_extract(data, '$.title'), json_extract(data, '$.branch') FROM workspaces WHERE id = ? AND json_valid(data)`, a.WorkspaceID).Scan(&wsTitle, &branch)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				wm = wsTitleMeta{title: wsTitle.String, branch: branch.String}
				wsCache[a.WorkspaceID] = wm
			}
		}
		if err := writeSearchTitleDirect(q, a.ID, normalizeAgentTitleText(a.Title, wm.title, wm.branch), a.CreatedAt); err != nil {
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
	var workspaceID string
	err = tx.QueryRow(`
		SELECT a.workspace_id FROM agents a
		WHERE a.id = ? AND EXISTS(SELECT 1 FROM timeline_rows t WHERE t.agent_id = a.id AND t.seq = ? AND t.retired = 0)
	`, agentID, turnSeq).Scan(&workspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var ins *sql.Stmt
	if s.stmts != nil && s.stmts.insertAgentFile != nil {
		ins = tx.Stmt(s.stmts.insertAgentFile)
	} else {
		ins, err = tx.Prepare(`INSERT INTO agent_files(agent_id, workspace_id, path, turn_seq, ts, source) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(agent_id, path, turn_seq) DO NOTHING`)
		if err != nil {
			return err
		}
	}
	defer ins.Close()
	tsNano := ts.UnixNano()
	for _, raw := range paths {
		p := protocol.CleanSearchPath(raw)
		if p == "" {
			continue
		}
		if _, err := ins.Exec(agentID, workspaceID, p, turnSeq, tsNano, source); err != nil {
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

func appendAgentIDClause(col string, agentIDs []string, where []string, args []any) ([]string, []any, error) {
	if len(agentIDs) == 1 {
		return append(where, col+` = ?`), append(args, agentIDs[0]), nil
	}
	if len(agentIDs) <= 8 {
		where = append(where, col+` IN (?`+strings.Repeat(`,?`, len(agentIDs)-1)+`)`)
		for _, id := range agentIDs {
			args = append(args, id)
		}
		return where, args, nil
	}
	ids, err := json.Marshal(agentIDs)
	if err != nil {
		return where, args, err
	}
	return append(where, col+` IN (SELECT value FROM json_each(?))`), append(args, string(ids)), nil
}

func prefixUpperBound(prefix string) (string, bool) {
	b := []byte(prefix)
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] < 0xff {
			b[i]++
			return string(b[:i+1]), true
		}
	}
	return "", false
}

// SearchText returns the entries matching q: entries of agents whose title matches come first, title entries before others, then newest first. hasMore reports matches past the page.
func (s *Store) SearchText(q SearchTextQuery) ([]SearchHit, bool, error) {
	if len(q.AgentIDs) == 0 || (len(q.Terms) == 0 && len(q.Exclude) == 0) {
		return nil, false, nil
	}
	limit := q.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var (
		cacheHash uint64
		cacheKey  string
		cacheGen  uint64
	)
	if s.cache != nil {
		cacheHash, cacheKey = buildSearchCacheKey(q, limit)
		if hits, hasMore, hit, gen := s.cache.getSearchResult(cacheHash, cacheKey); hit {
			return hits, hasMore, nil
		} else {
			cacheGen = gen
		}
	}
	var trigrams []string
	for _, t := range q.Terms {
		// Trigram FTS needs three characters; shorter terms (two-character CJK words) are matched by instr over the rows the other filters leave.
		if utf8.RuneCountInString(t) >= 3 {
			trigrams = append(trigrams, `"`+strings.ReplaceAll(t, `"`, `""`)+`"`)
		}
	}
	useFTS := s.searchFTS && len(trigrams) > 0
	if useFTS && len(q.Terms) == 1 && len(q.Exclude) == 0 && s.stmts != nil && s.stmts.searchTextFTSSingleTerm != nil {
		out, hasMore, err := s.searchTextFTSSingle(q, trigrams[0], limit)
		if err == nil && s.cache != nil {
			s.cache.setSearchResult(cacheHash, cacheKey, cacheGen, out, hasMore)
		}
		return out, hasMore, err
	}
	var (
		rows *sql.Rows
		err  error
	)
	{
		var (
			from  string
			where []string
			args  []any
		)
		if useFTS {
			// Drive from the FTS5 trigram index first so broad agent lists only touch matching rowids.
			from = `agent_search_fts f CROSS JOIN agent_search_text s ON s.rowid = f.rowid`
			where = append(where, `agent_search_fts MATCH ?`)
			args = append(args, strings.Join(trigrams, " AND "))
		} else {
			from = `agent_search_text s`
		}
		where, args, err = appendAgentIDClause("s.agent_id", q.AgentIDs, where, args)
		if err != nil {
			return nil, false, err
		}
		if len(q.Kinds) > 0 {
			where = append(where, `s.kind IN (`+strings.TrimSuffix(strings.Repeat("?,", len(q.Kinds)), ",")+`)`)
			for _, k := range q.Kinds {
				args = append(args, k)
			}
		}
		for _, t := range q.Terms {
			where = append(where, `instr(s.text, ?) > 0`)
			args = append(args, t)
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
		args = append(args, limit+1, max(q.Offset, 0))
		// The page is sorted and cut before the timeline rows are joined, so a broad query does not carry every hit's item JSON through the sort.
		rows, err = s.roDB().Query(`
			WITH hits AS MATERIALIZED (
				SELECT s.agent_id, s.seq, s.kind, s.ts FROM `+from+` WHERE `+strings.Join(where, " AND ")+`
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
	}
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]SearchHit, 0, min(limit+1, 32))
	var itemJSON string
	for rows.Next() {
		var h SearchHit
		var ts int64
		if err := rows.Scan(&h.AgentID, &h.Seq, &h.Kind, &ts, &itemJSON); err != nil {
			return nil, false, err
		}
		h.Timestamp = time.Unix(0, ts).UTC()
		if len(itemJSON) > 0 {
			var item protocol.TimelineItem
			if err := json.Unmarshal(stringBytes(itemJSON), &item); err != nil {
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
	if s.cache != nil {
		s.cache.setSearchResult(cacheHash, cacheKey, cacheGen, out, hasMore)
	}
	return out, hasMore, nil
}

// searchTextFTSSingle runs the common single-term FTS5 search without SQLite CTE materialization,
// json_each, or temporary B-trees: FTS5 yields candidate rowids directly, filtering/ranking/pagination
// happen in Go, and timeline_rows item_json is fetched by PK only for the final page.
func (s *Store) searchTextFTSSingle(q SearchTextQuery, trigram string, limit int) ([]SearchHit, bool, error) {
	rows, err := s.stmts.searchTextFTSSingleTerm.Query(trigram, q.Terms[0])
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	var singleAgent string
	var allowedAgents map[string]struct{}
	if len(q.AgentIDs) == 1 {
		singleAgent = q.AgentIDs[0]
	} else {
		allowedAgents = make(map[string]struct{}, len(q.AgentIDs))
		for _, id := range q.AgentIDs {
			allowedAgents[id] = struct{}{}
		}
	}
	var hasAfter, hasBefore bool
	var afterNano, beforeNano int64
	if !q.After.IsZero() {
		hasAfter = true
		afterNano = q.After.UnixNano()
	}
	if !q.Before.IsZero() {
		hasBefore = true
		beforeNano = q.Before.UnixNano()
	}
	filterKinds := len(q.Kinds) > 0

	type rawHit struct {
		agentID string
		seq     int64
		kind    string
		ts      int64
	}
	var hits []rawHit
	var titled map[string]struct{}

	for rows.Next() {
		var h rawHit
		if err := rows.Scan(&h.agentID, &h.seq, &h.kind, &h.ts); err != nil {
			return nil, false, err
		}
		if singleAgent != "" {
			if h.agentID != singleAgent {
				continue
			}
		} else if _, ok := allowedAgents[h.agentID]; !ok {
			continue
		}
		if filterKinds && !slices.Contains(q.Kinds, h.kind) {
			continue
		}
		if hasAfter && h.ts < afterNano {
			continue
		}
		if hasBefore && h.ts >= beforeNano {
			continue
		}
		if h.kind == protocol.SearchKindTitle {
			if titled == nil {
				titled = make(map[string]struct{}, 4)
			}
			titled[h.agentID] = struct{}{}
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(hits) == 0 {
		return nil, false, nil
	}

	if len(hits) > 1 {
		slices.SortFunc(hits, func(a, b rawHit) int {
			if titled != nil {
				_, at := titled[a.agentID]
				_, bt := titled[b.agentID]
				if at != bt {
					if at {
						return -1
					}
					return 1
				}
			}
			aTitle := a.kind == protocol.SearchKindTitle
			bTitle := b.kind == protocol.SearchKindTitle
			if aTitle != bTitle {
				if aTitle {
					return -1
				}
				return 1
			}
			if a.ts != b.ts {
				if a.ts > b.ts {
					return -1
				}
				return 1
			}
			if a.seq != b.seq {
				if a.seq > b.seq {
					return -1
				}
				return 1
			}
			return 0
		})
	}

	offset := max(q.Offset, 0)
	if offset >= len(hits) {
		return nil, false, nil
	}
	hits = hits[offset:]
	hasMore := len(hits) > limit
	if hasMore {
		hits = hits[:limit]
	}

	out := make([]SearchHit, len(hits))
	for i, h := range hits {
		out[i] = SearchHit{
			AgentID:   h.agentID,
			Seq:       h.seq,
			Kind:      h.kind,
			Timestamp: time.Unix(0, h.ts).UTC(),
		}
		if h.kind == protocol.SearchKindTitle {
			continue
		}
		var itemJSON string
		var qErr error
		if s.stmts != nil && s.stmts.selectTimelineItemJSON != nil {
			qErr = s.stmts.selectTimelineItemJSON.QueryRow(h.agentID, h.seq).Scan(&itemJSON)
		} else {
			qErr = s.roDB().QueryRow(`SELECT item_json FROM timeline_rows WHERE agent_id = ? AND seq = ?`, h.agentID, h.seq).Scan(&itemJSON)
		}
		if errors.Is(qErr, sql.ErrNoRows) {
			continue
		}
		if qErr != nil {
			return nil, false, qErr
		}
		if len(itemJSON) > 0 {
			var item protocol.TimelineItem
			if err := json.Unmarshal(stringBytes(itemJSON), &item); err != nil {
				return nil, false, err
			}
			out[i].ItemType = string(item.Type)
			_, raw := searchEntry(item)
			out[i].Snippet = protocol.SearchSnippet(raw, q.Terms, 140)
		}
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
	var where []string
	var args []any
	// Patterns that all sit under a literal directory narrow the scan via B-tree range lookup on idx_agent_files_path.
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
			if upper, ok := prefixUpperBound(prefix); ok {
				ors = append(ors, `(path >= ? AND path < ?)`)
				args = append(args, prefix, upper)
			} else {
				ors = append(ors, `substr(path, 1, ?) = ?`)
				args = append(args, len(prefix), prefix)
			}
		}
		where = append(where, `(`+strings.Join(ors, " OR ")+`)`)
	}
	var err error
	where, args, err = appendAgentIDClause("agent_id", q.AgentIDs, where, args)
	if err != nil {
		return nil, err
	}
	if !q.After.IsZero() {
		where = append(where, `ts >= ?`)
		args = append(args, q.After.UnixNano())
	}
	if !q.Before.IsZero() {
		where = append(where, `ts < ?`)
		args = append(args, q.Before.UnixNano())
	}
	rows, err := s.roDB().Query(`SELECT agent_id, workspace_id, path, turn_seq, ts, source FROM agent_files WHERE `+strings.Join(where, " AND ")+` ORDER BY ts DESC, turn_seq DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := make(map[[2]string]bool, 64)
	out := make([]protocol.AgentFileTouch, 0, 64)
	compiled := compilePathPatterns(q.Patterns)
	for rows.Next() {
		var r protocol.AgentFileTouch
		var ts int64
		if err := rows.Scan(&r.AgentID, &r.WorkspaceID, &r.Path, &r.TurnSeq, &ts, &r.Source); err != nil {
			return nil, err
		}
		key := [2]string{r.AgentID, r.Path}
		if seen[key] || !matchCompiledPatterns(compiled, r.Path) {
			continue
		}
		seen[key] = true
		r.Timestamp = time.Unix(0, ts).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

type compiledPathPattern struct {
	raw        string
	dirPrefix  string // non-empty for pure "<dir>/**" or "<dir>/" patterns (fast HasPrefix check)
	exactMatch string // non-empty for patterns without glob characters
}

func compilePathPatterns(patterns []string) []compiledPathPattern {
	out := make([]compiledPathPattern, 0, len(patterns))
	for _, raw := range patterns {
		clean := protocol.CleanSearchPath(raw)
		if clean == "" {
			continue
		}
		cp := compiledPathPattern{raw: clean}
		if strings.HasSuffix(clean, "/**") {
			base := strings.TrimSuffix(clean, "**")
			if !strings.ContainsAny(base, "*?[{\\") {
				cp.dirPrefix = base
			}
		} else if !strings.ContainsAny(clean, "*?[{\\") && strings.Contains(clean, "/") {
			cp.exactMatch = clean
			cp.dirPrefix = strings.TrimSuffix(clean, "/") + "/"
		}
		out = append(out, cp)
	}
	return out
}

func matchCompiledPatterns(patterns []compiledPathPattern, p string) bool {
	for _, pat := range patterns {
		if pat.dirPrefix != "" {
			if strings.HasPrefix(p, pat.dirPrefix) || (pat.exactMatch != "" && p == pat.exactMatch) {
				return true
			}
			continue
		}
		if protocol.MatchSearchPath(pat.raw, p) {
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
	if err := tx.Commit(); err != nil {
		return 0, false, nil, err
	}
	if s.cache != nil {
		if finished {
			s.cache.invalidateSearchTitles()
		}
		s.cache.invalidateSearch()
	}
	return last, finished, diffs, nil
}
