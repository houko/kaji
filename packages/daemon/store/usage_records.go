//go:build !js

package store

import (
	"cmp"
	"database/sql"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// usage_records has no reference to the session, workspace or project, so what a deleted one used stays counted.
const usageRecordsSchema = `
CREATE TABLE IF NOT EXISTS usage_records (
	turn_id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL,
	project_id TEXT NOT NULL,
	project TEXT NOT NULL,
	provider TEXT NOT NULL,
	model TEXT NOT NULL,
	ended_at INTEGER NOT NULL,
	input_tokens INTEGER NOT NULL,
	cached_input_tokens INTEGER NOT NULL,
	output_tokens INTEGER NOT NULL,
	cost_usd REAL NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_usage_records_ended ON usage_records(ended_at);
`

func (s *Store) migrateUsageRecords() error {
	_, err := s.db.Exec(usageRecordsSchema)
	return err
}

// UsageRecord is what one turn used. Usage.TotalCostUSD is not read, as it goes on over turns; CostUSD is the turn's own.
type UsageRecord struct {
	TurnID, SessionID, WorkspaceID string
	Provider, Model                string
	EndedAt                        time.Time
	Usage                          protocol.SessionUsage
	CostUSD                        float64
}

// SaveUsageRecord records a turn once; a turn that settles again keeps its first record.
func (s *Store) SaveUsageRecord(r UsageRecord) error {
	var project protocol.Project
	if ws, ok, err := s.GetWorkspace(r.WorkspaceID); err == nil && ok && ws.ProjectID != "" {
		project.ID = ws.ProjectID
		if p, ok, err := s.GetProject(ws.ProjectID); err == nil && ok {
			project = p
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO usage_records(turn_id, session_id, project_id, project, provider, model, ended_at, input_tokens, cached_input_tokens, output_tokens, cost_usd)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(turn_id) DO NOTHING
	`, r.TurnID, r.SessionID, project.ID, project.Name, r.Provider, r.Model, r.EndedAt.Unix(), r.Usage.InputTokens, r.Usage.CachedInputTokens, r.Usage.OutputTokens, r.CostUSD)
	return err
}

// UsageHistory sums the recorded turns over the periods that begin at starts, which are in order.
func (s *Store) UsageHistory(starts []time.Time) (protocol.UsageHistory, error) {
	out := protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{}}
	var since sql.NullInt64
	if err := s.roDB().QueryRow(`SELECT MIN(ended_at) FROM usage_records`).Scan(&since); err != nil {
		return out, err
	}
	if !since.Valid {
		return out, nil
	}
	out.Since = new(time.Unix(since.Int64, 0).UTC())
	stmt, err := s.roDB().Prepare(`
		SELECT provider, model, project_id, MAX(project), COUNT(*), SUM(input_tokens), SUM(cached_input_tokens), SUM(output_tokens), SUM(cost_usd)
		FROM usage_records WHERE ended_at >= ? AND ended_at < ? GROUP BY provider, model, project_id
	`)
	if err != nil {
		return out, err
	}
	defer stmt.Close()
	for i, start := range starts {
		end := time.Unix(1<<40, 0)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		if end.Unix() <= since.Int64 {
			continue
		}
		if out.Rows, err = appendUsageRows(out.Rows, stmt, start, end); err != nil {
			return out, err
		}
	}
	return out, nil
}

// appendUsageRows adds the rows of one period, the one with the most tokens first.
func appendUsageRows(to []protocol.UsageHistoryRow, stmt *sql.Stmt, start, end time.Time) ([]protocol.UsageHistoryRow, error) {
	rows, err := stmt.Query(start.Unix(), end.Unix())
	if err != nil {
		return to, err
	}
	defer rows.Close()
	from := len(to)
	for rows.Next() {
		r := protocol.UsageHistoryRow{Start: start}
		if err := rows.Scan(&r.Provider, &r.Model, &r.ProjectID, &r.Project, &r.Turns, &r.InputTokens, &r.CachedInputTokens, &r.OutputTokens, &r.CostUSD); err != nil {
			return to, err
		}
		to = append(to, r)
	}
	slices.SortStableFunc(to[from:], func(a, b protocol.UsageHistoryRow) int {
		return cmp.Or(cmp.Compare(b.InputTokens+b.OutputTokens, a.InputTokens+a.OutputTokens), cmp.Compare(a.Provider+a.Model+a.ProjectID, b.Provider+b.Model+b.ProjectID))
	})
	return to, rows.Err()
}

// UsageTokens sums the tokens of all recorded turns per provider.
func (s *Store) UsageTokens() (map[string]protocol.SessionUsage, error) {
	rows, err := s.roDB().Query(`SELECT provider, SUM(input_tokens), SUM(cached_input_tokens), SUM(output_tokens) FROM usage_records GROUP BY provider`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]protocol.SessionUsage{}
	for rows.Next() {
		var provider string
		var u protocol.SessionUsage
		if err := rows.Scan(&provider, &u.InputTokens, &u.CachedInputTokens, &u.OutputTokens); err != nil {
			return nil, err
		}
		out[provider] = u
	}
	return out, rows.Err()
}
