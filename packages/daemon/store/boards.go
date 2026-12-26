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
	pb, raw, err := encodePooledJSON(&b)
	if err != nil {
		return b, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertBoard != nil {
		_, err = s.stmts.upsertBoard.Exec(b.ID, b.ProjectID, bytesToString(raw), b.CreatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO boards(id, project_id, data, created_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, data=excluded.data
		`, b.ID, b.ProjectID, bytesToString(raw), b.CreatedAt.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.setBoard(b)
	}
	return b, err
}

// GetBoard returns one board by ID.
func (s *Store) GetBoard(id string) (protocol.Board, bool, error) {
	var gen uint64
	if s.cache != nil {
		if b, ok, g := s.cache.getBoard(id); ok {
			return b, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw []byte
		err error
	)
	if s.stmts != nil && s.stmts.getBoard != nil {
		err = s.stmts.getBoard.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM boards WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Board{}, false, nil
	}
	if err != nil {
		return protocol.Board{}, false, err
	}
	var b protocol.Board
	if err := json.Unmarshal(raw, &b); err != nil {
		return b, true, err
	}
	if s.cache != nil {
		s.cache.cacheBoardRead(gen, b)
	}
	return b, true, nil
}

// ListBoards returns a project's boards, or every board when projectID is empty, oldest first.
func (s *Store) ListBoards(projectID string) ([]protocol.Board, error) {
	var gen uint64
	if s.cache != nil {
		if list, ok, g := s.cache.getBoardList(projectID); ok {
			return list, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if projectID != "" {
		if s.stmts != nil && s.stmts.listBoardsByProject != nil {
			rows, err = s.stmts.listBoardsByProject.Query(projectID)
		} else {
			rows, err = s.roDB().Query(`SELECT id, data FROM boards WHERE project_id = ? ORDER BY created_at ASC, rowid ASC`, projectID)
		}
	} else {
		if s.stmts != nil && s.stmts.listBoardsAll != nil {
			rows, err = s.stmts.listBoardsAll.Query()
		} else {
			rows, err = s.roDB().Query(`SELECT id, data FROM boards ORDER BY created_at ASC, rowid ASC`)
		}
	}
	if err != nil {
		return nil, err
	}
	list, err := scanJSONRows[protocol.Board](s, "boards", rows)
	if err == nil && s.cache != nil {
		s.cache.setBoardList(projectID, gen, list)
	}
	return list, err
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
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteBoard(id)
	}
	return nil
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
	pb, raw, err := encodePooledJSON(&c)
	if err != nil {
		return c, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertBoardCard != nil {
		_, err = s.stmts.upsertBoardCard.Exec(c.ID, c.BoardID, c.SessionID, bytesToString(raw), c.CreatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO board_cards(id, board_id, session_id, data, created_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET board_id=excluded.board_id, session_id=excluded.session_id, data=excluded.data
		`, c.ID, c.BoardID, c.SessionID, bytesToString(raw), c.CreatedAt.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.setBoardCard(c)
	}
	return c, err
}

// GetBoardCard returns one card by ID.
func (s *Store) GetBoardCard(id string) (protocol.BoardCard, bool, error) {
	var gen uint64
	if s.cache != nil {
		if c, ok, g := s.cache.getBoardCard(id); ok {
			return c, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw []byte
		err error
	)
	if s.stmts != nil && s.stmts.getBoardCard != nil {
		err = s.stmts.getBoardCard.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM board_cards WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BoardCard{}, false, nil
	}
	if err != nil {
		return protocol.BoardCard{}, false, err
	}
	var c protocol.BoardCard
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, true, err
	}
	if s.cache != nil {
		s.cache.cacheBoardCardRead(gen, c)
	}
	return c, true, nil
}

// ListBoardCards returns a board's cards in the order they were added.
func (s *Store) ListBoardCards(boardID string) ([]protocol.BoardCard, error) {
	var gen uint64
	if s.cache != nil {
		if cards, ok, g := s.cache.getBoardCardsByBoard(boardID); ok {
			return cards, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listBoardCards != nil {
		rows, err = s.stmts.listBoardCards.Query(boardID)
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM board_cards WHERE board_id = ? ORDER BY created_at ASC, rowid ASC`, boardID)
	}
	if err != nil {
		return nil, err
	}
	cards, err := scanJSONRows[protocol.BoardCard](s, "board_cards", rows)
	if err == nil && s.cache != nil {
		s.cache.setBoardCardsByBoard(boardID, gen, cards)
	}
	return cards, err
}

// BoardCardsForSession returns the cards a session runs.
func (s *Store) BoardCardsForSession(sessionID string) ([]protocol.BoardCard, error) {
	if sessionID == "" {
		return nil, nil
	}
	var gen uint64
	if s.cache != nil {
		if cards, ok, g := s.cache.getBoardCardsBySession(sessionID); ok {
			return cards, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.boardCardsForSession != nil {
		rows, err = s.stmts.boardCardsForSession.Query(sessionID)
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM board_cards WHERE session_id = ? ORDER BY created_at ASC, rowid ASC`, sessionID)
	}
	if err != nil {
		return nil, err
	}
	cards, err := scanJSONRows[protocol.BoardCard](s, "board_cards", rows)
	if err == nil && s.cache != nil {
		s.cache.setBoardCardsBySession(sessionID, gen, cards)
	}
	return cards, err
}

// DeleteBoardCard deletes one card.
func (s *Store) DeleteBoardCard(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM board_cards WHERE id = ?`, id)
	if err == nil && s.cache != nil {
		s.cache.deleteBoardCard(id)
	}
	return err
}

// scanJSONRows decodes the JSON records of rows of id and data from table, without those that do not parse, and closes rows.
func scanJSONRows[T any](s *Store, table string, rows *sql.Rows) ([]T, error) {
	defer rows.Close()
	var out []T
	var id string
	var raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var v T
		if err := json.Unmarshal(raw, &v); err != nil {
			s.tellUnreadable(table, id, err)
			continue
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// queryJSON decodes the JSON records of the rows of id and data that q returns from table, like scanJSONRows.
func queryJSON[T any](s *Store, table, q string, args ...any) ([]T, error) {
	rows, err := s.roDB().Query(q, args...)
	if err != nil {
		return nil, err
	}
	return scanJSONRows[T](s, table, rows)
}
