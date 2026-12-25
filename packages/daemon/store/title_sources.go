//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// migrateTitleSources backfills TitleSource on sessions and workspaces saved before it was recorded. A title Kaji would have given itself (the session's first prompt cut by DeriveSessionTitle, the workspace's branch or directory name) is auto; any other title was chosen by someone and is user. Rows that already carry a source are skipped, so the backfill runs once.
func (s *Store) migrateTitleSources() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := backfillSessionTitleSources(tx); err != nil {
		return err
	}
	if err := backfillWorkspaceTitleSources(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type untitledRow struct{ id, data string }

// rowsWithoutTitleSource reads the rows of table whose JSON has no titleSource, without those that are no JSON; they are read fully before any update because the store holds a single connection.
func rowsWithoutTitleSource(tx *sql.Tx, table string) ([]untitledRow, error) {
	rows, err := tx.Query(`SELECT id, data FROM ` + table + ` WHERE CASE WHEN json_valid(data) THEN json_extract(data, '$.titleSource') IS NULL ELSE 0 END`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []untitledRow
	for rows.Next() {
		var r untitledRow
		if err := rows.Scan(&r.id, &r.data); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func backfillSessionTitleSources(tx *sql.Tx) error {
	pending, err := rowsWithoutTitleSource(tx, "sessions")
	if err != nil {
		return err
	}
	for _, r := range pending {
		var a protocol.SessionSnapshot
		if json.Unmarshal([]byte(r.data), &a) != nil {
			continue
		}
		first, _, err := firstUserItem(tx, a.ID)
		if err != nil {
			return err
		}
		a.TitleSource = BackfilledSessionTitleSource(a, first.Text)
		if err := rewriteData(tx, "sessions", a.ID, a); err != nil {
			return err
		}
	}
	return nil
}

func backfillWorkspaceTitleSources(tx *sql.Tx) error {
	pending, err := rowsWithoutTitleSource(tx, "workspaces")
	if err != nil {
		return err
	}
	for _, r := range pending {
		var w protocol.Workspace
		if json.Unmarshal([]byte(r.data), &w) != nil {
			continue
		}
		w.TitleSource = BackfilledWorkspaceTitleSource(w)
		if err := rewriteData(tx, "workspaces", w.ID, w); err != nil {
			return err
		}
	}
	return nil
}

// BackfilledSessionTitleSource is the source a session saved before TitleSource existed reads as, given the text of its first prompt. Side chats are always named after their question.
func BackfilledSessionTitleSource(a protocol.SessionSnapshot, firstPrompt string) protocol.TitleSource {
	if a.SideChatOf != "" || a.Title == protocol.DeriveSessionTitle(firstPrompt) || strings.TrimSpace(firstPrompt) == "" && protocol.IsDefaultSessionTitle(a.Title) {
		return protocol.TitleSourceAuto
	}
	return protocol.TitleSourceUser
}

// BackfilledWorkspaceTitleSource is the source a workspace saved before TitleSource existed reads as: auto while it carries its placeholder (or no title), else user.
func BackfilledWorkspaceTitleSource(w protocol.Workspace) protocol.TitleSource {
	if w.Title == "" || w.Title == protocol.WorkspacePlaceholderTitle(w.Branch, w.Cwd) {
		return protocol.TitleSourceAuto
	}
	return protocol.TitleSourceUser
}

// rewriteData replaces a row's JSON without touching its sequence, so clients do not see the backfill as an update.
func rewriteData(tx *sql.Tx, table, id string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE `+table+` SET data = ? WHERE id = ?`, string(b), id)
	return err
}

// rowQuerier is the QueryRow of *sql.DB and *sql.Tx.
type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// firstUserItem reads a session's first prompt row, retired rows included; ok is false when the session was never prompted or the row is unreadable.
func firstUserItem(q rowQuerier, sessionID string) (item protocol.TimelineItem, ok bool, err error) {
	var raw string
	err = q.QueryRow(`SELECT item_json FROM timeline_rows WHERE session_id = ? AND json_extract(item_json, '$.type') = ? ORDER BY seq ASC LIMIT 1`, sessionID, string(protocol.TimelineUserMessage)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return item, false, nil
	}
	if err != nil {
		return item, false, err
	}
	if json.Unmarshal([]byte(raw), &item) != nil {
		return protocol.TimelineItem{}, false, nil
	}
	return item, true, nil
}

// FirstExchange returns the text of a session's first prompt and of the assistant reply in the same turn (its streamed chunks joined), retired rows included; both are empty when the session was never prompted.
func (s *Store) FirstExchange(sessionID string) (prompt, reply string, err error) {
	first, ok, err := firstUserItem(s.db, sessionID)
	if err != nil || !ok {
		return "", "", err
	}
	if first.TurnID == "" {
		return first.Text, "", nil
	}
	rows, err := s.db.Query(`SELECT item_json FROM timeline_rows WHERE session_id = ? AND json_extract(item_json, '$.turnId') = ? AND json_extract(item_json, '$.type') = ? ORDER BY seq ASC`, sessionID, first.TurnID, string(protocol.TimelineAssistantMessage))
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	var b []byte
	for rows.Next() {
		var itemRaw string
		if err := rows.Scan(&itemRaw); err != nil {
			return "", "", err
		}
		var item protocol.TimelineItem
		if json.Unmarshal([]byte(itemRaw), &item) == nil {
			b = append(b, item.Text...)
		}
	}
	return first.Text, string(b), rows.Err()
}
