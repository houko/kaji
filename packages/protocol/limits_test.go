package protocol

import "testing"

func TestSessionLimitsHeldAndEffective(t *testing.T) {
	cfg := DaemonConfig{TurnMaxMinutes: 30, TurnMaxCostUSD: 2, SessionMaxCostUSD: 10}
	var none *SessionLimits
	if none.TurnMinutes(cfg) != 30 || none.TurnCost(cfg) != 2 || none.MaxCost(cfg) != 10 || none.Held(cfg) != nil {
		t.Fatal("a session without limits does not follow the daemon")
	}
	zero, five := 0, 5.0
	l := &SessionLimits{TurnMaxMinutes: &zero, MaxCostUSD: &five, CostUsedUSD: 5, Budget: &ChildBudget{Turns: 2, TurnsUsed: 2}}
	if l.TurnMinutes(cfg) != 0 || l.TurnCost(cfg) != 2 || l.MaxCost(cfg) != 5 {
		t.Fatalf("overrides: %d %v %v", l.TurnMinutes(cfg), l.TurnCost(cfg), l.MaxCost(cfg))
	}
	// The cost cap is reported before the budget.
	if h := l.Held(cfg); h == nil || h.Kind != LimitCostCap || h.Limit != 5 || !h.Holds() {
		t.Fatalf("held = %+v", h)
	}
	off := 0.0
	l.MaxCostUSD = &off
	if h := l.Held(cfg); h == nil || h.Kind != LimitBudget || h.Measure != LimitMeasureTurns || h.Limit != 2 || h.Used != 2 {
		t.Fatalf("held = %+v", h)
	}
	l.Budget.Turns = 3
	if h := l.Held(cfg); h != nil {
		t.Fatalf("held with room left: %+v", h)
	}
}

func TestTurnLimitText(t *testing.T) {
	cases := []struct {
		l    TurnLimit
		want string
	}{
		{TurnLimit{Kind: LimitTurnTime, Measure: LimitMeasureMinutes, Limit: 30, Used: 24.2}, "Turn time limit: 6 of 30 minutes left"},
		{TurnLimit{StopID: "lim-1", Kind: LimitTurnTime, Measure: LimitMeasureMinutes, Limit: 30}, "Turn time limit reached (30 min) — turn stopped"},
		{TurnLimit{StopID: "lim-1", Kind: LimitCostCap, Measure: LimitMeasureUSD, Limit: 20}, "Cost cap reached: $20.00"},
		{TurnLimit{StopID: "lim-1", Kind: LimitBudget, Measure: LimitMeasureTurns, Limit: 1}, "Budget used up: 1 turn"},
	}
	for _, tc := range cases {
		if got := tc.l.Text(); got != tc.want {
			t.Errorf("Text() = %q, want %q", got, tc.want)
		}
	}
}

func TestSessionLimitsSetRequestValidate(t *testing.T) {
	big, neg := MaxTurnMaxMinutes+1, -0.5
	for _, req := range []SessionLimitsSetRequest{{TurnMaxMinutes: &big}, {MaxCostUSD: &neg}, {Budget: &ChildBudget{Turns: -1}}} {
		if req.Validate() == nil {
			t.Errorf("accepted %+v", req)
		}
	}
}
