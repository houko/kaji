//go:build !js

package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const rulesSchema = `
CREATE TABLE IF NOT EXISTS rules (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
`

func (s *Store) migrateRules() error {
	_, err := s.db.Exec(rulesSchema)
	return err
}

// ListRules returns every rule of the host, with those that were deleted, oldest first.
func (s *Store) ListRules() ([]protocol.StoredRule, error) {
	rows, err := s.roDB().Query(`SELECT id, project_id, '', data FROM rules ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	list, _, err := scanRecords[protocol.StoredRule](s, "rules", rows)
	return list, err
}

// SaveRule adds r or replaces an older version of it, and returns the rule as it is stored then, which is another one when the stored version is not older than r.
func (s *Store) SaveRule(r protocol.StoredRule) (protocol.StoredRule, error) {
	r.Body, r.Reason = strings.TrimSpace(r.Body), strings.TrimSpace(r.Reason)
	if r.ID == "" {
		return r, errors.New("a rule needs an ID")
	}
	if err := r.Validate(); err != nil {
		return r, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.ListRules()
	if err != nil {
		return r, err
	}
	i := slices.IndexFunc(list, func(o protocol.StoredRule) bool { return o.ID == r.ID })
	if i >= 0 && list[i].Version >= r.Version {
		return list[i], nil
	}
	if r.Deleted {
		r.Body, r.Reason, r.Source = "", "", ""
	} else if i < 0 || list[i].Deleted {
		live := 0
		for _, o := range list {
			if !o.Deleted {
				live++
			}
		}
		if live >= protocol.MaxStoredRules {
			return r, fmt.Errorf("a host keeps at most %d rules; delete some first", protocol.MaxStoredRules)
		}
	}
	r.UpdatedAt = time.Now().UTC()
	data, err := json.Marshal(r)
	if err != nil {
		return r, err
	}
	_, err = s.db.Exec(`INSERT INTO rules(id, project_id, data, created_at) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, data=excluded.data`, r.ID, r.ProjectID, string(data), r.UpdatedAt.UnixNano())
	return r, err
}
