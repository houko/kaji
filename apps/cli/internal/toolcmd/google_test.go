//go:build !js

package toolcmd

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGoogleCreate(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.FixedZone("JST", 9*3600))
	for _, c := range []struct {
		product  protocol.GoogleWorkProduct
		start    string
		duration time.Duration
		fails    string
	}{
		{protocol.GoogleWorkDocs, "", 0, ""},
		{protocol.GoogleWorkDocs, "2027-01-02 10:00", 0, "only for calendar"},
		{protocol.GoogleWorkMeet, "2027-01-02 10:00", 45 * time.Minute, ""},
		{protocol.GoogleWorkMeet, "", time.Hour, "--start is required"},
		{protocol.GoogleWorkCalendar, "tomorrow", time.Hour, "must look like"},
		{protocol.GoogleWorkCalendar, "2027-01-01 11:00", time.Hour, "in the future"},
		{protocol.GoogleWorkCalendar, "2027-01-02 10:00", 25 * time.Hour, "--duration"},
		{protocol.GoogleWorkGmail, "", 0, "mail draft"},
	} {
		req, err := googleCreate(c.product, "Plan", c.start, c.duration, now)
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) {
				t.Errorf("%+v: %v", c, err)
			}
			continue
		}
		if err != nil || req.Title != "Plan" {
			t.Errorf("%+v: %+v %v", c, req, err)
		}
		if c.start != "" && (!req.Start.Equal(time.Date(2027, 1, 2, 10, 0, 0, 0, now.Location())) || req.DurationSec != 45*60) {
			t.Errorf("event = %+v", req)
		}
	}
}

func TestGoogleProduct(t *testing.T) {
	if p, err := googleProduct("docs"); err != nil || p != protocol.GoogleWorkDocs {
		t.Fatalf("docs = %q %v", p, err)
	}
	if _, err := googleProduct("word"); err == nil || !strings.Contains(err.Error(), "drive, docs") {
		t.Fatalf("unknown product: %v", err)
	}
}
