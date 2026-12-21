//go:build !js

package bots

import (
	"errors"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (s *Service) SetStudioLimits(v protocol.StudioLimits) (protocol.StudioLimits, error) {
	var old protocol.StudioLimits
	if !protocol.ValidStudioBudget(v.MonthlyUSD) || v.DailyTurns < 0 || v.DailyTurns > 1000000 {
		return old, errors.New("invalid company limit")
	}
	for room, usd := range v.Departments {
		if studios[room] == "" || !protocol.ValidStudioBudget(usd) {
			return old, errors.New("invalid department limit")
		}
	}
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	if err := s.deps.Store.StudioAccount("limits", &old); err != nil {
		return old, err
	}
	if old.Revision != v.Revision {
		return old, errors.New("limits changed, refresh before editing")
	}
	v.Revision++
	return v, s.deps.Store.SaveStudioAccount("limits", v)
}

func (s *Service) studioLedger(now time.Time) (protocol.StudioLedger, error) {
	month := now.Format("2006-01")
	var ledger protocol.StudioLedger
	if err := s.deps.Store.StudioAccount(month, &ledger); err != nil {
		return ledger, err
	}
	if ledger.Month != "" {
		return ledger, nil
	}
	ledger = protocol.StudioLedger{Month: month, Days: map[string]int{}, Departments: map[string]protocol.StudioSpend{}}
	// Bootstrap the first month from the existing receipts before admitting new work.
	rows, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		return ledger, err
	}
	for _, it := range rows {
		if it.Studio == nil {
			continue
		}
		for _, c := range it.Studio.Charges {
			at := c.At.In(now.Location())
			if at.Format("2006-01") == month {
				addReceipt(&ledger, at, it.Studio.Room, c.Provider, c.USD)
			}
		}
	}
	return ledger, s.deps.Store.SaveStudioAccount(month, ledger)
}

func addReceipt(l *protocol.StudioLedger, at time.Time, room, provider string, usd float64) {
	day := at.Format("2006-01-02")
	l.Days[day]++
	d := l.Departments[room]
	l.Total.Turns++
	d.Turns++
	if provider != "demo" && usd == 0 {
		d.Unpriced++
		l.Total.Unpriced++
	}
	l.Total.USD += usd
	d.USD += usd
	l.Departments[room] = d
}

const dailyTurnLimit = "daily turn limit reached"

// ErrStudioTurnLimit means the request stopped before the provider received a turn.
var ErrStudioTurnLimit = errors.New("Studio: " + dailyTurnLimit)

func studioLimitReason(l protocol.StudioLedger, v protocol.StudioLimits, day, room, provider string) string {
	if v.DailyTurns > 0 && l.Days[day] >= v.DailyTurns {
		return dailyTurnLimit
	}
	if provider == "demo" {
		return ""
	}
	for _, scope := range []struct {
		name  string
		limit float64
		spent protocol.StudioSpend
	}{
		{"company", v.MonthlyUSD, l.Total}, {room, v.Departments[room], l.Departments[room]},
	} {
		if scope.limit <= 0 {
			continue
		}
		if scope.spent.USD+1e-9 >= scope.limit {
			return scope.name + " monthly budget reached"
		}
		if scope.spent.Unpriced > 0 && v.DailyTurns == 0 {
			return scope.name + " has unpriced turns, set a daily turn limit to continue"
		}
	}
	return ""
}

// Every started turn, including parallel workers, consumes a durable daily slot before sending. A cancelled or interrupted turn stays unpriced.
func (s *Service) reserveStudioTurn(now time.Time, room, provider string) error {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	var v protocol.StudioLimits
	if err := s.deps.Store.StudioAccount("limits", &v); err != nil {
		return err
	}
	l, err := s.studioLedger(now)
	if err != nil {
		return err
	}
	if reason := studioLimitReason(l, v, now.Format("2006-01-02"), room, provider); reason != "" {
		if reason == dailyTurnLimit {
			return ErrStudioTurnLimit
		}
		return fmt.Errorf("Studio: %s", reason)
	}
	addReceipt(&l, now, room, provider, 0)
	return s.deps.Store.SaveStudioAccount(l.Month, l)
}

func (s *Service) settleStudioTurn(start time.Time, room string, usd float64) error {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	l, err := s.studioLedger(start)
	if err != nil {
		return err
	}
	d := l.Departments[room]
	if d.Unpriced <= 0 || l.Total.Unpriced <= 0 {
		return errors.New("missing Studio reservation")
	}
	l.Total.Unpriced--
	d.Unpriced--
	l.Total.USD += usd
	d.USD += usd
	l.Departments[room] = d
	return s.deps.Store.SaveStudioAccount(l.Month, l)
}

func (s *Service) studioAccounts(now time.Time) (protocol.StudioOperations, error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	op := protocol.StudioOperations{Today: now.Format("2006-01-02")}
	if err := s.deps.Store.StudioAccount("limits", &op.Limits); err != nil {
		return op, err
	}
	var err error
	if op.Profile, err = s.loadStudioProfile(); err != nil {
		return op, err
	}
	op.Ledger, err = s.studioLedger(now)
	return op, err
}
