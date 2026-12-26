//go:build !js

package store

import (
	"testing"
	"time"
)

func TestCloudChargesSurviveAReopen(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	open := CloudCharge{NodeID: "open", Provider: "gcp", HourlyUSD: 0.042984, StartedAt: now.Add(-72 * time.Hour)}
	ended := CloudCharge{NodeID: "ended", Provider: "aws", HourlyUSD: 0.1, StartedAt: now.Add(-time.Hour)}
	old := CloudCharge{NodeID: "old", Provider: "aws", HourlyUSD: 0.1, StartedAt: now.Add(-72 * time.Hour), EndedAt: now.Add(-48 * time.Hour)}
	for _, c := range []CloudCharge{open, ended, old} {
		if err := st.SaveCloudCharge(c); err != nil {
			t.Fatal(err)
		}
	}
	ended.EndedAt = now
	if err := st.SaveCloudCharge(ended); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.ListCloudCharges(now.Add(-24 * time.Hour))
	if err != nil || len(got) != 2 || got[0] != open || got[1] != ended {
		t.Fatalf("charges = %+v %v", got, err)
	}
}
