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

func (s *Store) workspaceProjectIDAndName(workspaceID string) (projID, projName string) {
	if workspaceID == "" {
		return "", ""
	}
	if s.cache != nil {
		if pid, ok := s.cache.getWorkspaceProjectID(workspaceID); ok {
			if pid == "" {
				return "", ""
			}
			if name, nok := s.cache.getProjectName(pid); nok {
				return pid, name
			}
			if p, pok, err := s.GetProject(pid); err == nil && pok {
				return pid, p.Name
			}
			return pid, ""
		}
	}
	if ws, ok, err := s.GetWorkspace(workspaceID); err == nil && ok && ws.ProjectID != "" {
		if s.cache != nil {
			if name, nok := s.cache.getProjectName(ws.ProjectID); nok {
				return ws.ProjectID, name
			}
		}
		if p, pok, err := s.GetProject(ws.ProjectID); err == nil && pok {
			return ws.ProjectID, p.Name
		}
		return ws.ProjectID, ""
	}
	return "", ""
}

// SaveUsageRecord records a turn once; a turn that settles again keeps its first record.
func (s *Store) SaveUsageRecord(r UsageRecord) error {
	projectID, projectName := s.workspaceProjectIDAndName(r.WorkspaceID)
	endedAt := r.EndedAt.Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		res sql.Result
		err error
	)
	if s.stmts != nil && s.stmts.insertUsageRecord != nil {
		res, err = s.stmts.insertUsageRecord.Exec(r.TurnID, r.SessionID, projectID, projectName, r.Provider, r.Model, endedAt, r.Usage.InputTokens, r.Usage.CachedInputTokens, r.Usage.OutputTokens, r.CostUSD)
	} else {
		res, err = s.db.Exec(`
			INSERT INTO usage_records(turn_id, session_id, project_id, project, provider, model, ended_at, input_tokens, cached_input_tokens, output_tokens, cost_usd)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(turn_id) DO NOTHING
		`, r.TurnID, r.SessionID, projectID, projectName, r.Provider, r.Model, endedAt, r.Usage.InputTokens, r.Usage.CachedInputTokens, r.Usage.OutputTokens, r.CostUSD)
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
		s.cache.noteUsageRecordSaved(endedAt, r.Provider, r.Model, projectID, projectName, int64(r.Usage.InputTokens), int64(r.Usage.CachedInputTokens), int64(r.Usage.OutputTokens), r.CostUSD, inserted)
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

const usageMaxEndUnix = int64(1 << 40)

// loadUsageLog loads up to maxUsageLogEntries usage records into the compact interned in-memory log.
func (s *Store) loadUsageLog(gen uint64) error {
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.usageRecordsAll != nil {
		rows, err = s.stmts.usageRecordsAll.Query()
	} else {
		rows, err = s.roDB().Query(`
			SELECT ended_at, provider, model, project_id, project, input_tokens, cached_input_tokens, output_tokens, cost_usd
			FROM usage_records
			ORDER BY ended_at ASC
			LIMIT 65537
		`)
	}
	if err != nil {
		return err
	}
	defer rows.Close()

	intern := make([]string, 0, 32)
	internMap := make(map[string]uint32, 32)
	internStr := func(val string) (uint16, bool) {
		if id, ok := internMap[val]; ok {
			return uint16(id), true
		}
		if len(intern) >= maxUsageInternStrings {
			return 0, false
		}
		id := uint32(len(intern))
		intern = append(intern, val)
		internMap[val] = id
		return uint16(id), true
	}

	var (
		endedAt                          int64
		provider, model, projectID, proj string
		inTok, cachedTok, outTok         int64
		costUSD                          float64
	)
	scanArgs := []any{&endedAt, &provider, &model, &projectID, &proj, &inTok, &cachedTok, &outTok, &costUSD}
	recs := make([]compactUsageRec, 0, 256)
	overflow := false
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return err
		}
		if len(recs) >= maxUsageLogEntries {
			overflow = true
			break
		}
		provID, ok1 := internStr(provider)
		modelID, ok2 := internStr(model)
		projID, ok3 := internStr(projectID)
		projNameID, ok4 := internStr(proj)
		if !ok1 || !ok2 || !ok3 || !ok4 {
			overflow = true
			break
		}
		recs = append(recs, compactUsageRec{
			endedAt:    endedAt,
			inTok:      inTok,
			cachedTok:  cachedTok,
			outTok:     outTok,
			costUSD:    costUSD,
			provID:     provID,
			modelID:    modelID,
			projID:     projID,
			projNameID: projNameID,
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.cache.setUsageLog(gen, recs, intern, internMap, overflow)
	return nil
}

// usageHistoryFromLog computes UsageHistory directly from the compact sorted in-memory usage log
// using O(log N) binary search and integer-key aggregation without SQLite row scans or string hashing.
func (c *storeCache) usageHistoryFromLog(starts []time.Time) (protocol.UsageHistory, bool) {
	c.mu.RLock()
	if !c.usageLogValid {
		c.mu.RUnlock()
		return protocol.UsageHistory{}, false
	}
	recs := c.usageLog
	intern := c.usageIntern
	if len(recs) == 0 {
		c.mu.RUnlock()
		return protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{}}, true
	}
	minEnded := recs[0].endedAt
	sinceTime := time.Unix(minEnded, 0).UTC()
	out := protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{}, Since: &sinceTime}
	if len(starts) == 0 {
		c.mu.RUnlock()
		return out, true
	}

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

	pIdx := 0
	for pIdx+1 < len(starts) && startUnix[pIdx+1] <= minEnded {
		pIdx++
	}
	queryStart := startUnix[pIdx]
	if queryStart >= usageMaxEndUnix {
		c.mu.RUnlock()
		return out, true
	}

	// Binary search for the first record with endedAt >= queryStart.
	lo, hi := 0, len(recs)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if recs[mid].endedAt < queryStart {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo >= len(recs) || recs[lo].endedAt >= usageMaxEndUnix {
		c.mu.RUnlock()
		return out, true
	}

	// Pre-size output slice to avoid repeated slice growths on 365-day histories.
	out.Rows = make([]protocol.UsageHistoryRow, 0, min(len(recs)-lo, len(starts)*4))

	// Packed uint64 key: provID (bits 32..47) | modelID (bits 16..31) | projID (bits 0..15).
	// For small per-period bucket counts (<=16), linear scan over stack-allocated keys avoids map allocations completely.
	type smallBucket struct {
		key        uint64
		rowIdx     int
		projNameID uint16
	}
	var smallStack [16]smallBucket
	smallLen := 0
	var largeMap map[uint64]int

	periodStartIdx := 0
	nStarts := len(starts)
	nextStart := int64(usageMaxEndUnix)
	if pIdx+1 < nStarts {
		nextStart = startUnix[pIdx+1]
	}

	for i := lo; i < len(recs); i++ {
		rec := &recs[i]
		if rec.endedAt >= usageMaxEndUnix {
			break
		}
		if rec.endedAt >= nextStart {
			if len(out.Rows) > periodStartIdx {
				sortUsagePeriodRows(out.Rows[periodStartIdx:])
				smallLen = 0
				if largeMap != nil {
					clear(largeMap)
				}
				periodStartIdx = len(out.Rows)
			}
			for pIdx+1 < nStarts && rec.endedAt >= startUnix[pIdx+1] {
				pIdx++
			}
			if pIdx+1 < nStarts {
				nextStart = startUnix[pIdx+1]
			} else {
				nextStart = usageMaxEndUnix
			}
		}

		k := (uint64(rec.provID) << 32) | (uint64(rec.modelID) << 16) | uint64(rec.projID)
		if largeMap == nil {
			found := -1
			for j := 0; j < smallLen; j++ {
				if smallStack[j].key == k {
					found = j
					break
				}
			}
			if found >= 0 {
				r := &out.Rows[smallStack[found].rowIdx]
				if rec.projNameID != smallStack[found].projNameID {
					proj := intern[rec.projNameID]
					if proj > r.Project {
						r.Project = proj
						smallStack[found].projNameID = rec.projNameID
					}
				}
				r.Turns++
				r.InputTokens += rec.inTok
				r.CachedInputTokens += rec.cachedTok
				r.OutputTokens += rec.outTok
				r.CostUSD += rec.costUSD
				continue
			}
			if smallLen < len(smallStack) {
				rowIdx := len(out.Rows)
				smallStack[smallLen] = smallBucket{key: k, rowIdx: rowIdx, projNameID: rec.projNameID}
				smallLen++
				out.Rows = append(out.Rows, protocol.UsageHistoryRow{
					Start:             starts[pIdx],
					Provider:          intern[rec.provID],
					Model:             intern[rec.modelID],
					ProjectID:         intern[rec.projID],
					Project:           intern[rec.projNameID],
					Turns:             1,
					InputTokens:       rec.inTok,
					CachedInputTokens: rec.cachedTok,
					OutputTokens:      rec.outTok,
					CostUSD:           rec.costUSD,
				})
				continue
			}
			// Promote to map when a single period exceeds 16 distinct buckets.
			largeMap = make(map[uint64]int, 32)
			for j := 0; j < smallLen; j++ {
				largeMap[smallStack[j].key] = smallStack[j].rowIdx
			}
		}
		if idx, ok := largeMap[k]; ok {
			r := &out.Rows[idx]
			if proj := intern[rec.projNameID]; proj > r.Project {
				r.Project = proj
			}
			r.Turns++
			r.InputTokens += rec.inTok
			r.CachedInputTokens += rec.cachedTok
			r.OutputTokens += rec.outTok
			r.CostUSD += rec.costUSD
		} else {
			largeMap[k] = len(out.Rows)
			out.Rows = append(out.Rows, protocol.UsageHistoryRow{
				Start:             starts[pIdx],
				Provider:          intern[rec.provID],
				Model:             intern[rec.modelID],
				ProjectID:         intern[rec.projID],
				Project:           intern[rec.projNameID],
				Turns:             1,
				InputTokens:       rec.inTok,
				CachedInputTokens: rec.cachedTok,
				OutputTokens:      rec.outTok,
				CostUSD:           rec.costUSD,
			})
		}
	}
	c.mu.RUnlock()

	if len(out.Rows) > periodStartIdx {
		sortUsagePeriodRows(out.Rows[periodStartIdx:])
	}
	return out, true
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
		valid, overflow, logGen := s.cache.getUsageLogStatus()
		if !valid && !overflow {
			if err := s.loadUsageLog(logGen); err != nil {
				return protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{}}, err
			}
			valid, _, _ = s.cache.getUsageLogStatus()
		}
		if valid {
			if out, ok := s.cache.usageHistoryFromLog(starts); ok {
				s.cache.setUsageHistory(cacheHash, cacheKey, cacheGen, out)
				return out, nil
			}
		}
	}

	out, err := s.usageHistorySQL(starts)
	if err != nil {
		return out, err
	}
	if s.cache != nil {
		s.cache.setUsageHistory(cacheHash, cacheKey, cacheGen, out)
	}
	return out, nil
}

