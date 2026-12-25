package usageview

import (
	"math"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFormatPercentAndMetricValue(t *testing.T) {
	negZero := math.Copysign(0, -1)
	pctCases := []struct {
		in   float64
		want string
	}{
		{0, "0%"},
		{negZero, "-0%"},
		{25, "25%"},
		{42.5, "42.5%"},
		{100, "100%"},
		{125, "125%"},
		{-5, "-5%"},
	}
	for _, tc := range pctCases {
		if got := FormatPercent(tc.in); got != tc.want {
			t.Errorf("FormatPercent(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
	metricCases := []struct {
		in   protocol.UsageMetric
		want string
	}{
		{protocol.UsageMetric{Label: "5h", UsedPercent: 64.5}, "5h: 64.5%"},
		{protocol.UsageMetric{Label: "5h", UsedPercent: 50}, "5h: 50%"},
		{protocol.UsageMetric{Label: "Spend", Used: 12.3456, Unit: "usd"}, "Spend: $12.3456"},
		{protocol.UsageMetric{Label: "Tokens", Used: 150000, Unit: "tok"}, "Tokens: 150000 tok"},
		{protocol.UsageMetric{Label: "Requests", Used: 12.5, Unit: "req"}, "Requests: 12.50 req"},
	}
	for _, tc := range metricCases {
		if got := FormatMetricValue(tc.in); got != tc.want {
			t.Errorf("FormatMetricValue(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func BenchmarkFormatPercent(b *testing.B) {
	vals := []float64{0, 25, 42.5, 78.3, 100}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, v := range vals {
			sink = FormatPercent(v)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}

func BenchmarkFormatMetricValue(b *testing.B) {
	metrics := []protocol.UsageMetric{
		{Label: "5h", UsedPercent: 64.5},
		{Label: "Spend", Used: 12.3456, Unit: "usd"},
		{Label: "Tokens", Used: 150000, Unit: "tok"},
		{Label: "Requests", Used: 12.5, Unit: "req"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for range b.N {
		for _, m := range metrics {
			sink = FormatMetricValue(m)
		}
	}
	if sink == "" {
		b.Fatal("unexpected empty")
	}
}
