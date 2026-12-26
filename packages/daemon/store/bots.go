//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (s *Store) migrateBots() error {
	schema := `
CREATE TABLE IF NOT EXISTS bots (
	id TEXT PRIMARY KEY,
	handle TEXT NOT NULL UNIQUE,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS studio_accounts (
    id TEXT PRIMARY KEY,
    data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS studio_reports (
    id TEXT PRIMARY KEY,
    data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS studio_employees (
	id TEXT PRIMARY KEY,
	room TEXT NOT NULL,
	seat INTEGER NOT NULL,
	data TEXT NOT NULL,
	UNIQUE(room, seat)
);

CREATE TABLE IF NOT EXISTS bot_items (
	id TEXT PRIMARY KEY,
	bot_id TEXT NOT NULL,
	group_id TEXT NOT NULL DEFAULT '',
	number INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bot_items_bot ON bot_items(bot_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_items_group ON bot_items(group_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_items_bot_status ON bot_items(bot_id, status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_items_bot_number ON bot_items(bot_id, number DESC);

CREATE TABLE IF NOT EXISTS bot_groups (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS bot_group_messages (
	id TEXT PRIMARY KEY,
	group_id TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bot_group_msgs ON bot_group_messages(group_id, created_at ASC);

CREATE TABLE IF NOT EXISTS bot_suggestions (
	id TEXT PRIMARY KEY,
	bot_id TEXT NOT NULL,
	status TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bot_suggestions_bot ON bot_suggestions(bot_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_suggestions_bot_status ON bot_suggestions(bot_id, status, updated_at DESC);

CREATE TABLE IF NOT EXISTS bot_access_rules (
	id TEXT PRIMARY KEY,
	bot_id TEXT NOT NULL,
	source TEXT NOT NULL,
	principal TEXT NOT NULL,
	data TEXT NOT NULL,
	added_at INTEGER NOT NULL,
	UNIQUE(bot_id, source, principal)
);
CREATE INDEX IF NOT EXISTS idx_bot_access_bot ON bot_access_rules(bot_id);

CREATE TABLE IF NOT EXISTS bot_connectors (
	id TEXT PRIMARY KEY,
	bot_id TEXT NOT NULL,
	kind TEXT NOT NULL,
	webhook_secret TEXT NOT NULL DEFAULT '',
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bot_connectors_bot ON bot_connectors(bot_id);
`
	_, err := s.db.Exec(schema)
	return err
}

// --- Bots ---

func (s *Store) SaveBot(b protocol.Bot) (protocol.Bot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveBotLocked(b)
}

// UpdateBot applies change to the stored bot and saves it in one step, so a caller that read the bot earlier cannot write its old copy over what others saved since. It reports false when the bot no longer exists.
func (s *Store) UpdateBot(id string, change func(*protocol.Bot)) (protocol.Bot, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok, err := s.getBot(s.db, id)
	if err != nil || !ok {
		return protocol.Bot{}, false, err
	}
	change(&b)
	saved, err := s.saveBotLocked(b)
	return saved, true, err
}

func (s *Store) saveBotLocked(b protocol.Bot) (protocol.Bot, error) {
	now := time.Now().UTC()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = now
	}
	b.UpdatedAt = now
	pb, raw, err := encodePooledJSON(&b)
	if err != nil {
		return b, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertBot != nil {
		_, err = s.stmts.upsertBot.Exec(b.ID, b.Handle, bytesToString(raw), now.UnixNano())
	} else {
		_, err = s.db.Exec(
			`INSERT INTO bots(id, handle, data, updated_at) VALUES(?,?,?,?)
			 ON CONFLICT(id) DO UPDATE SET handle=excluded.handle, data=excluded.data, updated_at=excluded.updated_at`,
			b.ID, b.Handle, bytesToString(raw), now.UnixNano(),
		)
	}
	if err == nil && s.cache != nil {
		s.cache.setBot(b)
	}
	return b, err
}

func (s *Store) GetBot(idOrHandle string) (protocol.Bot, bool, error) {
	return s.getBot(s.roDB(), idOrHandle)
}

