package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Timeline item budgets. One timeline page travels as one WebSocket message and the daemon closes a socket whose outbound buffer passes MaxOutboundBufferBytes, so every item is bounded before it is stored, streamed or fetched (Paseo agent-timeline-content.ts).
const (
	// TimelineToolCallBudget bounds a tool call item.
	TimelineToolCallBudget = 64 * 1024
	// TimelineItemBudget bounds every other item.
	TimelineItemBudget = 256 * 1024

	boundNodeCost   = 8
	boundMarkerCost = 32
	// boundShortString keeps ids, names, paths and queries whole, so an item keeps its identity across passes.
	boundShortString = 1024
	boundMaxDepth    = 64
)

// TimelineItemBudgetFor returns the size budget for an item of the given type.
func TimelineItemBudgetFor(t TimelineItemType) int {
	if t == TimelineToolCall {
		return TimelineToolCallBudget
	}
	return TimelineItemBudget
}

// BoundTimelineItem returns item unchanged when it fits its budget; otherwise a copy whose largest strings are cut to a shared length with a "…[truncated N]" marker, at their end or, in a tool call's output, between its start and its end, whose oversized data: URLs are replaced by the marker, and whose arrays drop trailing elements that do not fit. Strings up to 1 KiB stay whole. Bounding an already bounded item returns it unchanged. Budgets count string bytes plus a fixed cost per JSON node, so they bound long strings and long arrays but not wide objects.
func BoundTimelineItem(item TimelineItem) TimelineItem {
	budget := TimelineItemBudgetFor(item.Type)
	raw, err := json.Marshal(item)
	if err != nil {
		return item
	}
	// Every JSON node costs at most boundNodeCost and takes at least one byte, so an encoding this small always fits.
	if len(raw)*boundNodeCost <= budget {
		return item
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return item
	}
	size := boundSize{}
	size.measure(tree, 0)
	stringTotal := 0
	for _, n := range size.stringLengths {
		stringTotal += n
	}
	if !size.tooDeep && size.nodeCost+stringTotal <= budget {
		return item
	}
	long := 0
	for _, n := range size.stringLengths {
		if n > boundShortString {
			long++
		}
	}
	// Strings get what structure leaves, but at least half the budget, less a margin for JSON escaping.
	available := budget*15/16 - min(size.nodeCost, budget/2) - boundMarkerCost*long
	stringCap := max(boundShortString, findStringCap(size.stringLengths, available))
	cutToolOutput(tree, stringCap)
	state := boundCut{stringCap: stringCap, remaining: budget}
	cut := state.cut(tree, 0)
	out, err := json.Marshal(cut)
	if err != nil {
		return item
	}
	var bounded TimelineItem
	if err := json.Unmarshal(out, &bounded); err != nil {
		return item
	}
	return bounded
}

// BoundTimelineRow bounds the row's item in place and returns the row.
func BoundTimelineRow(row TimelineRow) TimelineRow {
	row.Item = BoundTimelineItem(row.Item)
	return row
}

type boundSize struct {
	nodeCost      int
	stringLengths []int
	tooDeep       bool
}

func (s *boundSize) measure(v any, depth int) {
	s.nodeCost += boundNodeCost
	if depth > boundMaxDepth {
		s.tooDeep = true
		return
	}
	switch t := v.(type) {
	case string:
		s.stringLengths = append(s.stringLengths, len(t))
	case []any:
		for _, e := range t {
			s.measure(e, depth+1)
		}
	case map[string]any:
		for _, k := range sortedKeys(t) {
			s.nodeCost += len(k)
			s.measure(t[k], depth+1)
		}
	}
}

// findStringCap returns the largest per-string length that keeps all strings, once cut, within available.
func findStringCap(lengths []int, available int) int {
	low, high := 0, 0
	for _, n := range lengths {
		high = max(high, n)
	}
	for low < high {
		c := (low + high + 1) / 2
		total := 0
		for _, n := range lengths {
			total += min(n, c)
		}
		if total <= available {
			low = c
		} else {
			high = c - 1
		}
	}
	return low
}

type boundCut struct {
	stringCap int
	remaining int
}

func (c *boundCut) cut(v any, depth int) any {
	c.remaining -= boundNodeCost
	if depth > boundMaxDepth {
		return "…[truncated]"
	}
	switch t := v.(type) {
	case string:
		s := cutBoundString(t, c.stringCap)
		c.remaining -= len(s)
		return s
	case []any:
		out := make([]any, 0, len(t))
		for _, e := range t {
			before := c.remaining
			next := c.cut(e, depth+1)
			if c.remaining < 0 {
				// Drop this and later elements; a marker element would break typed arrays.
				c.remaining = before
				break
			}
			out = append(out, next)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for _, k := range sortedKeys(t) {
			c.remaining -= len(k)
			// An attachment's data is an opaque payload (base64 or a data: URL); a prefix of it is useless, so an oversized one is replaced whole.
			if str, ok := t[k].(string); ok && k == "data" && len(str) > c.stringCap {
				c.remaining -= boundNodeCost
				marker := truncatedMarker(len(str))
				c.remaining -= len(marker)
				out[k] = marker
				continue
			}
			out[k] = c.cut(t[k], depth+1)
		}
		return out
	}
	return v
}

func cutBoundString(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	// A partial data URL is useless to every reader, so drop it whole.
	if strings.HasPrefix(s, "data:") {
		return truncatedMarker(len(s))
	}
	keep := limit
	for keep > 0 && !utf8.RuneStart(s[keep]) {
		keep--
	}
	// strings.Clone releases the provider's full output instead of keeping it alive through a slice.
	return strings.Clone(s[:keep]) + truncatedMarker(len(s)-keep)
}

// cutToolOutput cuts the output of the tool call that tree encodes. A command says at its end what failed, so its output keeps a quarter from its start and the rest from its end; what the cut leaves is short enough for cutBoundString to keep as it is.
func cutToolOutput(tree any, limit int) {
	item, _ := tree.(map[string]any)
	detail, _ := item["detail"].(map[string]any)
	out, _ := detail["output"].(string)
	if len(out) <= limit || strings.HasPrefix(out, "data:") {
		return
	}
	room := limit - boundMarkerCost
	head := room / 4
	tail := len(out) - (room - head)
	// Cut at line ends, unless a long line would take more than half of a part with it.
	if i := strings.LastIndexByte(out[:head], '\n'); i > head/2 {
		head = i
	}
	if i := strings.IndexByte(out[tail:], '\n'); i >= 0 && i < (len(out)-tail)/2 {
		tail += i + 1
	}
	for head > 0 && !utf8.RuneStart(out[head]) {
		head--
	}
	for tail < len(out) && !utf8.RuneStart(out[tail]) {
		tail++
	}
	detail["output"] = out[:head] + "\n" + truncatedMarker(tail-head) + "\n" + out[tail:]
}

func truncatedMarker(n int) string {
	return "…[truncated " + formatBoundSize(n) + "]"
}

func formatBoundSize(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
