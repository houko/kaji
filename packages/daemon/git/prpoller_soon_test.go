//go:build !js

package git

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestChangeRequestPollerSoon(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := NewChangeRequestPoller()
		var reads atomic.Int32
		var down atomic.Bool
		p.Observe("k", "h", time.Hour, func(context.Context) error {
			reads.Add(1)
			if down.Load() {
				return errors.New("down")
			}
			return nil
		})
		p.Start()
		defer p.Stop()
		at := func(d time.Duration, want int32, what string) {
			t.Helper()
			time.Sleep(d)
			synctest.Wait()
			if got := reads.Load(); got != want {
				t.Fatalf("%s: %d reads, want %d", what, got, want)
			}
		}
		at(30*time.Second, 1, "the first read")
		p.Soon("k")
		p.Soon("k")
		at(2*time.Second, 2, "asked for")
		p.Soon("k")
		at(time.Second, 2, "right after a read")
		at(6*time.Second, 3, "after the gap")
		down.Store(true)
		p.Soon("k")
		at(7*time.Second, 4, "a read that fails")
		p.Soon("k")
		at(time.Minute, 4, "a key that fails keeps its backoff")
		p.Soon("unknown")
	})
}
