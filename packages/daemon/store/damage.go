//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"log"
	"unsafe"
)

// UnreadableRow is a project, workspace or session whose record does not parse. The lists leave it out and the database keeps it as it is. Its columns still say what it belongs to, so that cleanup does not take it for one that does not exist.
type UnreadableRow struct {
	ID string
	// ParentID is the project of a workspace or the workspace of a session.
	ParentID string
	// Cwd is the directory of the project, workspace or session.
	Cwd string
}

// tellUnreadable logs a row that a list leaves out. The lists are read all the time; once per row is enough.
func (s *Store) tellUnreadable(table, id string, err error) {
	if _, told := s.toldUnreadable.LoadOrStore(table+"/"+id, true); !told {
		log.Printf("store: left out %s %s, whose record cannot be read: %v", table, id, err)
	}
}

// stringBytes returns a read-only byte slice view of s with zero allocation.
// The caller must not mutate the returned slice and s must remain live while it is used.
func stringBytes(s string) []byte {
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

// scanRecords reads rows of id, parent, directory and JSON record from table, setting aside those whose record does not parse.
func scanRecords[T any](s *Store, table string, rows *sql.Rows) ([]T, []UnreadableRow, error) {
	defer rows.Close()
	var out []T
	var unreadable []UnreadableRow
	var raw string
	for rows.Next() {
		var row UnreadableRow
		if err := rows.Scan(&row.ID, &row.ParentID, &row.Cwd, &raw); err != nil {
			return nil, nil, err
		}
		if out == nil {
			out = make([]T, 0, 16)
		}
		var zero T
		out = append(out, zero)
		if err := json.Unmarshal(stringBytes(raw), &out[len(out)-1]); err != nil {
			out = out[:len(out)-1]
			s.tellUnreadable(table, row.ID, err)
			unreadable = append(unreadable, row)
			continue
		}
	}
	return out, unreadable, rows.Err()
}
