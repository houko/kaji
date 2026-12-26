//go:build !js

package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
)

// Size is the room the database takes with its log, in bytes, and what parts of it hold.
type Size struct {
	Total         int64
	Conversations int64
	Search        int64
	// Unused is in pages that hold nothing, which Compact gives back.
	Unused int64
}

// conversationTables hold the sessions and what was said in them.
var conversationTables = map[string]bool{"sessions": true, "timeline_rows": true, "provider_subagent_rows": true, "session_files": true, "message_receipts": true}

// Size measures the database. An error with a Total means that only its parts are unknown, as when ctx ends before all pages were read.
func (s *Store) Size(ctx context.Context) (Size, error) {
	var size Size
	size.Total = s.FileSize()
	var page, unused int64
	for pragma, into := range map[string]*int64{"page_size": &page, "freelist_count": &unused} {
		if err := s.roDB().QueryRowContext(ctx, "PRAGMA "+pragma).Scan(into); err != nil {
			return size, err
		}
	}
	size.Unused = unused * page
	rows, err := s.roDB().QueryContext(ctx, `SELECT COALESCE(m.tbl_name, d.name), SUM(d.pgsize) FROM dbstat d LEFT JOIN sqlite_master m ON m.name = d.name WHERE d.aggregate = TRUE GROUP BY 1`)
	if err != nil {
		return size, err
	}
	defer rows.Close()
	var conversations, search int64
	for rows.Next() {
		var table string
		var bytes int64
		if err := rows.Scan(&table, &bytes); err != nil {
			return size, err
		}
		switch {
		case conversationTables[table]:
			conversations += bytes
		case strings.HasPrefix(table, "session_search_"):
			search += bytes
		}
	}
	if err := rows.Err(); err != nil {
		return size, err
	}
	size.Conversations, size.Search = conversations, search
	return size, nil
}

// FileSize is the size of the database with its log, 0 for one in memory.
func (s *Store) FileSize() int64 {
	path, ok := openStores.Load(s)
	if !ok {
		return 0
	}
	var size int64
	for _, suffix := range []string{"", "-wal"} {
		if info, err := os.Stat(path.(string) + suffix); err == nil {
			size += info.Size()
		}
	}
	return size
}

// ErrStillRead is Compact's refusal to wait any longer for whoever reads the database.
var ErrStillRead = errors.New("the database is tidy, but another program reads it, so its file becomes smaller only later")

// Compact writes the database anew without the pages that hold nothing. The search index names its texts by rowid, which VACUUM keeps for tables that have an index, as session_search_text and timeline_rows do. Everything that writes to it waits meanwhile. It needs free room for the database twice over: once for the new one and once for the log.
func (s *Store) Compact(ctx context.Context) error {
	if err := s.vacuum(ctx); err != nil {
		return err
	}
	// The new pages are in the log until a checkpoint, which readers can hold up for a moment.
	for try := range 4 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		var busy, log, done int64
		if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &done); err != nil {
			return err
		}
		if busy == 0 {
			return nil
		}
	}
	return ErrStillRead
}

func (s *Store) vacuum(ctx context.Context) error {
	// A transaction may take the connection anew for each of its statements, but it has the lock until its end.
	s.mu.Lock()
	defer s.mu.Unlock()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// The setting of the connection would build the new database in memory.
	if _, err := conn.ExecContext(ctx, `PRAGMA temp_store=FILE`); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA temp_store=MEMORY`)
	_, err = conn.ExecContext(ctx, `VACUUM`)
	return err
}
