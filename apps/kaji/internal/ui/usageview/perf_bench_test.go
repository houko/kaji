package usageview

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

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
