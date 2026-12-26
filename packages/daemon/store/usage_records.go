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
	if r.WorkspaceID != "" {
		if ws, ok, err := s.GetWorkspace(r.WorkspaceID); err == nil && ok && ws.ProjectID != "" {
			project.ID = ws.ProjectID
			if p, ok, err := s.GetProject(ws.ProjectID); err == nil && ok {
				project = p
			}
		}
	}
	endedAt := r.EndedAt.Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		res sql.Result
		err error
	)
	if s.stmts != nil && s.stmts.insertUsageRecord != nil {
		res, err = s.stmts.insertUsageRecord.Exec(r.TurnID, r.SessionID, project.ID, project.Name, r.Provider, r.Model, endedAt, r.Usage.InputTokens, r.Usage.CachedInputTokens, r.Usage.OutputTokens, r.CostUSD)
	} else {
		res, err = s.db.Exec(`
			INSERT INTO usage_records(turn_id, session_id, project_id, project, provider, model, ended_at, input_tokens, cached_input_tokens, output_tokens, cost_usd)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(turn_id) DO NOTHING
		`, r.TurnID, r.SessionID, project.ID, project.Name, r.Provider, r.Model, endedAt, r.Usage.InputTokens, r.Usage.CachedInputTokens, r.Usage.OutputTokens, r.CostUSD)
	}
	if err != nil {
		return err
	}
	if s.cache != nil {
		inserted := false
		if res != nil {
			if n, rerr := res.RowsAffected(); rerr == nil && n > 0 {
				inserted = true
			}
		}
		s.cache.noteUsageRecordSaved(endedAt, inserted)
	}
	return nil
}

type usageAggKey struct {
	provider  string
	model     string
	projectID string
}

// compareConcat3 compares (a1+a2+a3) with (b1+b2+b3) lexicographically without allocating.
func compareConcat3(a1, a2, a3, b1, b2, b3 string) int {
	aParts := [3]string{a1, a2, a3}
	bParts := [3]string{b1, b2, b3}
	ai, ao := 0, 0
	bi, bo := 0, 0
	for {
		for ai < 3 && ao == len(aParts[ai]) {
			ai++
			ao = 0
		}
		for bi < 3 && bo == len(bParts[bi]) {
			bi++
			bo = 0
		}
		if ai == 3 && bi == 3 {
			return 0
		}
		if ai == 3 {
			return -1
		}
		if bi == 3 {
			return 1
		}
		as := aParts[ai][ao:]
		bs := bParts[bi][bo:]
		n := min(len(as), len(bs))
		if c := cmp.Compare(as[:n], bs[:n]); c != 0 {
			return c
		}
		ao += n
		bo += n
	}
}

func sortUsagePeriodRows(rows []protocol.UsageHistoryRow) {
	if len(rows) <= 1 {
		return
	}
	slices.SortStableFunc(rows, func(a, b protocol.UsageHistoryRow) int {
		return cmp.Or(
			cmp.Compare(b.InputTokens+b.OutputTokens, a.InputTokens+a.OutputTokens),
			compareConcat3(a.Provider, a.Model, a.ProjectID, b.Provider, b.Model, b.ProjectID),
		)
	})
}

