//go:build !js

package store

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// When a user last added each daemon to the fleet and removed it, in Unix milliseconds. Every daemon keeps the highest times it hears of, so all end with the same answer in whatever order they hear them. Rows of removed daemons stay: without them, a daemon that was offline would bring the removed one back.
const fleetMembersSchema = `
CREATE TABLE IF NOT EXISTS fleet_members (
	server_id TEXT PRIMARY KEY,
	name TEXT NOT NULL DEFAULT '',
	joined_at INTEGER NOT NULL DEFAULT 0,
	removed_at INTEGER NOT NULL DEFAULT 0
);
`

func (s *Store) migrateFleetMembers() error {
	_, err := s.db.Exec(fleetMembersSchema)
	return err
}

// FleetMembers returns every daemon that is or was in the fleet, by serverId, without addresses.
func (s *Store) FleetMembers() (map[string]protocol.FleetMember, error) {
	rows, err := s.roDB().Query(`SELECT server_id, name, joined_at, removed_at FROM fleet_members`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]protocol.FleetMember{}
	for rows.Next() {
		var m protocol.FleetMember
		if err := rows.Scan(&m.ServerID, &m.Name, &m.JoinedAt, &m.RemovedAt); err != nil {
			return nil, err
		}
		out[m.ServerID] = m
	}
	return out, rows.Err()
}

// MergeFleetMember takes over the times and the name of m where they are news. The first name stays.
func (s *Store) MergeFleetMember(m protocol.FleetMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO fleet_members(server_id, name, joined_at, removed_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(server_id) DO UPDATE SET
			name = CASE WHEN name = '' THEN excluded.name ELSE name END,
			joined_at = max(joined_at, excluded.joined_at),
			removed_at = max(removed_at, excluded.removed_at)
	`, m.ServerID, m.Name, m.JoinedAt, m.RemovedAt)
	return err
}

// JoinFleet records that a user added a daemon now. It outdates a removal even if the clock that dated it was ahead.
func (s *Store) JoinFleet(serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO fleet_members(server_id, joined_at) VALUES (?, ?)
		ON CONFLICT(server_id) DO UPDATE SET joined_at = max(joined_at, excluded.joined_at, removed_at + 1)
	`, serverID, time.Now().UnixMilli())
	return err
}

// LeaveFleet records that a user removed a daemon now, whatever clock dated its joining.
func (s *Store) LeaveFleet(serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO fleet_members(server_id, removed_at) VALUES (?, ?)
		ON CONFLICT(server_id) DO UPDATE SET removed_at = max(removed_at, excluded.removed_at, joined_at)
	`, serverID, time.Now().UnixMilli())
	return err
}
