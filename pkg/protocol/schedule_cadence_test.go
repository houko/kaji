package protocol

import (
	"testing"
	"time"
)

func TestScheduleDeferDelayBacksOffToCap(t *testing.T) {
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	for i, w := range want {
		if got := ScheduleDeferDelay(i + 1); got != w {
			t.Fatalf("deferral %d waits %s, want %s", i+1, got, w)
		}
	}
	if got := ScheduleDeferDelay(1000); got != ScheduleDeferMaxDelay {
		t.Fatalf("a long deferral streak waits %s, want %s", got, ScheduleDeferMaxDelay)
	}
}

func TestMonthlyCronClampsToShortMonths(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	m, ok := ParseMonthlyCron("0 9 31 * *", tokyo)
	if !ok {
		t.Fatal("0 9 31 * * is a monthly cron")
	}
	at := func(y int, mo time.Month, d, h int) time.Time { return time.Date(y, mo, d, h, 0, 0, 0, tokyo) }
	steps := []struct{ from, want time.Time }{
		{at(2027, time.January, 31, 10), at(2027, time.February, 28, 9)},
		{at(2027, time.February, 28, 9), at(2027, time.March, 31, 9)},
		{at(2027, time.March, 31, 9), at(2027, time.April, 30, 9)},
		{at(2028, time.February, 1, 0), at(2028, time.February, 29, 9)},
		{at(2027, time.December, 31, 9), at(2028, time.January, 31, 9)},
	}
	for _, s := range steps {
		if got := m.Next(s.from); !got.Equal(s.want) {
			t.Fatalf("Next(%s) = %s, want %s", s.from, got, s.want)
		}
	}
	first, _ := ParseMonthlyCron("30 8 1 * *", time.UTC)
	if got, want := first.Next(time.Date(2027, 2, 1, 8, 30, 0, 0, time.UTC)), time.Date(2027, 3, 1, 8, 30, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("a fire at the asked instant is not strictly after it: got %s, want %s", got, want)
	}
}

func TestParseMonthlyCronKeepsOtherFormsStandard(t *testing.T) {
	for _, expr := range []string{"0 9 * * *", "0 9 1-5 * *", "0 9 31 1 *", "0 9 31 * 1", "*/5 9 31 * *", "0 9 +31 * *", "0 24 1 * *", "0 9 32 * *", "0 9 0 * *"} {
		if _, ok := ParseMonthlyCron(expr, time.UTC); ok {
			t.Fatalf("%q parsed as a monthly cron", expr)
		}
	}
}

func TestSchedulesConfigLimits(t *testing.T) {
	if got := (SchedulesConfig{}).EffectiveMaxConcurrentRuns(); got != DefaultScheduleMaxConcurrentRuns {
		t.Fatalf("unset cap = %d, want the default %d", got, DefaultScheduleMaxConcurrentRuns)
	}
	if err := (SchedulesConfig{MaxConcurrentRuns: -1}).Validate(); err == nil {
		t.Fatal("accepted a negative cap")
	}
	if err := (SchedulesConfig{StallMinutes: MaxTurnStallMinutes + 1}).Validate(); err == nil {
		t.Fatal("accepted a stall limit above the maximum")
	}
	if err := (SchedulesConfig{MaxConcurrentRuns: 2, StallMinutes: 30}).Validate(); err != nil {
		t.Fatal(err)
	}
}