func (s *Store) getBot(db *sql.DB, idOrHandle string) (protocol.Bot, bool, error) {
	var (
		botGen   uint64
		countGen uint64
	)
	if s.cache != nil {
		b, hasBot, hasCounts, bg, cg := s.cache.getBot(idOrHandle)
		if hasBot && hasCounts {
			return b, true, nil
		}
		if hasBot {
			s.populateBotCounts(db, &b)
			s.cache.cacheBotCounts(cg, b.ID, botCounts{
				needsYou:        b.NeedsYouCount,
				openItems:       b.OpenItemsCount,
				openSuggestions: b.OpenSuggestions,
			})
			return b, true, nil
		}
		botGen, countGen = bg, cg
	}
	var (
		raw []byte
		err error
	)
	q := strings.TrimSpace(idOrHandle)
	norm := protocol.NormalizeBotHandle(q)
	if db == s.roDB() && s.stmts != nil && s.stmts.getBot != nil {
		err = s.stmts.getBot.QueryRow(q, norm).Scan(&raw)
	} else {
		err = db.QueryRow(`SELECT data FROM bots WHERE id = ? OR handle = ? LIMIT 1`, q, norm).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Bot{}, false, nil
	}
	if err != nil {
		return protocol.Bot{}, false, err
	}
	var b protocol.Bot
	if err := json.Unmarshal(raw, &b); err != nil {
		return protocol.Bot{}, false, err
	}
	s.populateBotCounts(db, &b)
	if s.cache != nil {
		s.cache.cacheBotRead(botGen, countGen, b, botCounts{
			needsYou:        b.NeedsYouCount,
			openItems:       b.OpenItemsCount,
			openSuggestions: b.OpenSuggestions,
		})
	}
	return b, true, nil
}

