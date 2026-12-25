//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const boardsSchema = `
CREATE TABLE IF NOT EXISTS boards (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_boards_project ON boards(project_id, created_at);

CREATE TABLE IF NOT EXISTS board_cards (
	id TEXT PRIMARY KEY,
	board_id TEXT NOT NULL,
	session_id TEXT NOT NULL DEFAULT '',
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_board_cards_board ON board_cards(board_id, created_at);
CREATE INDEX IF NOT EXISTS idx_board_cards_session ON board_cards(session_id);
`

func (s *Store) migrateBoards() error {
	_, err := s.db.Exec(boardsSchema)
	return err
}

// SaveBoard inserts or replaces a Kanban board; a new board gets CreatedAt.
func (s *Store) SaveBoard(b protocol.Board) (protocol.Board, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now().UTC()
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return b, err
	}
	_, err = s.db.Exec(`
		INSERT INTO boards(id, project_id, data, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, data=excluded.data
	`, b.ID, b.ProjectID, string(raw), b.CreatedAt.UnixNano())
	return b, err
}

// GetBoard returns one board by ID.
func (s *Store) GetBoard(id string) (protocol.Board, bool, error) {
	var raw []byte
	err := s.roDB().QueryRow(`SELECT data FROM boards WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Board{}, false, nil
	}
	if err != nil {
		return protocol.Board{}, false, err
	}
	var b protocol.Board
	return b, true, json.Unmarshal(raw, &b)
}

// ListBoards returns a project's boards, or every board when projectID is empty, oldest first.
func (s *Store) ListBoards(projectID string) ([]protocol.Board, error) {
	q, args := `SELECT data FROM boards ORDER BY created_at ASC, rowid ASC`, []any(nil)
	if projectID != "" {
		q, args = `SELECT data FROM boards WHERE project_id = ? ORDER BY created_at ASC, rowid ASC`, []any{projectID}
	}
	return queryJSON[protocol.Board](s, q, args...)
}

// DeleteBoard deletes a board and its cards.
func (s *Store) DeleteBoard(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM board_cards WHERE board_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM boards WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveBoardCard inserts or replaces a card; a new card gets CreatedAt, and every save sets UpdatedAt.
func (s *Store) SaveBoardCard(c protocol.BoardCard) (protocol.BoardCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
	c.UpdatedAt = now
	// NeedsYou is derived from the card's session on every read, never stored.
	c.NeedsYou = false
	raw, err := json.Marshal(c)
	if err != nil {
		return c, err
	}
	_, err = s.db.Exec(`
		INSERT INTO board_cards(id, board_id, session_id, data, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET board_id=excluded.board_id, session_id=excluded.session_id, data=excluded.data
	`, c.ID, c.BoardID, c.SessionID, string(raw), c.CreatedAt.UnixNano())
	return c, err
}

// GetBoardCard returns one card by ID.
func (s *Store) GetBoardCard(id string) (protocol.BoardCard, bool, error) {
	var raw []byte
	err := s.roDB().QueryRow(`SELECT data FROM board_cards WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BoardCard{}, false, nil
	}
	if err != nil {
		return protocol.BoardCard{}, false, err
	}
	var c protocol.BoardCard
	return c, true, json.Unmarshal(raw, &c)
}

// ListBoardCards returns a board's cards in the order they were added.
func (s *Store) ListBoardCards(boardID string) ([]protocol.BoardCard, error) {
	return queryJSON[protocol.BoardCard](s, `SELECT data FROM board_cards WHERE board_id = ? ORDER BY created_at ASC, rowid ASC`, boardID)
}

// BoardCardsForSession returns the cards a session runs.
func (s *Store) BoardCardsForSession(sessionID string) ([]protocol.BoardCard, error) {
	if sessionID == "" {
		return nil, nil
	}
	return queryJSON[protocol.BoardCard](s, `SELECT data FROM board_cards WHERE session_id = ? ORDER BY created_at ASC, rowid ASC`, sessionID)
}

// DeleteBoardCard deletes one card.
func (s *Store) DeleteBoardCard(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM board_cards WHERE id = ?`, id)
	return err
}

// queryJSON decodes the JSON data column of every row q returns.
func queryJSON[T any](s *Store, q string, args ...any) ([]T, error) {
	rows, err := s.roDB().Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	var raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var v T
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
