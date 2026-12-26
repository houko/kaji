package protocol

import (
	"cmp"
	"errors"
	"slices"
	"time"
)

const (
	MsgUsageHistoryReq  = "usage.history.request"
	MsgUsageHistoryResp = "usage.history.response"
)

// MaxUsageHistoryPeriods bounds the periods of one UsageHistoryRequest: a year of days and some room.
const MaxUsageHistoryPeriods = 400

// UsageHistoryRequest asks what the daemon's sessions used in each period. Starts are the beginnings of the periods, oldest first; each ends where the next begins, and the last goes on until now. The client works them out, as only it knows where its user's days begin.
type UsageHistoryRequest struct {
	Starts []time.Time `json:"starts"`
}

// Validate reports why the daemon cannot answer r.
func (r UsageHistoryRequest) Validate() error {
	if len(r.Starts) == 0 || len(r.Starts) > MaxUsageHistoryPeriods {
		return errors.New("usage history needs between 1 and 400 periods")
	}
	for i, at := range r.Starts[1:] {
		if !at.After(r.Starts[i]) {
			return errors.New("the periods of a usage history must be in order")
		}
	}
	return nil
}

// UsageHistoryRow is what the turns of one provider, model and project used in the period that begins at Start. The token counts are those of SessionUsage.
type UsageHistoryRow struct {
	Start    time.Time `json:"start"`
	Provider string    `json:"provider"`
	Model    string    `json:"model,omitempty"`
	// ProjectID and Project are empty for sessions outside a project. Project is the project's name when the turn ended, so it outlives the project.
	ProjectID         string  `json:"projectId,omitempty"`
	Project           string  `json:"project,omitempty"`
	Turns             int     `json:"turns"`
	InputTokens       int64   `json:"inputTokens,omitempty"`
	CachedInputTokens int64   `json:"cachedInputTokens,omitempty"`
	OutputTokens      int64   `json:"outputTokens,omitempty"`
	CostUSD           float64 `json:"costUsd,omitempty"`
}

// UsageHistory answers a UsageHistoryRequest with the rows of every period that has any, oldest first. Since is when the daemon recorded its first turn, nil before that.
type UsageHistory struct {
	Rows  []UsageHistoryRow `json:"rows"`
	Since *time.Time        `json:"since,omitempty"`
}

// UsageHistoryDays are the midnights in now's time zone that begin the last n days, today included, oldest first.
func UsageHistoryDays(now time.Time, n int) []time.Time {
	y, m, d := now.Date()
	starts := make([]time.Time, n)
	for i := range starts {
		starts[i] = time.Date(y, m, d-n+1+i, 0, 0, 0, 0, now.Location())
	}
	return starts
}

// UsageTotal sums the rows of a UsageHistory that share Key.
type UsageTotal struct {
	Key               string  `json:"key"`
	Turns             int     `json:"turns"`
	InputTokens       int64   `json:"inputTokens"`
	CachedInputTokens int64   `json:"cachedInputTokens"`
	OutputTokens      int64   `json:"outputTokens"`
	CostUSD           float64 `json:"costUsd"`
}

// Tokens are the tokens the model read afresh and wrote.
func (t UsageTotal) Tokens() int64 { return t.InputTokens + t.OutputTokens }

// Add counts r toward t.
func (t *UsageTotal) Add(r UsageHistoryRow) {
	t.Turns += r.Turns
	t.InputTokens += r.InputTokens
	t.CachedInputTokens += r.CachedInputTokens
	t.OutputTokens += r.OutputTokens
	t.CostUSD += r.CostUSD
}

// Totals sums the rows by key, in the order the keys first appear.
func (h UsageHistory) Totals(key func(UsageHistoryRow) string) []UsageTotal {
	totals := []UsageTotal{}
	index := map[string]int{}
	for _, r := range h.Rows {
		k := key(r)
		i, ok := index[k]
		if !ok {
			i = len(totals)
			index[k] = i
			totals = append(totals, UsageTotal{Key: k})
		}
		totals[i].Add(r)
	}
	return totals
}

// SortUsageTotals puts the most tokens first, then the higher cost.
func SortUsageTotals(totals []UsageTotal) {
	slices.SortStableFunc(totals, func(a, b UsageTotal) int {
		return cmp.Or(cmp.Compare(b.Tokens(), a.Tokens()), cmp.Compare(b.CostUSD, a.CostUSD))
	})
}
