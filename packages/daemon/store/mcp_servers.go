//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const mcpServersSchema = `
CREATE TABLE IF NOT EXISTS mcp_servers (
	scope TEXT NOT NULL,
	scope_id TEXT NOT NULL,
	name TEXT NOT NULL,
	disabled INTEGER NOT NULL,
	config TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY(scope, scope_id, name)
);
`

func (s *Store) migrateMcpServers() error {
	_, err := s.db.Exec(mcpServersSchema)
	return err
}

// SaveMcpServer adds a shared MCP server or replaces the one of the same scope and name.
func (s *Store) SaveMcpServer(srv protocol.SharedMcpServer) (protocol.SharedMcpServer, error) {
	pb, config, err := encodePooledJSON(&srv.Config)
	if err != nil {
		return srv, err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	srv.UpdatedAt = time.Now().UTC()
	if s.stmts != nil && s.stmts.upsertMcpServer != nil {
		_, err = s.stmts.upsertMcpServer.Exec(srv.Scope, srv.ScopeID, srv.Name, srv.Disabled, bytesToString(config), srv.UpdatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO mcp_servers(scope, scope_id, name, disabled, config, updated_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(scope, scope_id, name) DO UPDATE SET disabled=excluded.disabled, config=excluded.config, updated_at=excluded.updated_at
		`, srv.Scope, srv.ScopeID, srv.Name, srv.Disabled, bytesToString(config), srv.UpdatedAt.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateMcpServersScope(srv.Scope, srv.ScopeID)
	}
	return srv, err
}

// ListMcpServers returns the shared MCP servers of one scope ordered by name.
func (s *Store) ListMcpServers(scope protocol.SecretScope, scopeID string) ([]protocol.SharedMcpServer, error) {
	var cacheGen uint64
	if s.cache != nil {
		if cached, hit, gen := s.cache.getMcpServers(scope, scopeID); hit {
			return cached, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listMcpServers != nil {
		rows, err = s.stmts.listMcpServers.Query(scope, scopeID)
	} else {
		rows, err = s.roDB().Query(`SELECT name, disabled, config, updated_at FROM mcp_servers WHERE scope = ? AND scope_id = ? ORDER BY name ASC`, scope, scopeID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.SharedMcpServer{}
	for rows.Next() {
		srv := protocol.SharedMcpServer{Scope: scope, ScopeID: scopeID}
		var config string
		var updated int64
		if err := rows.Scan(&srv.Name, &srv.Disabled, &config, &updated); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(stringBytes(config), &srv.Config); err != nil {
			return nil, err
		}
		srv.UpdatedAt = time.Unix(0, updated).UTC()
		out = append(out, srv)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setMcpServers(scope, scopeID, cacheGen, out)
	}
	return out, nil
}

// DeleteMcpServer removes a shared MCP server and reports whether it existed.
func (s *Store) DeleteMcpServer(scope protocol.SecretScope, scopeID, name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		res sql.Result
		err error
	)
	if s.stmts != nil && s.stmts.deleteMcpServer != nil {
		res, err = s.stmts.deleteMcpServer.Exec(scope, scopeID, name)
	} else {
		res, err = s.db.Exec(`DELETE FROM mcp_servers WHERE scope = ? AND scope_id = ? AND name = ?`, scope, scopeID, name)
	}
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err == nil && n > 0 && s.cache != nil {
		s.cache.invalidateMcpServersScope(scope, scopeID)
	}
	return n > 0, err
}