func (s *Store) ListBots() ([]protocol.Bot, error) {
	var (
		botGen   uint64
		countGen uint64
	)
	if s.cache != nil {
		if list, ok, bg, cg := s.cache.getBotList(); ok {
			return list, nil
		} else {
			botGen, countGen = bg, cg
		}
	}
	db := s.roDB()
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listBots != nil {
		rows, err = s.stmts.listBots.Query()
	} else {
		rows, err = db.Query(`SELECT data FROM bots ORDER BY updated_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.Bot, 0, 16)
	var raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var b protocol.Bot
		if err := json.Unmarshal(raw, &b); err != nil {
			continue
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		if s.cache != nil {
			s.cache.setBotList(botGen, countGen, out)
		}
		return out, nil
	}
	// Populate all bot item & suggestion counts in two covering-index GROUP BY queries instead of 3*N queries.
	type itemCounts struct{ needs, open int }
	itemsByBot := make(map[string]itemCounts, len(out))
	var itemRows *sql.Rows
	if s.stmts != nil && s.stmts.listBotItemCounts != nil {
		itemRows, err = s.stmts.listBotItemCounts.Query()
	} else {
		itemRows, err = db.Query(`SELECT bot_id, SUM(CASE WHEN status = 'needs_you' THEN 1 ELSE 0 END), COUNT(*) FROM bot_items WHERE status != 'closed' GROUP BY bot_id`)
	}
	if err == nil {
		for itemRows.Next() {
			var botID string
			var c itemCounts
			if itemRows.Scan(&botID, &c.needs, &c.open) == nil {
				itemsByBot[botID] = c
			}
		}
		itemRows.Close()
	}
	sugByBot := make(map[string]int, len(out))
	var sugRows *sql.Rows
	if s.stmts != nil && s.stmts.listBotSuggestionCounts != nil {
		sugRows, err = s.stmts.listBotSuggestionCounts.Query()
	} else {
		sugRows, err = db.Query(`SELECT bot_id, COUNT(*) FROM bot_suggestions WHERE status = 'open' GROUP BY bot_id`)
	}
	if err == nil {
		for sugRows.Next() {
			var botID string
			var cnt int
			if sugRows.Scan(&botID, &cnt) == nil {
				sugByBot[botID] = cnt
			}
		}
		sugRows.Close()
	}
	for i := range out {
		c := itemsByBot[out[i].ID]
		out[i].NeedsYouCount = c.needs
		out[i].OpenItemsCount = c.open
		out[i].OpenSuggestions = sugByBot[out[i].ID]
	}
	if s.cache != nil {
		s.cache.setBotList(botGen, countGen, out)
	}
	return out, nil
}

func (s *Store) populateBotCounts(db *sql.DB, b *protocol.Bot) {
	var needs, openItems, openSug int
	if db == s.roDB() && s.stmts != nil && s.stmts.botItemCountsByBot != nil && s.stmts.botSugCountByBot != nil {
		_ = s.stmts.botItemCountsByBot.QueryRow(b.ID).Scan(&needs, &openItems)
		_ = s.stmts.botSugCountByBot.QueryRow(b.ID).Scan(&openSug)
	} else {
		_ = db.QueryRow(
			`SELECT COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0), COUNT(*) FROM bot_items WHERE bot_id = ? AND status != ?`,
			string(protocol.BotItemNeedsYou), b.ID, string(protocol.BotItemClosed),
		).Scan(&needs, &openItems)
		_ = db.QueryRow(`SELECT COUNT(*) FROM bot_suggestions WHERE bot_id = ? AND status = ?`, b.ID, string(protocol.BotSuggestionOpen)).Scan(&openSug)
	}
	b.NeedsYouCount = needs
	b.OpenItemsCount = openItems
	b.OpenSuggestions = openSug
}

func (s *Store) DeleteBot(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range []string{
		`DELETE FROM studio_employees WHERE id = ? AND seat = 0`,
		`DELETE FROM bot_items WHERE bot_id = ?`,
		`DELETE FROM bot_suggestions WHERE bot_id = ?`,
		`DELETE FROM bot_access_rules WHERE bot_id = ?`,
		`DELETE FROM bot_connectors WHERE bot_id = ?`,
		`DELETE FROM bots WHERE id = ?`,
	} {
		if _, err := tx.Exec(stmt, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteBot(id)
	}
	return nil
}

// --- Bot Items ---

func (s *Store) SaveBotItem(item protocol.BotItem) (protocol.BotItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, err := s.saveBotItem(item, nil)
	if err == nil && s.cache != nil {
		s.cache.afterSaveBotItem(saved.BotID, saved.Number)
	}
	return saved, err
}

// SaveStudioCycle publishes all dependencies atomically before any manager can claim work.
func (s *Store) SaveStudioCycle(items []protocol.BotItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, it := range items {
		if items[i], err = s.saveBotItem(it, tx); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		for _, it := range items {
			s.cache.setBotItemMaxNum(it.BotID, it.Number)
		}
		s.cache.invalidateBotItems()
	}
	return nil
}

// SaveStudioRevision replaces a pending review and opens its successor in one transaction. A concurrent decision invalidates the observed version.
func (s *Store) SaveStudioRevision(prior, next protocol.BotItem) (protocol.BotItem, protocol.BotItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return prior, next, err
	}
	defer tx.Rollback()
	var stamp int64
	if err := tx.QueryRow("SELECT updated_at FROM bot_items WHERE id=? AND status=?", prior.ID, protocol.BotItemNeedsYou).Scan(&stamp); err != nil {
		return prior, next, err
	}
	if stamp != prior.UpdatedAt.UnixNano() || prior.Studio == nil || prior.Studio.Phase != "review" {
		return prior, next, errors.New("the delivery changed during review")
	}
	m := *prior.Studio
	m.Phase = "returned"
	prior.Studio, prior.Status = &m, protocol.BotItemClosed
	if prior, err = s.saveBotItem(prior, tx); err != nil {
		return prior, next, err
	}
	if next, err = s.saveBotItem(next, tx); err != nil {
		return prior, next, err
	}
	if err := tx.Commit(); err != nil {
		return prior, next, err
	}
	if s.cache != nil {
		s.cache.setBotItemMaxNum(prior.BotID, prior.Number)
		s.cache.setBotItemMaxNum(next.BotID, next.Number)
		s.cache.invalidateBotItems()
	}
	return prior, next, nil
}

func (s *Store) saveBotItem(item protocol.BotItem, tx *sql.Tx) (protocol.BotItem, error) {
	now := time.Now().UTC()
	if item.CreatedAt.IsZero() {
		item.CreatedAt = now
	}
	item.UpdatedAt = now
	if item.Number <= 0 {
		var maxNum int
		var cached bool
		if tx == nil && s.cache != nil {
			maxNum, cached = s.cache.getBotItemMaxNum(item.BotID)
		}
		if !cached {
			var err error
			if tx != nil {
				if s.stmts != nil && s.stmts.maxBotItemNum != nil {
					st := tx.Stmt(s.stmts.maxBotItemNum)
					err = st.QueryRow(item.BotID).Scan(&maxNum)
					_ = st.Close()
				} else {
					err = tx.QueryRow(`SELECT COALESCE(MAX(number), 0) FROM bot_items WHERE bot_id = ?`, item.BotID).Scan(&maxNum)
				}
			} else if s.stmts != nil && s.stmts.maxBotItemNum != nil {
				err = s.stmts.maxBotItemNum.QueryRow(item.BotID).Scan(&maxNum)
			} else {
				err = s.db.QueryRow(`SELECT COALESCE(MAX(number), 0) FROM bot_items WHERE bot_id = ?`, item.BotID).Scan(&maxNum)
			}
			if err != nil {
				return item, err
			}
		}
		item.Number = maxNum + 1
	}
	pb, raw, err := encodePooledJSON(&item)
	if err != nil {
		return item, err
	}
	defer putPooledJSON(pb)
	rawStr := bytesToString(raw)
	if tx != nil {
		if s.stmts != nil && s.stmts.upsertBotItem != nil {
			st := tx.Stmt(s.stmts.upsertBotItem)
			_, err = st.Exec(item.ID, item.BotID, item.GroupID, item.Number, string(item.Status), rawStr, now.UnixNano())
			_ = st.Close()
		} else {
			_, err = tx.Exec(
				`INSERT INTO bot_items(id, bot_id, group_id, number, status, data, updated_at) VALUES(?,?,?,?,?,?,?)
				 ON CONFLICT(id) DO UPDATE SET bot_id=excluded.bot_id, group_id=excluded.group_id, number=excluded.number, status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`,
				item.ID, item.BotID, item.GroupID, item.Number, string(item.Status), rawStr, now.UnixNano(),
			)
		}
	} else if s.stmts != nil && s.stmts.upsertBotItem != nil {
		_, err = s.stmts.upsertBotItem.Exec(item.ID, item.BotID, item.GroupID, item.Number, string(item.Status), rawStr, now.UnixNano())
	} else {
		_, err = s.db.Exec(
			`INSERT INTO bot_items(id, bot_id, group_id, number, status, data, updated_at) VALUES(?,?,?,?,?,?,?)
			 ON CONFLICT(id) DO UPDATE SET bot_id=excluded.bot_id, group_id=excluded.group_id, number=excluded.number, status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`,
			item.ID, item.BotID, item.GroupID, item.Number, string(item.Status), rawStr, now.UnixNano(),
		)
	}
	return item, err
}

func (s *Store) GetBotItem(id string) (protocol.BotItem, bool, error) {
	return s.getBotItem(s.roDB(), id)
}

// UpdateBotItem conditionally updates the latest saved item. The callback runs under the store lock and must not call the store.
func (s *Store) UpdateBotItem(id string, change func(*protocol.BotItem) bool) (protocol.BotItem, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok, err := s.getBotItem(s.db, id)
	if err != nil || !ok || !change(&item) {
		return item, false, err
	}
	saved, err := s.saveBotItem(item, nil)
	if err == nil && s.cache != nil {
		s.cache.afterSaveBotItem(saved.BotID, saved.Number)
	}
	return saved, err == nil, err
}

func (s *Store) getBotItem(db *sql.DB, id string) (protocol.BotItem, bool, error) {
	var gen uint64
	if s.cache != nil {
		if entry, ok, g := s.cache.getBotItem(id); ok {
			if entry.hasRaw {
				var item protocol.BotItem
				if err := json.Unmarshal(entry.raw, &item); err != nil {
					return protocol.BotItem{}, false, err
				}
				return item, true, nil
			}
			return entry.item, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw []byte
		err error
	)
	if db == s.roDB() && s.stmts != nil && s.stmts.getBotItem != nil {
		err = s.stmts.getBotItem.QueryRow(id).Scan(&raw)
	} else {
		err = db.QueryRow(`SELECT data FROM bot_items WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BotItem{}, false, nil
	}
	if err != nil {
		return protocol.BotItem{}, false, err
	}
	var item protocol.BotItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return protocol.BotItem{}, false, err
	}
	if s.cache != nil {
		s.cache.cacheBotItemRead(gen, item, raw)
	}
	return item, true, nil
}

