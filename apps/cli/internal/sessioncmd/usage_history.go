//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type dayKeyEntry struct {
	code uint32
	str  string
}

var (
	dayKeyCache       [64]atomic.Pointer[dayKeyEntry]
	usageTableBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 2048)
			return &b
		},
	}
)

func formatLocalDateOnly(t time.Time) string {
	y, m, d := t.Local().Date()
	if y < 0 || y > 9999 {
		return t.Local().Format(time.DateOnly)
	}
	code := uint32(y*372 + int(m)*31 + d)
	slot := &dayKeyCache[code&63]
	if e := slot.Load(); e != nil && e.code == code {
		return e.str
	}
	var buf [10]byte
	buf[0] = byte('0' + y/1000)
	buf[1] = byte('0' + (y/100)%10)
	buf[2] = byte('0' + (y/10)%10)
	buf[3] = byte('0' + y%10)
	buf[4] = '-'
	buf[5] = byte('0' + int(m)/10)
	buf[6] = byte('0' + int(m)%10)
	buf[7] = '-'
	buf[8] = byte('0' + d/10)
	buf[9] = byte('0' + d%10)
	s := string(buf[:])
	slot.Store(&dayKeyEntry{code: code, str: s})
	return s
}

// usageHistoryKeys name the groups of kaji usage history --by.
var usageHistoryKeys = map[string]func(protocol.UsageHistoryRow) string{
	"day":      func(r protocol.UsageHistoryRow) string { return formatLocalDateOnly(r.Start) },
	"provider": func(r protocol.UsageHistoryRow) string { return r.Provider },
	"model":    func(r protocol.UsageHistoryRow) string { return r.Provider + "/" + cmp.Or(r.Model, "default") },
	"project":  func(r protocol.UsageHistoryRow) string { return cmp.Or(r.Project, r.ProjectID, "-") },
}

func newUsageHistoryCmd() *cobra.Command {
	var days int
	var by string
	cmd := &cobra.Command{
		Use:   "history",
		Short: "Show the tokens and spend of past turns by day, provider, model or project",
		Long:  "Show the tokens and spend of the turns that ended in the last days, today included, by day, provider, model or project. Input leaves out what the model read from its cache, which has a column of its own. Deleted sessions stay counted.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			key := usageHistoryKeys[by]
			if key == nil {
				return fmt.Errorf("--by takes day, provider, model or project, not %q", by)
			}
			if days < 1 || days > protocol.MaxUsageHistoryPeriods {
				return fmt.Errorf("--days takes 1 to %d", protocol.MaxUsageHistoryPeriods)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			history, err := cl.UsageHistory(ctx, protocol.UsageHistoryDays(time.Now(), days))
			if err != nil {
				return err
			}
			rows := history.Totals(key)
			if by != "day" {
				protocol.SortUsageTotals(rows)
			}
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = r.Key
			}
			cmdutil.PrintOutputIDs(rows, ids, func() { writeUsageHistory(os.Stdout, rows, by, history.Since) })
			return nil
		},
	}
	cmd.Flags().IntVar(&days, "days", 30, "Number of days, today included")
	cmd.Flags().StringVar(&by, "by", "day", "Group by day, provider, model or project")
	cmdutil.AddOnFlag(cmd)
	return cmd
}

const usageSpaces = "                                                                "

func appendUsageSpaces(dst []byte, n int) []byte {
	for n > len(usageSpaces) {
		dst = append(dst, usageSpaces...)
		n -= len(usageSpaces)
	}
	if n > 0 {
		dst = append(dst, usageSpaces[:n]...)
	}
	return dst
}

func usageRuneLen(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return utf8.RuneCountInString(s)
		}
	}
	return len(s)
}

func int64Digits(v int64) int {
	n := 1
	if v < 0 {
		n++
		if v == -1<<63 {
			return 20
		}
		v = -v
	}
	for v >= 10 {
		v /= 10
		n++
	}
	return n
}

func appendCost(dst []byte, costUSD float64) []byte {
	if costUSD <= 0 {
		return append(dst, '-')
	}
	dst = append(dst, '$')
	return strconv.AppendFloat(dst, costUSD, 'f', 2, 64)
}