// usageHistorySQL queries SQLite directly for UsageHistory (used when the cache is disabled
// or when usage_records exceeds maxUsageLogEntries). Uniform-step period grids use SQL GROUP BY;
// non-uniform (e.g. DST-crossing) grids stream ordered rows in a single pass.
func (s *Store) usageHistorySQL(starts []time.Time) (protocol.UsageHistory, error) {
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
		return out, nil
	}
	sinceTime := time.Unix(minEnded, 0).UTC()
	out.Since = &sinceTime
	if len(starts) == 0 {
		return out, nil
	}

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
	if queryStart >= usageMaxEndUnix {
		return out, nil
	}

	// Check whether remaining starts have uniform positive spacing for SQL-side GROUP BY.
	uniformStep := int64(1)
	isUniform := true
	if pIdx+1 < len(starts) {
		uniformStep = startUnix[pIdx+1] - startUnix[pIdx]
		if uniformStep <= 0 {
			isUniform = false
		} else {
			for j := pIdx + 1; j+1 < len(starts); j++ {
				if startUnix[j+1]-startUnix[j] != uniformStep {
					isUniform = false
					break
				}
			}
		}
	}

	if isUniform {
		maxRel := int64(len(starts) - 1 - pIdx)
		var (
			rows *sql.Rows
			err  error
		)
		if s.stmts != nil && s.stmts.usageHistoryUniform != nil {
			rows, err = s.stmts.usageHistoryUniform.Query(queryStart, uniformStep, maxRel, queryStart, usageMaxEndUnix)
		} else {
			rows, err = s.roDB().Query(`
				SELECT MIN((ended_at - ?) / ?, ?) AS pidx, provider, model, project_id, MAX(project), COUNT(*), SUM(input_tokens), SUM(cached_input_tokens), SUM(output_tokens), SUM(cost_usd)
				FROM usage_records
				WHERE ended_at >= ? AND ended_at < ?
				GROUP BY pidx, provider, model, project_id
				ORDER BY pidx ASC
			`, queryStart, uniformStep, maxRel, queryStart, usageMaxEndUnix)
		}
		if err != nil {
			return out, err
		}
		defer rows.Close()

		var (
			relIdx                           int64
			provider, model, projectID, proj string
			turns                            int
			inTok, cachedTok, outTok         int64
			costUSD                          float64
		)
		scanArgs := []any{&relIdx, &provider, &model, &projectID, &proj, &turns, &inTok, &cachedTok, &outTok, &costUSD}
		curRel := int64(-1)
		periodStartIdx := 0
		for rows.Next() {
			if err := rows.Scan(scanArgs...); err != nil {
				return out, err
			}
			if curRel >= 0 && relIdx != curRel {
				sortUsagePeriodRows(out.Rows[periodStartIdx:])
				periodStartIdx = len(out.Rows)
			}
			curRel = relIdx
			out.Rows = append(out.Rows, protocol.UsageHistoryRow{
				Start:             starts[pIdx+int(relIdx)],
				Provider:          provider,
				Model:             model,
				ProjectID:         projectID,
				Project:           proj,
				Turns:             turns,
				InputTokens:       inTok,
				CachedInputTokens: cachedTok,
				OutputTokens:      outTok,
				CostUSD:           costUSD,
			})
		}
		if err := rows.Err(); err != nil {
			return out, err
		}
		if len(out.Rows) > periodStartIdx {
			sortUsagePeriodRows(out.Rows[periodStartIdx:])
		}
		return out, nil
	}

	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.usageRecordsSince != nil {
		rows, err = s.stmts.usageRecordsSince.Query(queryStart, usageMaxEndUnix)
	} else {
		rows, err = s.roDB().Query(`
			SELECT ended_at, provider, model, project_id, project, input_tokens, cached_input_tokens, output_tokens, cost_usd
			FROM usage_records
			WHERE ended_at >= ? AND ended_at < ?
			ORDER BY ended_at ASC
		`, queryStart, usageMaxEndUnix)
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
	scanArgs := []any{&endedAt, &provider, &model, &projectID, &proj, &inTok, &cachedTok, &outTok, &costUSD}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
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
