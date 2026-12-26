package protocol

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Timeline item budgets. One timeline page travels as one WebSocket message and the daemon closes a socket whose outbound buffer passes MaxOutboundBufferBytes, so every item is bounded before it is stored, streamed or fetched (Paseo agent-timeline-content.ts).
const (
	// TimelineToolCallBudget bounds a tool call item.
	TimelineToolCallBudget = 64 * 1024
	// TimelineItemBudget bounds every other item.
	TimelineItemBudget = 256 * 1024
	// TimelinePageBudget bounds the JSON of the rows of one page. It is a quarter of MaxOutboundBufferBytes, so a page also fits a connection that still holds other messages.
	TimelinePageBudget = 2 * 1024 * 1024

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

func fitsTimelineBudgetFast(item *TimelineItem, budget int) bool {
	if len(item.Attachments) != 0 || len(item.Todos) != 0 || len(item.PluginData) != 0 ||
		item.Stall != nil || item.Goal != nil || item.AutoReview != nil || item.Restack != nil {
		return false
	}
	// Max structural nodeCost across all remaining scalar/string fields, TurnDiff, TurnUsage, Detail
	// (without RawInput), and bounded small sub-structs (Repeat, Limit, Retry, Handover, Compaction, Cancel)
	// is well under 1536 bytes; leave 2048 bytes of headroom.
	strLen := len(item.Type) + len(item.ID) + len(item.TurnID) + len(item.ProviderMessageID) +
		len(item.Text) + len(item.CallID) + len(item.ToolName) + len(item.ToolStatus) +
		len(item.ErrorCode) + len(item.Severity) + len(item.FromProvider) + len(item.ToProvider) +
		len(item.CheckpointRef) + len(item.EndCheckpointRef) + len(item.TurnModel) +
		len(item.PluginID) + len(item.Title) + len(item.VisualID) + len(item.Interrupted)
	if d := item.Detail; d != nil {
		if len(d.RawInput) != 0 || len(d.Pictures) != 0 {
			return false
		}
		strLen += len(d.Type) + len(d.Command) + len(d.Cwd) + len(d.Output) +
			len(d.FilePath) + len(d.OldString) + len(d.NewString) + len(d.Content) +
			len(d.Query) + len(d.URL) + len(d.SubAgentID) + len(d.Description)
	}
	if r := item.Repeat; r != nil {
		strLen += len(r.Tool)
	}
	if l := item.Limit; l != nil {
		strLen += len(l.StopID) + len(l.Kind) + len(l.Measure) + len(l.TurnID)
	}
	if r := item.Retry; r != nil {
		strLen += len(r.Error)
	}
	if h := item.Handover; h != nil {
		strLen += len(h.FromModel) + len(h.ToModel) + len(h.Error)
	}
	if c := item.Compaction; c != nil {
		strLen += len(c.Trigger) + len(c.Instructions) + len(c.Error)
	}
	if c := item.Cancel; c != nil {
		strLen += len(c.Reason)
	}
	return strLen <= budget-2048
}

// BoundTimelineItem returns item unchanged when it fits its budget; otherwise a copy whose largest strings are cut to a shared length with a "…[truncated N]" marker, at their end or, in a tool call's output, between its start and its end, whose oversized data: URLs are replaced by the marker, and whose arrays drop trailing elements that do not fit. Strings up to 1 KiB stay whole. Bounding an already bounded item returns it unchanged. Budgets count string bytes plus a fixed cost per JSON node, so they bound long strings and long arrays but not wide objects.
func BoundTimelineItem(item TimelineItem) TimelineItem {
	budget := TimelineItemBudgetFor(item.Type)
	if fitsTimelineBudgetFast(&item, budget) {
		return item
	}

	// Zero-allocation exact measurement directly on the struct avoids JSON marshaling
	// on every item that fits (the overwhelming majority) and enables direct struct
	// cutting for common oversized items without arbitrary nested maps.
	var m directMeasure
	m.measureItem(&item)
	if !m.unknownType && !m.tooDeep && m.nodeCost+m.stringTotal <= budget {
		return item
	}
	if !m.unknownType && !m.hasComplex {
		return cutTimelineItemDirect(&item, budget, &m)
	}
	return boundTimelineItemFallback(item, budget)
}

func boundTimelineItemFallback(item TimelineItem, budget int) TimelineItem {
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
	var size boundSize
	size.measure(tree, 0)
	if !size.tooDeep && size.nodeCost+size.stringTotal <= budget {
		return item
	}
	// Strings get what structure leaves, but at least half the budget, less a margin for JSON escaping.
	available := budget*15/16 - min(size.nodeCost, budget/2) - boundMarkerCost*len(size.longLengths)
	stringCap := max(boundShortString, findStringCapSplit(size.longLengths, size.shortTotal, available))
	if item, ok := tree.(map[string]any); ok {
		if detail, ok := item["detail"].(map[string]any); ok {
			if out, ok := detail["output"].(string); ok {
				detail["output"] = cutToolOutput(out, stringCap)
			}
		}
	}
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

// BoundTimelineRowPtr returns row unchanged with zero allocations when its item fits its budget;
// otherwise it returns a pointer to a fresh bounded copy without mutating row.
func BoundTimelineRowPtr(row *TimelineRow) *TimelineRow {
	if row == nil {
		return nil
	}
	budget := TimelineItemBudgetFor(row.Item.Type)
	if fitsTimelineBudgetFast(&row.Item, budget) {
		return row
	}
	var m directMeasure
	m.measureItem(&row.Item)
	if !m.unknownType && !m.tooDeep && m.nodeCost+m.stringTotal <= budget {
		return row
	}
	bounded := *row
	if !m.unknownType && !m.hasComplex {
		bounded.Item = cutTimelineItemDirect(&row.Item, budget, &m)
		return &bounded
	}
	bounded.Item = boundTimelineItemFallback(row.Item, budget)
	return &bounded
}

// directMeasure computes the exact JSON-tree nodeCost and string lengths directly from TimelineItem
// without heap allocations on the fitting fast path.
type directMeasure struct {
	nodeCost     int
	stringTotal  int
	shortTotal   int
	longInline   [8]int
	longCount    int
	longOverflow []int
	tooDeep      bool
	unknownType  bool
	hasComplex   bool
}

func (m *directMeasure) recordLong(n int) {
	if m.longCount < len(m.longInline) {
		m.longInline[m.longCount] = n
	} else {
		if m.longOverflow == nil {
			m.longOverflow = make([]int, len(m.longInline), len(m.longInline)*2)
			copy(m.longOverflow, m.longInline[:])
		}
		m.longOverflow = append(m.longOverflow, n)
	}
	m.longCount++
}

func (m *directMeasure) longs() []int {
	if m.longOverflow != nil {
		return m.longOverflow
	}
	return m.longInline[:m.longCount]
}

func (m *directMeasure) addStr(keyLen int, s string, always bool) {
	if !always && s == "" {
		return
	}
	m.nodeCost += keyLen + boundNodeCost
	n := len(s)
	m.stringTotal += n
	if n > boundShortString {
		m.recordLong(n)
	} else {
		m.shortTotal += n
	}
}

func (m *directMeasure) addScalar(keyLen int, present bool) {
	if present {
		m.nodeCost += keyLen + boundNodeCost
	}
}

func (m *directMeasure) measureAny(v any, depth int) {
	m.nodeCost += boundNodeCost
	if depth > boundMaxDepth {
		m.tooDeep = true
		return
	}
	switch t := v.(type) {
	case nil, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return
	case string:
		n := len(t)
		m.stringTotal += n
		if n > boundShortString {
			m.recordLong(n)
		} else {
			m.shortTotal += n
		}
	case []any:
		for _, e := range t {
			m.measureAny(e, depth+1)
		}
	case map[string]any:
		for k, val := range t {
			m.nodeCost += len(k)
			m.measureAny(val, depth+1)
		}
	default:
		m.unknownType = true
	}
}

const todoItemBaseCost = boundNodeCost + (2 + boundNodeCost) + (7 + boundNodeCost) + (6 + boundNodeCost)

func (m *directMeasure) measureItem(item *TimelineItem) {
	m.nodeCost += boundNodeCost // root object
	m.addStr(4, string(item.Type), true)
	m.addStr(2, item.ID, false)
	m.addStr(6, item.TurnID, false)
	m.addStr(17, item.ProviderMessageID, false)
	m.addStr(4, item.Text, false)
	if len(item.Attachments) > 0 {
		m.nodeCost += 11 + boundNodeCost // "attachments": [...]
		for i := range item.Attachments {
			a := &item.Attachments[i]
			m.nodeCost += boundNodeCost
			m.addStr(4, a.Type, true)
			m.addStr(4, a.Name, false)
			m.addStr(4, a.Path, false)
			m.addStr(8, a.MimeType, false)
			m.addStr(4, a.Data, false)
			m.addStr(5, a.Forge, false)
			m.addScalar(6, a.Number != 0)
			m.addStr(3, a.URL, false)
			m.addStr(11, a.ProjectPath, false)
			m.addStr(10, a.BaseBranch, false)
			m.addStr(10, a.HeadBranch, false)
		}
	}
	m.addStr(6, item.CallID, false)
	m.addStr(8, item.ToolName, false)
	m.addStr(10, string(item.ToolStatus), false)
	if d := item.Detail; d != nil {
		m.nodeCost += 6 + boundNodeCost // "detail": {...}
		m.addStr(4, string(d.Type), true)
		m.addStr(7, d.Command, false)
		m.addStr(3, d.Cwd, false)
		m.addScalar(8, d.ExitCode != nil)
		m.addStr(6, d.Output, false)
		m.addStr(8, d.FilePath, false)
		m.addStr(9, d.OldString, false)
		m.addStr(9, d.NewString, false)
		m.addStr(7, d.Content, false)
		m.addStr(5, d.Query, false)
		m.addStr(3, d.URL, false)
		m.addStr(10, d.SubAgentID, false)
		m.addStr(11, d.Description, false)
		if len(d.Pictures) > 0 {
			m.nodeCost += 8 + boundNodeCost // "pictures"
			for i := range d.Pictures {
				p := &d.Pictures[i]
				m.nodeCost += boundNodeCost
				m.addStr(2, p.ID, true)
				m.addScalar(5, p.Width != 0)
				m.addScalar(6, p.Height != 0)
			}
		}
		if len(d.RawInput) > 0 {
			m.hasComplex = true
			m.nodeCost += 8 // "rawInput"
			m.measureAny(d.RawInput, 2)
		}
	}
	if len(item.Todos) > 0 {
		m.nodeCost += 5 + boundNodeCost + len(item.Todos)*todoItemBaseCost
		strTotal := 0
		shortTotal := 0
		for i := range item.Todos {
			td := &item.Todos[i]
			if n := len(td.ID); n > boundShortString {
				strTotal += n
				m.recordLong(n)
			} else {
				strTotal += n
				shortTotal += n
			}
			if n := len(td.Content); n > boundShortString {
				strTotal += n
				m.recordLong(n)
			} else {
				strTotal += n
				shortTotal += n
			}
			if n := len(td.Status); n > boundShortString {
				strTotal += n
				m.recordLong(n)
			} else {
				strTotal += n
				shortTotal += n
			}
		}
		m.stringTotal += strTotal
		m.shortTotal += shortTotal
	}
	m.addStr(9, item.ErrorCode, false)
	if item.Stall != nil {
		m.hasComplex = true
		m.nodeCost += 5 + boundNodeCost // "stall": {...}
		m.addScalar(7, true)            // "minutes"
		if len(item.Stall.InFlightTools) > 0 {
			m.nodeCost += 13 + boundNodeCost
			for _, s := range item.Stall.InFlightTools {
				m.nodeCost += boundNodeCost
				n := len(s)
				m.stringTotal += n
				if n > boundShortString {
					m.recordLong(n)
				} else {
					m.shortTotal += n
				}
			}
		}
	}
	if r := item.Repeat; r != nil {
		m.hasComplex = true
		m.nodeCost += 6 + boundNodeCost // "repeat": {...}
		m.addStr(4, r.Tool, true)
		m.addScalar(5, true) // "calls"
	}
	if l := item.Limit; l != nil {
		m.hasComplex = true
		m.nodeCost += 5 + boundNodeCost // "limit": {...}
		m.addStr(6, l.StopID, false)
		m.addStr(4, l.Kind, true)
		m.addStr(7, l.Measure, true)
		m.addScalar(5, true) // "limit"
		m.addScalar(4, true) // "used"
		m.addStr(6, l.TurnID, false)
	}
	if r := item.Retry; r != nil {
		m.hasComplex = true
		m.nodeCost += 5 + boundNodeCost // "retry": {...}
		m.addScalar(7, true)            // "attempt"
		m.addScalar(3, true)            // "max"
		m.addScalar(11, true)           // "waitSeconds"
		m.addStr(5, r.Error, false)
	}
	if h := item.Handover; h != nil {
		m.hasComplex = true
		m.nodeCost += 8 + boundNodeCost // "handover": {...}
		m.addStr(9, h.FromModel, false)
		m.addStr(7, h.ToModel, false)
		m.addStr(5, h.Error, false)
	}
	m.addStr(8, item.Severity, false)
	m.addStr(12, item.FromProvider, false)
	m.addStr(10, item.ToProvider, false)
	m.addStr(13, item.CheckpointRef, false)
	m.addStr(16, item.EndCheckpointRef, false)
	if td := item.TurnDiff; td != nil {
		m.nodeCost += 8 + boundNodeCost // "turnDiff": {...}
		m.addScalar(9, true)            // "additions"
		m.addScalar(9, true)            // "deletions"
		m.addScalar(5, true)            // "files"
		m.addScalar(14, td.SharedWorktree)
	}
	m.addScalar(14, item.TurnDurationMs != 0)
	m.addStr(9, item.TurnModel, false)
	if u := item.TurnUsage; u != nil {
		m.nodeCost += 9 + boundNodeCost // "turnUsage": {...}
		m.addScalar(11, u.InputTokens != 0)
		m.addScalar(17, u.CachedInputTokens != 0)
		m.addScalar(12, u.OutputTokens != 0)
		m.addScalar(12, u.TotalCostUSD != 0)
		m.addScalar(22, u.ContextWindowMaxTokens != 0)
		m.addScalar(23, u.ContextWindowUsed != 0)
	}
	m.addScalar(9, item.Streaming)
	m.addStr(8, item.PluginID, false)
	m.addStr(5, item.Title, false)
	if len(item.PluginData) > 0 {
		m.hasComplex = true
		m.nodeCost += 10 // "pluginData"
		m.measureAny(item.PluginData, 1)
	}
	m.addStr(8, item.VisualID, false)
	m.addScalar(12, item.VisualHeight != 0)
	m.addStr(11, item.Interrupted, false)
	if g := item.Goal; g != nil {
		m.hasComplex = true
		m.nodeCost += 4 + boundNodeCost // "goal": {...}
		m.addStr(9, g.Objective, false)
		m.addScalar(4, g.Turn != 0)
		m.addScalar(8, g.MaxTurns != 0)
		m.addScalar(5, g.Turns != 0)
		m.addScalar(10, g.TokensUsed != 0)
		m.addScalar(10, g.DurationMs != 0)
		m.addStr(6, g.Reason, false)
	}
	if ar := item.AutoReview; ar != nil {
		m.hasComplex = true
		m.nodeCost += 10 + boundNodeCost // "autoReview": {...}
		m.addStr(8, string(ar.Decision), true)
		m.addStr(6, string(ar.Source), true)
		m.addStr(8, ar.ToolName, false)
		m.addStr(6, ar.Target, false)
		m.addStr(6, ar.Reason, false)
		m.addScalar(6, ar.Notice)
		m.addStr(8, ar.PluginID, false)
	}
	if c := item.Compaction; c != nil {
		m.hasComplex = true
		m.nodeCost += 10 + boundNodeCost // "compaction": {...}
		m.addStr(7, c.Trigger, true)
		m.addStr(12, c.Instructions, false)
		m.addScalar(12, c.BeforeTokens != 0)
		m.addScalar(11, c.AfterTokens != 0)
		m.addScalar(10, c.DurationMs != 0)
		m.addStr(5, c.Error, false)
		m.addScalar(8, c.Canceled)
		m.addScalar(11, c.SessionLost)
	}
	if c := item.Cancel; c != nil {
		m.hasComplex = true
		m.nodeCost += 6 + boundNodeCost // "cancel": {...}
		m.addStr(6, c.Reason, false)
		m.addScalar(16, c.ReturnToComposer)
	}
	if item.Restack != nil {
		m.hasComplex = true
		m.unknownType = true
	}
}

// cutTimelineItemDirect bounds a TimelineItem without any JSON round-trips when no arbitrary maps or rare nested structs are present.
func cutTimelineItemDirect(item *TimelineItem, budget int, m *directMeasure) TimelineItem {
	longLengths := m.longs()
	available := budget*15/16 - min(m.nodeCost, budget/2) - boundMarkerCost*len(longLengths)
	stringCap := max(boundShortString, findStringCapSplit(longLengths, m.shortTotal, available))
	out := *item
	hasLong := len(longLengths) > 0

	cutField := func(s *string) {
		if hasLong && len(*s) > stringCap {
			*s = cutBoundString(*s, stringCap)
		}
	}

	// Fast path when no slices exist: remaining budget never drops non-slice fields.
	if len(out.Attachments) == 0 && len(out.Todos) == 0 {
		if hasLong {
			if len(out.Type) > stringCap {
				out.Type = TimelineItemType(cutBoundString(string(out.Type), stringCap))
			}
			cutField(&out.ID)
			cutField(&out.TurnID)
			cutField(&out.ProviderMessageID)
			cutField(&out.Text)
			cutField(&out.CallID)
			cutField(&out.ToolName)
			if len(out.ToolStatus) > stringCap {
				out.ToolStatus = ToolCallStatus(cutBoundString(string(out.ToolStatus), stringCap))
			}
			if d := out.Detail; d != nil {
				dc := *d
				if len(dc.Type) > stringCap {
					dc.Type = ToolCallDetailType(cutBoundString(string(dc.Type), stringCap))
				}
				cutField(&dc.Command)
				cutField(&dc.Cwd)
				dc.Output = cutToolOutput(dc.Output, stringCap)
				cutField(&dc.Output)
				cutField(&dc.FilePath)
				cutField(&dc.OldString)
				cutField(&dc.NewString)
				cutField(&dc.Content)
				cutField(&dc.Query)
				cutField(&dc.URL)
				cutField(&dc.SubAgentID)
				cutField(&dc.Description)
				out.Detail = &dc
			}
			cutField(&out.ErrorCode)
			cutField(&out.Severity)
			cutField(&out.FromProvider)
			cutField(&out.ToProvider)
			cutField(&out.CheckpointRef)
			cutField(&out.EndCheckpointRef)
			cutField(&out.TurnModel)
			cutField(&out.PluginID)
			cutField(&out.Title)
			cutField(&out.VisualID)
		}
		return out
	}

	// Track remaining budget in alphabetical JSON key order so array truncation matches boundCut.cut identically.
	remaining := budget - boundNodeCost // root object
	deductStr := func(keyLen int, s *string, always bool) {
		if !always && *s == "" {
			return
		}
		cutField(s)
		remaining -= keyLen + boundNodeCost + len(*s)
	}
	deductScalar := func(keyLen int, present bool) {
		if present {
			remaining -= keyLen + boundNodeCost
		}
	}

	// "attachments" is first alphabetically among present fields here.
	if len(out.Attachments) > 0 {
		remaining -= 11 + boundNodeCost // "attachments": [...]
		kept := make([]SessionAttachment, 0, len(out.Attachments))
		for i := range out.Attachments {
			before := remaining
			a := out.Attachments[i]
			remaining -= boundNodeCost
			deductStr(10, &a.BaseBranch, false)
			if a.Data != "" {
				if len(a.Data) > stringCap {
					a.Data = truncatedMarker(len(a.Data))
				}
				remaining -= 4 + boundNodeCost + len(a.Data)
			}
			deductStr(5, &a.Forge, false)
			deductStr(10, &a.HeadBranch, false)
			deductStr(8, &a.MimeType, false)
			deductStr(4, &a.Name, false)
			deductScalar(6, a.Number != 0)
			deductStr(4, &a.Path, false)
			deductStr(11, &a.ProjectPath, false)
			deductStr(4, &a.Type, true)
			deductStr(3, &a.URL, false)
			if remaining < 0 {
				remaining = before
				break
			}
			kept = append(kept, a)
		}
		out.Attachments = kept
	}

	// Keys alphabetically between "attachments" and "todos":
	deductStr(6, &out.CallID, false)
	deductStr(13, &out.CheckpointRef, false)
	if d := out.Detail; d != nil {
		dc := *d
		remaining -= 6 + boundNodeCost
		deductStr(7, &dc.Command, false)
		deductStr(7, &dc.Content, false)
		deductStr(3, &dc.Cwd, false)
		deductStr(11, &dc.Description, false)
		deductScalar(8, dc.ExitCode != nil)
		deductStr(8, &dc.FilePath, false)
		deductStr(9, &dc.NewString, false)
		deductStr(9, &dc.OldString, false)
		if hasLong {
			dc.Output = cutToolOutput(dc.Output, stringCap)
		}
		deductStr(6, &dc.Output, false)
		deductStr(5, &dc.Query, false)
		deductStr(10, &dc.SubAgentID, false)
		if hasLong && len(dc.Type) > stringCap {
			dc.Type = ToolCallDetailType(cutBoundString(string(dc.Type), stringCap))
		}
		remaining -= 4 + boundNodeCost + len(dc.Type)
		deductStr(3, &dc.URL, false)
		out.Detail = &dc
	}
	deductStr(16, &out.EndCheckpointRef, false)
	deductStr(9, &out.ErrorCode, false)
	deductStr(12, &out.FromProvider, false)
	deductStr(2, &out.ID, false)
	deductStr(8, &out.PluginID, false)
	deductStr(17, &out.ProviderMessageID, false)
	deductStr(8, &out.Severity, false)
	deductScalar(9, out.Streaming)
	deductStr(4, &out.Text, false)
	deductStr(5, &out.Title, false)
	deductStr(10, &out.ToProvider, false)

	// "todos"
	if len(out.Todos) > 0 {
		remaining -= 5 + boundNodeCost // "todos": [...]
		if !hasLong {
			// No string exceeds stringCap: scan for prefix length and clone once.
			keep := 0
			for i := range out.Todos {
				td := &out.Todos[i]
				cost := todoItemBaseCost + len(td.ID) + len(td.Content) + len(td.Status)
				if remaining-cost < 0 {
					break
				}
				remaining -= cost
				keep++
			}
			out.Todos = slices.Clone(out.Todos[:keep])
		} else {
			kept := make([]TodoItem, 0, min(len(out.Todos), max(1, remaining/todoItemBaseCost)))
			for i := range out.Todos {
				before := remaining
				td := out.Todos[i]
				cutField(&td.ID)
				cutField(&td.Content)
				cutField(&td.Status)
				remaining -= todoItemBaseCost + len(td.ID) + len(td.Content) + len(td.Status)
				if remaining < 0 {
					remaining = before
					break
				}
				kept = append(kept, td)
			}
			out.Todos = kept
		}
	}

	// Keys alphabetically after "todos" (no arrays follow, so only string cutting matters):
	if hasLong {
		cutField(&out.ToolName)
		if len(out.ToolStatus) > stringCap {
			out.ToolStatus = ToolCallStatus(cutBoundString(string(out.ToolStatus), stringCap))
		}
		cutField(&out.TurnID)
		cutField(&out.TurnModel)
		if len(out.Type) > stringCap {
			out.Type = TimelineItemType(cutBoundString(string(out.Type), stringCap))
		}
		cutField(&out.VisualID)
	}
	return out
}

type boundSize struct {
	nodeCost    int
	stringTotal int
	shortTotal  int
	longLengths []int
	tooDeep     bool
}

func (s *boundSize) measure(v any, depth int) {
	s.nodeCost += boundNodeCost
	if depth > boundMaxDepth {
		s.tooDeep = true
		return
	}
	switch t := v.(type) {
	case string:
		n := len(t)
		s.stringTotal += n
		if n > boundShortString {
			s.longLengths = append(s.longLengths, n)
		} else {
			s.shortTotal += n
		}
	case []any:
		for _, e := range t {
			s.measure(e, depth+1)
		}
	case map[string]any:
		// Measuring totals is order-independent; no key sorting needed.
		for k, val := range t {
			s.nodeCost += len(k)
			s.measure(val, depth+1)
		}
	}
}

// findStringCapSplit returns the largest per-string length >= boundShortString (or 0 if none fits)
// that keeps all strings, once cut, within available. Short strings (<= boundShortString) are
// pre-summed in shortTotal because they are never cut above boundShortString.
func findStringCapSplit(longLengths []int, shortTotal, available int) int {
	if len(longLengths) == 0 {
		return 0
	}
	rem := available - shortTotal
	if rem <= 0 {
		return 0
	}
	if len(longLengths) == 1 {
		return min(longLengths[0], rem)
	}
	low, high := 0, 0
	sum := 0
	for _, n := range longLengths {
		sum += n
		if n > high {
			high = n
		}
	}
	if sum <= rem {
		return high
	}
	for low < high {
		c := (low + high + 1) / 2
		total := 0
		for _, n := range longLengths {
			total += min(n, c)
		}
		if total <= rem {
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
	// Build into a single fresh allocation so the provider's full output is released.
	var markerBuf [40]byte
	marker := appendTruncatedMarker(markerBuf[:0], len(s)-keep)
	var b strings.Builder
	b.Grow(keep + len(marker))
	b.WriteString(s[:keep])
	b.Write(marker)
	return b.String()
}

// cutToolOutput cuts the output of a tool call to limit. A command says at its end what failed, so its output keeps a quarter from its start and the rest from its end; what the cut leaves is short enough for cutBoundString to keep as it is.
func cutToolOutput(out string, limit int) string {
	if len(out) <= limit || strings.HasPrefix(out, "data:") {
		return out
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
	var markerBuf [40]byte
	marker := appendTruncatedMarker(markerBuf[:0], tail-head)
	var b strings.Builder
	b.Grow(head + 1 + len(marker) + 1 + len(out) - tail)
	b.WriteString(out[:head])
	b.WriteByte('\n')
	b.Write(marker)
	b.WriteByte('\n')
	b.WriteString(out[tail:])
	return b.String()
}

func appendTruncatedMarker(b []byte, n int) []byte {
	b = append(b, "…[truncated "...)
	switch {
	case n < 1024:
		b = strconv.AppendInt(b, int64(n), 10)
		b = append(b, " B]"...)
	case n < 1024*1024:
		b = strconv.AppendFloat(b, float64(n)/1024, 'f', 1, 64)
		b = append(b, " KB]"...)
	default:
		b = strconv.AppendFloat(b, float64(n)/(1024*1024), 'f', 1, 64)
		b = append(b, " MB]"...)
	}
	return b
}

func truncatedMarker(n int) string {
	var buf [40]byte
	return string(appendTruncatedMarker(buf[:0], n))
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
