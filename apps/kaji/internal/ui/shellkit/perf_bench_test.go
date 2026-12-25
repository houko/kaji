package shellkit

import (
	"testing"
	"time"
)

func TestShortDuration(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-5 * time.Second, "0s"},
		{0, "0s"},
		{15 * time.Second, "15s"},
		{59 * time.Second, "59s"},
		{time.Minute, "1m"},
		{42 * time.Minute, "42m"},
		{time.Hour, "1h"},
		{47 * time.Hour, "47h"},
		{48 * time.Hour, "2d"},
		{99 * 24 * time.Hour, "99d"},
		{100 * 24 * time.Hour, "100d"},
		{365 * 24 * time.Hour, "365d"},
	}
	for _, tc := range cases {
		if got := ShortDuration(tc.d); got != tc.want {
			t.Errorf("ShortDuration(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func BenchmarkShortDuration(b *testing.B) {
	ds := []time.Duration{
		15 * time.Second,
		42 * time.Minute,
		18 * time.Hour,
		96 * time.Hour,
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, d := range ds {
			sink = ShortDuration(d)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkTildePath(b *testing.B) {
	paths := []string{
		"/Users/e-hu/Workspace/yldm/kaji/apps/kaji/internal/ui/shellkit/shellkit.go",
		"/tmp/kaji-daemon.log",
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, p := range paths {
			sink = TildePath(p)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}
