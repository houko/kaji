package protocol

import (
	"testing"
	"time"
)

func TestUsageHistoryDays(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	// Summer time begins on 29 March 2026, a day of 23 hours.
	days := UsageHistoryDays(time.Date(2026, 3, 30, 8, 0, 0, 0, zone), 3)
	if len(days) != 3 || days[0].Format(time.DateTime) != "2026-03-28 00:00:00" || days[2].Sub(days[1]) != 23*time.Hour {
		t.Fatalf("days = %v", days)
	}
	if err := (UsageHistoryRequest{Starts: days}).Validate(); err != nil {
		t.Fatal(err)
	}
	for name, starts := range map[string][]time.Time{"none": nil, "out of order": {days[1], days[0]}, "twice": {days[0], days[0]}, "too many": UsageHistoryDays(days[0], MaxUsageHistoryPeriods+1)} {
		if (UsageHistoryRequest{Starts: starts}).Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
