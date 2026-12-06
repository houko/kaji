//go:build !js

package git

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestChangeRequestPollerStretchesIntervals(t *testing.T) {
	p := NewChangeRequestPoller()
	p.Interval = 20 * time.Millisecond
	p.Tick = 5 * time.Millisecond
	var asked atomic.Int64
	p.Stretch = func(d time.Duration) time.Duration {
		asked.Store(int64(d))
		return time.Hour
	}
	p.Start()
	defer p.Stop()

	var reads atomic.Int32
	p.Observe("a", "github.com", 0, func(ctx context.Context) error {
		reads.Add(1)
		return nil
	})
	time.Sleep(150 * time.Millisecond)
	if n := reads.Load(); n != 1 {
		t.Fatalf("a stretched key was read %d times in 150ms, want once", n)
	}
	if got := time.Duration(asked.Load()); got != p.Interval {
		t.Fatalf("Stretch got %v, want the key's interval %v", got, p.Interval)
	}
}