// UsageHistory sums the recorded turns over the periods that begin at starts, which are in order.
func (s *Store) UsageHistory(starts []time.Time) (protocol.UsageHistory, error) {
	var (
		cacheHash uint64
		cacheKey  []byte
		cacheGen  uint64
		keyStack  [256]byte
	)
	if s.cache != nil {
		cacheHash, cacheKey = appendUsageHistoryCacheKey(keyStack[:0], starts)
		if cached, hit, gen := s.cache.getUsageHistory(cacheHash, cacheKey); hit {
			return cached, nil
		} else {
			cacheGen = gen
		}
	}

	out := protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{}}
	var (
		minEnded int64
		hasRow   bool
		minHit   bool
		minGen   uint64
	)
	if s.cache != nil {
		minEnded, hasRow, minHit, minGen = s.cache.getUsageMin()
	}
	if !minHit {
		var since sql.NullInt64
		var err error
		if s.stmts != nil && s.stmts.usageMinEnded != nil {
			err = s.stmts.usageMinEnded.QueryRow().Scan(&since)
		} else {
			err = s.roDB().QueryRow(`SELECT MIN(ended_at) FROM usage_records`).Scan(&since)
		}
		if err != nil {
			return out, err
		}
		hasRow = since.Valid
		minEnded = since.Int64
		if s.cache != nil {
			s.cache.setUsageMin(minGen, minEnded, hasRow)
		}
	}
	if !hasRow {
		if s.cache != nil {
			s.cache.setUsageHistory(cacheHash, cacheKey, cacheGen, out)
		}
		return out, nil
	}
	sinceTime := time.Unix(minEnded, 0).UTC()
	out.Since = &sinceTime
	if len(starts) == 0 {
		if s.cache != nil {
			s.cache.setUsageHistory(cacheHash, cacheKey, cacheGen, out)
		}
		return out, nil
	}

	const maxEndUnix = int64(1 << 40)
	var startUnixStack [64]int64
	var startUnix []int64
	if len(starts) <= len(startUnixStack) {
		startUnix = startUnixStack[:len(starts)]
	} else {
		startUnix = make([]int64, len(starts))
	}
	for i, st := range starts {
		startUnix[i] = st.Unix()
	}

	// Skip periods that end at or before the earliest recorded turn.
	pIdx := 0
	for pIdx+1 < len(starts) && startUnix[pIdx+1] <= minEnded {
		pIdx++
	}
	queryStart := startUnix[pIdx]
	if queryStart >= maxEndUnix {
		if s.cache != nil {
			s.cache.setUsageHistory(cacheHash, cacheKey, cacheGen, out)
		}
		return out, nil
	}

	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.usageRecordsSince != nil {
		rows, err = s.stmts.usageRecordsSince.Query(queryStart, maxEndUnix)
	} else {
		rows, err = s.roDB().Query(`
			SELECT ended_at, provider, model, project_id, project, input_tokens, cached_input_tokens, output_tokens, cost_usd
			FROM usage_records
			WHERE ended_at >= ? AND ended_at < ?
			ORDER BY ended_at ASC
		`, queryStart, maxEndUnix)
	}
	if err != nil {
		return out, err
	}
	defer rows.Close()

	// Stream ordered rows in a single pass, flushing per-period buckets as pIdx advances.
	periodStartIdx := 0
	aggIdx := make(map[usageAggKey]int, 16)
	var (
		endedAt                          int64
		provider, model, projectID, proj string
		inTok, cachedTok, outTok         int64
		costUSD                          float64
	)
	for rows.Next() {
		if err := rows.Scan(&endedAt, &provider, &model, &projectID, &proj, &inTok, &cachedTok, &outTok, &costUSD); err != nil {
			return out, err
		}
		if pIdx+1 < len(starts) && endedAt >= startUnix[pIdx+1] {
			if len(aggIdx) > 0 {
				sortUsagePeriodRows(out.Rows[periodStartIdx:])
				clear(aggIdx)
				periodStartIdx = len(out.Rows)
			}
			for pIdx+1 < len(starts) && endedAt >= startUnix[pIdx+1] {
				pIdx++
			}
		}
		k := usageAggKey{provider: provider, model: model, projectID: projectID}
		if idx, ok := aggIdx[k]; ok {
			r := &out.Rows[idx]
			if proj > r.Project {
				r.Project = proj
			}
			r.Turns++
			r.InputTokens += inTok
			r.CachedInputTokens += cachedTok
			r.OutputTokens += outTok
			r.CostUSD += costUSD
		} else {
			aggIdx[k] = len(out.Rows)
			out.Rows = append(out.Rows, protocol.UsageHistoryRow{
				Start:             starts[pIdx],
				Provider:          provider,
				Model:             model,
				ProjectID:         projectID,
				Project:           proj,
				Turns:             1,
				InputTokens:       inTok,
				CachedInputTokens: cachedTok,
				OutputTokens:      outTok,
				CostUSD:           costUSD,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(aggIdx) > 0 {
		sortUsagePeriodRows(out.Rows[periodStartIdx:])
	}
	if s.cache != nil {
		s.cache.setUsageHistory(cacheHash, cacheKey, cacheGen, out)
	}
	return out, nil
}

// UsageTokens sums the tokens of all recorded turns per provider.
func (s *Store) UsageTokens() (map[string]protocol.SessionUsage, error) {
	var cacheGen uint64
	if s.cache != nil {
		if cached, hit, gen := s.cache.getUsageTokens(); hit {
			return cached, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.usageTokens != nil {
		rows, err = s.stmts.usageTokens.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT provider, SUM(input_tokens), SUM(cached_input_tokens), SUM(output_tokens) FROM usage_records GROUP BY provider`)
	}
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setUsageTokens(cacheGen, out)
	}
	return out, nil
}