func writeUsageHistory(w io.Writer, groups []protocol.UsageTotal, by string, since *time.Time) {
	if since == nil {
		_, _ = io.WriteString(w, "No turn has been recorded yet.\n")
		return
	}
	if len(groups) == 0 {
		_, _ = io.WriteString(w, "No turn ended in these days.\n")
		return
	}
	header0 := strings.ToUpper(by)
	var widths [6]int
	widths[0] = max(usageRuneLen(header0), len("total"))
	widths[1] = len("TURNS")
	widths[2] = len("INPUT")
	widths[3] = len("CACHED")
	widths[4] = len("OUTPUT")
	widths[5] = len("COST")

	total := protocol.UsageTotal{Key: "total"}
	var costScratch [32]byte
	for i := range groups {
		g := &groups[i]
		total.Turns += g.Turns
		total.InputTokens += g.InputTokens
		total.CachedInputTokens += g.CachedInputTokens
		total.OutputTokens += g.OutputTokens
		total.CostUSD += g.CostUSD
		if l := usageRuneLen(g.Key); l > widths[0] {
			widths[0] = l
		}
		if l := int64Digits(int64(g.Turns)); l > widths[1] {
			widths[1] = l
		}
		if l := int64Digits(g.InputTokens); l > widths[2] {
			widths[2] = l
		}
		if l := int64Digits(g.CachedInputTokens); l > widths[3] {
			widths[3] = l
		}
		if l := int64Digits(g.OutputTokens); l > widths[4] {
			widths[4] = l
		}
		if g.CostUSD > 0 {
			if l := len(appendCost(costScratch[:0], g.CostUSD)); l > widths[5] {
				widths[5] = l
			}
		}
	}
	if l := int64Digits(int64(total.Turns)); l > widths[1] {
		widths[1] = l
	}
	if l := int64Digits(total.InputTokens); l > widths[2] {
		widths[2] = l
	}
	if l := int64Digits(total.CachedInputTokens); l > widths[3] {
		widths[3] = l
	}
	if l := int64Digits(total.OutputTokens); l > widths[4] {
		widths[4] = l
	}
	if total.CostUSD > 0 {
		if l := len(appendCost(costScratch[:0], total.CostUSD)); l > widths[5] {
			widths[5] = l
		}
	}
	for i := range widths {
		widths[i] += 2 // tabwriter padding = 2
	}

	bp := usageTableBufPool.Get().(*[]byte)
	buf := (*bp)[:0]
	rowWidth := widths[0] + widths[1] + widths[2] + widths[3] + widths[4] + widths[5] + 1
	est := (len(groups)+2)*rowWidth + 40
	if cap(buf) < est {
		buf = make([]byte, 0, est)
	}
	writeCellStr := func(col int, s string, runeLen int) {
		buf = appendUsageSpaces(buf, widths[col]-runeLen)
		buf = append(buf, s...)
	}
	writeCellInt := func(col int, v int64) {
		var tmp [24]byte
		d := strconv.AppendInt(tmp[:0], v, 10)
		buf = appendUsageSpaces(buf, widths[col]-len(d))
		buf = append(buf, d...)
	}
	// Header row
	writeCellStr(0, header0, usageRuneLen(header0))
	writeCellStr(1, "TURNS", 5)
	writeCellStr(2, "INPUT", 5)
	writeCellStr(3, "CACHED", 6)
	writeCellStr(4, "OUTPUT", 6)
	writeCellStr(5, "COST", 4)
	buf = append(buf, '\n')

	writeRow := func(g *protocol.UsageTotal) {
		writeCellStr(0, g.Key, usageRuneLen(g.Key))
		writeCellInt(1, int64(g.Turns))
		writeCellInt(2, g.InputTokens)
		writeCellInt(3, g.CachedInputTokens)
		writeCellInt(4, g.OutputTokens)
		c := appendCost(costScratch[:0], g.CostUSD)
		buf = appendUsageSpaces(buf, widths[5]-len(c))
		buf = append(buf, c...)
		buf = append(buf, '\n')
	}
	for i := range groups {
		writeRow(&groups[i])
	}
	writeRow(&total)
	buf = append(buf, "Recorded since "...)
	buf = append(buf, formatLocalDateOnly(*since)...)
	buf = append(buf, ".\n"...)
	_, _ = w.Write(buf)
	if cap(buf) <= 64*1024 {
		*bp = buf[:0]
		usageTableBufPool.Put(bp)
	}
}
