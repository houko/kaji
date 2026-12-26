package delimited

import (
	"strconv"
	"strings"
	"testing"
)

func buildBenchCSV(rows int, sep byte, decimalComma bool) string {
	var b strings.Builder
	b.Grow(rows * 96)
	b.WriteString("\ufeffid")
	for _, h := range []string{"name", "category", "region", "price", "qty", "status", "owner", "updated_at", "notes"} {
		b.WriteByte(sep)
		b.WriteString(h)
	}
	b.WriteString("\r\n")
	for i := range rows {
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteByte(sep)
		b.WriteString("Item-")
		b.WriteString(strconv.Itoa(i))
		b.WriteByte(sep)
		switch i % 4 {
		case 0:
			b.WriteString("hardware")
		case 1:
			b.WriteString("software")
		case 2:
			b.WriteString("services")
		default:
			b.WriteString("logistics")
		}
		b.WriteByte(sep)
		b.WriteString("us-west-2")
		b.WriteByte(sep)
		if decimalComma {
			b.WriteString(strconv.Itoa(10 + (i % 900)))
			b.WriteString(",50")
		} else {
			b.WriteString(strconv.Itoa(10 + (i % 900)))
			b.WriteString(".50")
		}
		b.WriteByte(sep)
		b.WriteString(strconv.Itoa((i % 50) + 1))
		b.WriteByte(sep)
		b.WriteString("active")
		b.WriteByte(sep)
		b.WriteString("alice@example.com")
		b.WriteByte(sep)
		b.WriteString("2026-12-26T00:00:00Z")
		b.WriteByte(sep)
		switch i % 10 {
		case 0:
			b.WriteString(`"quoted ""escaped"" note, extra"`)
		case 5:
			b.WriteString("\"multiline\nnote body\"")
		default:
			b.WriteString("standard note text")
		}
		b.WriteString("\r\n")
	}
	return b.String()
}

var (
	benchCSV10k      = buildBenchCSV(10000, ',', false)
	benchTSV10k      = buildBenchCSV(10000, '\t', false)
	benchSemiCSV10k  = buildBenchCSV(10000, ';', true)
	benchTable10k    = Parse(benchCSV10k, false)
	benchTable10kRow = len(benchTable10k.Rows)
)

func BenchmarkParse10kCSV(b *testing.B) {
	b.ReportAllocs()
	b.SetBytes(int64(len(benchCSV10k)))
	b.ResetTimer()
	var sink *Table
	for range b.N {
		sink = Parse(benchCSV10k, false)
	}
	if len(sink.Rows) != 10000 {
		b.Fatalf("rows = %d, want 10000", len(sink.Rows))
	}
}

func BenchmarkParse10kTSV(b *testing.B) {
	b.ReportAllocs()
	b.SetBytes(int64(len(benchTSV10k)))
	b.ResetTimer()
	var sink *Table
	for range b.N {
		sink = Parse(benchTSV10k, true)
	}
	if len(sink.Rows) != 10000 {
		b.Fatalf("rows = %d, want 10000", len(sink.Rows))
	}
}

func BenchmarkParse10kSemicolonCSV(b *testing.B) {
	b.ReportAllocs()
	b.SetBytes(int64(len(benchSemiCSV10k)))
	b.ResetTimer()
	var sink *Table
	for range b.N {
		sink = Parse(benchSemiCSV10k, false)
	}
	if len(sink.Rows) != 10000 {
		b.Fatalf("rows = %d, want 10000", len(sink.Rows))
	}
}

func BenchmarkSeparatorSniff(b *testing.B) {
	text := strings.TrimPrefix(benchSemiCSV10k, "\ufeff")
	b.ReportAllocs()
	b.ResetTimer()
	var sink byte
	for range b.N {
		sink = separator(text)
	}
	if sink != ';' {
		b.Fatalf("separator = %q, want ';'", sink)
	}
}

func BenchmarkFind10k(b *testing.B) {
	if benchTable10kRow != 10000 {
		b.Fatalf("unexpected row count %d", benchTable10kRow)
	}
	// Queries at start, middle, and end of the 10k-row CSV.
	queries := [][2]int{
		{2, 15},
		{5500, 42},
		{10900, 60},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for range b.N {
		for _, q := range queries {
			row, col, ok := benchTable10k.Find(q[0], q[1])
			if !ok {
				b.Fatalf("Find(%d, %d) failed", q[0], q[1])
			}
			sink += row + col
		}
	}
	if sink == 0 {
		b.Fatal("unexpected zero sink")
	}
}