func (s *Store) ListBotItems(req protocol.BotItemListRequest) ([]protocol.BotItem, error) {
	var gen uint64
	if s.cache != nil {
		if out, rawByIdx, ok, g := s.cache.getBotItemList(req); ok {
			if rawByIdx != nil {
				for i, raw := range rawByIdx {
					if raw != nil {
						if err := json.Unmarshal(raw, &out[i]); err != nil {
							return nil, err
						}
					}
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
	if req.BotID != "" && req.GroupID == "" && req.Status == "" && !req.IncludeClosed && s.stmts != nil && s.stmts.listBotItemsByBotOpen != nil {
		rows, err = s.stmts.listBotItemsByBotOpen.Query(req.BotID)
	} else {
		var (
			clauses []string
			args    []any
		)
		if req.BotID != "" {
			clauses = append(clauses, "bot_id = ?")
			args = append(args, req.BotID)
		}
		if req.GroupID != "" {
			clauses = append(clauses, "group_id = ?")
			args = append(args, req.GroupID)
		}
		if req.Status != "" {
			clauses = append(clauses, "status = ?")
			args = append(args, string(req.Status))
		} else if !req.IncludeClosed {
			clauses = append(clauses, "status != ?")
			args = append(args, string(protocol.BotItemClosed))
		}
		query := `SELECT data FROM bot_items`
		if len(clauses) > 0 {
			query += ` WHERE ` + strings.Join(clauses, " AND ")
		}
		query += ` ORDER BY CASE status WHEN 'needs_you' THEN 0 WHEN 'in_progress' THEN 1 WHEN 'waiting' THEN 2 WHEN 'planned' THEN 3 ELSE 4 END, updated_at DESC`
		rows, err = s.roDB().Query(query, args...)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotItem, 0, 32)
	var cached []cachedBotItem
	var raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var item protocol.BotItem
		if err := json.Unmarshal(raw, &item); err != nil {
			continue
		}
		out = append(out, item)
		if s.cache != nil {
			cached = append(cached, makeCachedBotItem(item, raw))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setBotItemList(req, gen, cached)
	}
	return out, nil
}

func (s *Store) DeleteBotItem(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM bot_items WHERE id = ?`, id); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.invalidateBotItemMaxNum("")
		s.cache.invalidateBotItems()
	}
	return nil
}

// --- Bot Suggestions (Look Around) ---

func (s *Store) SaveBotSuggestion(sug protocol.BotSuggestion) (protocol.BotSuggestion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if sug.CreatedAt.IsZero() {
		sug.CreatedAt = now
	}
	sug.UpdatedAt = now
	pb, raw, err := encodePooledJSON(&sug)
	if err != nil {
		return sug, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertBotSuggestion != nil {
		_, err = s.stmts.upsertBotSuggestion.Exec(sug.ID, sug.BotID, string(sug.Status), bytesToString(raw), now.UnixNano())
	} else {
		_, err = s.db.Exec(
			`INSERT INTO bot_suggestions(id, bot_id, status, data, updated_at) VALUES(?,?,?,?,?)
			 ON CONFLICT(id) DO UPDATE SET status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`,
			sug.ID, sug.BotID, string(sug.Status), bytesToString(raw), now.UnixNano(),
		)
	}
	if err == nil && s.cache != nil {
		s.cache.setBotSuggestion(sug)
	}
	return sug, err
}

func (s *Store) GetBotSuggestion(id string) (protocol.BotSuggestion, bool, error) {
	var gen uint64
	if s.cache != nil {
		if sug, ok, g := s.cache.getBotSuggestion(id); ok {
			return sug, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw []byte
		err error
	)
	if s.stmts != nil && s.stmts.getBotSuggestion != nil {
		err = s.stmts.getBotSuggestion.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM bot_suggestions WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BotSuggestion{}, false, nil
	}
	if err != nil {
		return protocol.BotSuggestion{}, false, err
	}
	var sug protocol.BotSuggestion
	if err := json.Unmarshal(raw, &sug); err != nil {
		return protocol.BotSuggestion{}, false, err
	}
	if s.cache != nil {
		s.cache.cacheBotSuggestionRead(gen, sug)
	}
	return sug, true, nil
}

func (s *Store) ListBotSuggestions(botID string, includeResolved bool) ([]protocol.BotSuggestion, error) {
	var gen uint64
	if s.cache != nil {
		if list, ok, g := s.cache.getBotSuggestionList(botID, includeResolved); ok {
			return list, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if includeResolved {
		if s.stmts != nil && s.stmts.listBotSugsAll != nil {
			rows, err = s.stmts.listBotSugsAll.Query(botID)
		} else {
			rows, err = s.roDB().Query(`SELECT data FROM bot_suggestions WHERE bot_id = ? ORDER BY updated_at DESC`, botID)
		}
	} else {
		if s.stmts != nil && s.stmts.listBotSugsOpen != nil {
			rows, err = s.stmts.listBotSugsOpen.Query(botID)
		} else {
			rows, err = s.roDB().Query(`SELECT data FROM bot_suggestions WHERE bot_id = ? AND status = ? ORDER BY updated_at DESC`, botID, string(protocol.BotSuggestionOpen))
		}
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotSuggestion, 0)
	var raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var sug protocol.BotSuggestion
		if err := json.Unmarshal(raw, &sug); err != nil {
			continue
		}
		out = append(out, sug)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setBotSuggestionList(botID, includeResolved, gen, out)
	}
	return out, nil
}

// --- Bot Groups ---

func (s *Store) SaveBotGroup(g protocol.BotGroup) (protocol.BotGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveBotGroupLocked(g)
}

// UpdateBotGroup changes the stored group under the write lock, so concurrent changes of different fields all survive; it reports false when the group does not exist.
func (s *Store) UpdateBotGroup(id string, change func(*protocol.BotGroup)) (protocol.BotGroup, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok, err := s.getBotGroup(s.db, id)
	if err != nil || !ok {
		return protocol.BotGroup{}, false, err
	}
	change(&g)
	saved, err := s.saveBotGroupLocked(g)
	return saved, true, err
}

func (s *Store) saveBotGroupLocked(g protocol.BotGroup) (protocol.BotGroup, error) {
	now := time.Now().UTC()
	if g.CreatedAt.IsZero() {
		g.CreatedAt = now
	}
	g.UpdatedAt = now
	raw, err := json.Marshal(g)
	if err != nil {
		return g, err
	}
	_, err = s.db.Exec(
		`INSERT INTO bot_groups(id, name, data, updated_at) VALUES(?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, data=excluded.data, updated_at=excluded.updated_at`,
		g.ID, g.Name, string(raw), now.UnixNano(),
	)
	return g, err
}

func (s *Store) GetBotGroup(id string) (protocol.BotGroup, bool, error) {
	return s.getBotGroup(s.roDB(), id)
}

func (s *Store) getBotGroup(db *sql.DB, id string) (protocol.BotGroup, bool, error) {
	var raw []byte
	err := db.QueryRow(`SELECT data FROM bot_groups WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BotGroup{}, false, nil
	}
	if err != nil {
		return protocol.BotGroup{}, false, err
	}
	var g protocol.BotGroup
	if err := json.Unmarshal(raw, &g); err != nil {
		return protocol.BotGroup{}, false, err
	}
	return g, true, nil
}

func (s *Store) ListBotGroups() ([]protocol.BotGroup, error) {
	rows, err := s.roDB().Query(`SELECT data FROM bot_groups ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotGroup, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var g protocol.BotGroup
		if err := json.Unmarshal(raw, &g); err != nil {
			continue
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) DeleteBotGroup(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM bot_group_messages WHERE group_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM bot_groups WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AppendBotGroupMessage(msg protocol.BotGroupMessage) (protocol.BotGroupMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = time.Now().UTC()
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return msg, err
	}
	_, err = s.db.Exec(
		`INSERT INTO bot_group_messages(id, group_id, data, created_at) VALUES(?,?,?,?)`,
		msg.ID, msg.GroupID, string(raw), msg.CreatedAt.UnixNano(),
	)
	return msg, err
}

func (s *Store) ListBotGroupMessages(groupID string, limit int) ([]protocol.BotGroupMessage, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.roDB().Query(
		`SELECT data FROM (SELECT data, created_at FROM bot_group_messages WHERE group_id = ? ORDER BY created_at DESC LIMIT ?) ORDER BY created_at ASC`,
		groupID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotGroupMessage, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var m protocol.BotGroupMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetBotGroupMessage(id string) (protocol.BotGroupMessage, bool, error) {
	var raw []byte
	err := s.roDB().QueryRow(`SELECT data FROM bot_group_messages WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BotGroupMessage{}, false, nil
	}
	if err != nil {
		return protocol.BotGroupMessage{}, false, err
	}
	var m protocol.BotGroupMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return protocol.BotGroupMessage{}, false, err
	}
	return m, true, nil
}

func (s *Store) ClearBotGroupMessages(groupID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM bot_group_messages WHERE group_id = ?`, groupID)
	return err
}

// --- Bot Access Control (Who Can Ask) ---

func (s *Store) SaveBotAccessRule(rule protocol.BotAccessRule) (protocol.BotAccessRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rule.AddedAt.IsZero() {
		rule.AddedAt = time.Now().UTC()
	}
	raw, err := json.Marshal(rule)
	if err != nil {
		return rule, err
	}
	_, err = s.db.Exec(
		`INSERT INTO bot_access_rules(id, bot_id, source, principal, data, added_at) VALUES(?,?,?,?,?,?)
		 ON CONFLICT(bot_id, source, principal) DO UPDATE SET id=excluded.id, data=excluded.data, added_at=excluded.added_at`,
		rule.ID, rule.BotID, string(rule.Source), strings.ToLower(strings.TrimSpace(rule.Principal)), string(raw), rule.AddedAt.UnixNano(),
	)
	return rule, err
}

func (s *Store) ListBotAccessRules(botID string) ([]protocol.BotAccessRule, error) {
	rows, err := s.roDB().Query(`SELECT data FROM bot_access_rules WHERE bot_id = ? ORDER BY added_at ASC`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotAccessRule, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r protocol.BotAccessRule
		if err := json.Unmarshal(raw, &r); err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteBotAccessRule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Rules added again by earlier versions carry their new id in data only.
	res, err := s.db.Exec(`DELETE FROM bot_access_rules WHERE id = ?1 OR json_extract(data, '$.id') = ?1`, id)
	return deleted(res, err, "access rule", id)
}

func (s *Store) ClearBotAccessRules(botID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM bot_access_rules WHERE bot_id = ?`, botID)
	return err
}

// --- Bot Connectors ---

func (s *Store) SaveBotConnector(conn protocol.BotConnector, webhookSecret string) (protocol.BotConnector, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	conn.UpdatedAt = now
	raw, err := json.Marshal(conn)
	if err != nil {
		return conn, err
	}
	if webhookSecret != "" {
		_, err = s.db.Exec(
			`INSERT INTO bot_connectors(id, bot_id, kind, webhook_secret, data, updated_at) VALUES(?,?,?,?,?,?)
			 ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, webhook_secret=excluded.webhook_secret, data=excluded.data, updated_at=excluded.updated_at`,
			conn.ID, conn.BotID, string(conn.Kind), webhookSecret, string(raw), now.UnixNano(),
		)
	} else {
		_, err = s.db.Exec(
			`INSERT INTO bot_connectors(id, bot_id, kind, webhook_secret, data, updated_at) VALUES(?,?,?,'',?,?)
			 ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, data=excluded.data, updated_at=excluded.updated_at`,
			conn.ID, conn.BotID, string(conn.Kind), string(raw), now.UnixNano(),
		)
	}
	return conn, err
}

func (s *Store) GetBotConnector(id string) (protocol.BotConnector, string, bool, error) {
	var raw []byte
	var secret string
	err := s.roDB().QueryRow(`SELECT data, webhook_secret FROM bot_connectors WHERE id = ?`, id).Scan(&raw, &secret)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.BotConnector{}, "", false, nil
	}
	if err != nil {
		return protocol.BotConnector{}, "", false, err
	}
	var c protocol.BotConnector
	if err := json.Unmarshal(raw, &c); err != nil {
		return protocol.BotConnector{}, "", false, err
	}
	return c, secret, true, nil
}

func (s *Store) ListBotConnectors(botID string) ([]protocol.BotConnector, error) {
	rows, err := s.roDB().Query(`SELECT data FROM bot_connectors WHERE bot_id = ? ORDER BY updated_at DESC`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.BotConnector, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var c protocol.BotConnector
		if err := json.Unmarshal(raw, &c); err != nil {
			continue
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) DeleteBotConnector(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM bot_connectors WHERE id = ?`, id)
	return deleted(res, err, "connector", id)
}

func (s *Store) SaveStudioReport(report protocol.StudioReport) error {
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	key := report.At.Format("2006-01-02") + "/" + map[string]string{"morning": "09", "evening": "18", "week": "19"}[report.Period]
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec("INSERT INTO studio_reports(id,data) VALUES(?,?) ON CONFLICT(id) DO NOTHING", key, string(raw))
	return err
}

func (s *Store) StudioReports() ([]protocol.StudioReport, error) {
	rows, err := s.roDB().Query("SELECT data FROM studio_reports ORDER BY id DESC LIMIT 16")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var reports []protocol.StudioReport
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r protocol.StudioReport
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		reports = append(reports, r)
	}
	return reports, rows.Err()
}

func (s *Store) StudioStaff() ([]protocol.StudioEmployee, error) {
	rows, err := s.roDB().Query("SELECT data FROM studio_employees ORDER BY room, seat")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var staff []protocol.StudioEmployee
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var employee protocol.StudioEmployee
		if err := json.Unmarshal(raw, &employee); err != nil {
			return nil, err
		}
		staff = append(staff, employee)
	}
	return staff, rows.Err()
}

func (s *Store) SaveStudioEmployee(employee protocol.StudioEmployee) error {
	return s.SaveStudioEmployees([]protocol.StudioEmployee{employee})
}

// SaveStudioEmployees commits a recruitment round as a single unit, even when departments share a hiring plan.
func (s *Store) SaveStudioEmployees(staff []protocol.StudioEmployee) error {
	if len(staff) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, employee := range staff {
		raw, err := json.Marshal(employee)
		if err != nil {
			return err
		}
		// The unique seat key includes the storey. Keep unqualified legacy keys for headquarters and the canonical room ID in the JSON payload.
		roomKey := employee.Room
		if employee.Upper {
			roomKey = strconv.Itoa(employee.Level+1) + "/" + roomKey
		}
		if _, err := tx.Exec("INSERT INTO studio_employees(id,room,seat,data) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET room=excluded.room, seat=excluded.seat, data=excluded.data", employee.ID, roomKey, employee.Seat, raw); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteStudioLead frees the head seat a bot holds. The bot itself and any specialist record stay.
func (s *Store) DeleteStudioLead(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM studio_employees WHERE id = ? AND seat = 0`, id)
	return err
}

// The Studio service serializes the read-modify-write sequence for these small account snapshots.
func (s *Store) StudioAccount(id string, out any) error {
	var data []byte
	err := s.roDB().QueryRow("SELECT data FROM studio_accounts WHERE id=?", id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func (s *Store) SaveStudioAccount(id string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec("INSERT INTO studio_accounts(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", id, string(data))
	return err
}
