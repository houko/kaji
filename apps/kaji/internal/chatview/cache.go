package chatview

import (
	"sync"
	"time"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	minCachedChatRows = 64
	projCacheSlots    = 16
)

var (
	projCacheMu   sync.RWMutex
	projCache     [projCacheSlots]*projCacheEntry
	projCacheNext int

	phoneCacheMu   sync.RWMutex
	phoneCache     [projCacheSlots]*phoneCacheEntry
	phoneCacheNext int
)

type cachedTurnCheck struct {
	hostSeq       int64
	lastSeq       int64
	expanded      bool
	held          bool
	checkExpanded bool
}

type cachedPinnedCheck struct {
	key string
	val bool
}

// projCacheEntry is immutable once inserted into projCache so concurrent readers can safely
// reuse settledEntries (and fullEntries[:n:n] on exact full hits) without data races.
type projCacheEntry struct {
	ptr            *protocol.TimelineRow
	display        Display
	settledLen     int
	settledRawHash uint64
	settledDetHash uint64
	hasPinned      bool
	hasHeld        bool
	turns          []cachedTurnCheck
	pinned         []cachedPinnedCheck
	settledEntries []Entry

	// Optional full snapshot (settled + tail) for exact re-render hits.
	fullLen         int
	fullOpen        bool
	fullTailRawHash uint64
	fullTailDetHash uint64
	fullTailTurns   []cachedTurnCheck
	fullTailPinned  []cachedPinnedCheck
	fullEntries     []Entry
}

type phoneTurnCheck struct {
	turn     int64
	unfolded bool
}

// phoneCacheEntry is immutable once inserted into phoneCache.
type phoneCacheEntry struct {
	ptr            *protocol.TimelineRow
	settledLen     int
	settledRawHash uint64
	settledDetHash uint64
	lastTime       time.Time
	turns          []phoneTurnCheck
	settledEntries []PhoneEntry

	// Optional full snapshot (settled + tail) for exact re-render hits.
	fullLen         int
	fullOpen        bool
	fullWorking     bool
	fullTailRawHash uint64
	fullTailDetHash uint64
	fullTailTurns   []phoneTurnCheck
	fullEntries     []PhoneEntry
}

func strSig(s string) uint64 {
	return uint64(uintptr(unsafe.Pointer(unsafe.StringData(s)))) ^ (uint64(len(s)) << 37)
}

// hashRowsSlice computes a fast 128-bit digest over all fields of rows (and dereferenced
// Detail / TurnDiff fields) using two independent accumulator lanes to maximize ILP.
func hashRowsSlice(rows []protocol.TimelineRow) (uint64, uint64) {
	if len(rows) == 0 {
		return 0, 0
	}
	var h1 uint64 = 0x517cc1b727220a95 ^ uint64(len(rows))
	var h2 uint64 = 0x9e3779b97f4a7c15 ^ uint64(len(rows))<<32
	for i := range rows {
		r := &rows[i]
		it := &r.Item
		// Lane 1: row metadata + identity/type/text string headers.
		x := uint64(r.Sequence) ^ uint64(r.Epoch)<<48 ^ uint64(r.Timestamp.UnixNano())
		if r.Retired {
			x ^= 0x100000001
		}
		x ^= strSig(string(it.Type))
		x ^= (strSig(it.TurnID) << 7) | (strSig(it.TurnID) >> 57)
		x ^= (strSig(it.Text) << 19) | (strSig(it.Text) >> 45)
		h1 = (h1 ^ x) * 0xbf58476d1ce4e5b9

		// Lane 2: tool/reply fields + dereferenced Detail / TurnDiff.
		y := uint64(it.TurnDurationMs) ^ uint64(len(it.Attachments))<<32 ^ uint64(len(it.Todos))<<48
		if it.Streaming {
			y ^= 1
		}
		y ^= strSig(it.ToolName)
		y ^= (strSig(string(it.ToolStatus)) << 11) | (strSig(string(it.ToolStatus)) >> 53)
		y ^= (strSig(it.ProviderMessageID) << 23) | (strSig(it.ProviderMessageID) >> 41)
		if d := it.Detail; d != nil {
			y ^= uint64(uintptr(unsafe.Pointer(d))) ^ ((strSig(string(d.Type)) << 13) | (strSig(string(d.Type)) >> 51)) ^ ((strSig(d.FilePath) << 29) | (strSig(d.FilePath) >> 35))
		}
		if td := it.TurnDiff; td != nil {
			y ^= uint64(uintptr(unsafe.Pointer(td))) ^ uint64(td.Files)<<16
		}
		if it.Title != "" || it.VisualID != "" || it.ErrorCode != "" || it.Goal != nil || it.Compaction != nil || it.Restack != nil {
			y ^= strSig(it.Title) ^ (strSig(it.VisualID) << 5) ^ (strSig(it.ErrorCode) << 17)
			y ^= uint64(uintptr(unsafe.Pointer(it.Goal))) ^ uint64(uintptr(unsafe.Pointer(it.Compaction))) ^ uint64(uintptr(unsafe.Pointer(it.Restack)))
		}
		h2 = (h2 ^ y) * 0x94d049bb133111eb
	}
	return h1, h2
}

func findLastTurnStart(rows []protocol.TimelineRow) int {
	for i := len(rows) - 1; i > 0; i-- {
		if isTurnBoundary(&rows[i-1], &rows[i]) {
			return i
		}
	}
	return 0
}

func findLastPhoneTurnStart(rows []protocol.TimelineRow) int {
	for i := len(rows) - 1; i > 0; i-- {
		if isTurnTriggerPtr(&rows[i]) || !continuesTurnPtr(&rows[i-1], &rows[i]) {
			return i
		}
	}
	return 0
}

func checksMatch(turns []cachedTurnCheck, pinnedChecks []cachedPinnedCheck, expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) bool {
	for i := range turns {
		t := &turns[i]
		if held != nil && held(t.hostSeq, t.lastSeq) != t.held {
			return false
		}
		if t.checkExpanded {
			open := expanded != nil && expanded(t.hostSeq)
			if open != t.expanded {
				return false
			}
		}
	}
	if pinned != nil {
		for i := range pinnedChecks {
			if pinned(pinnedChecks[i].key) != pinnedChecks[i].val {
				return false
			}
		}
	}
	return true
}

func (c *projCacheEntry) matchesSettledCallbacks(expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) bool {
	if c.hasPinned != (pinned != nil) || c.hasHeld != (held != nil) {
		return false
	}
	return checksMatch(c.turns, c.pinned, expanded, pinned, held)
}

func storeProjCache(entry *projCacheEntry) {
	projCacheMu.Lock()
	replaced := false
	for i, slot := range projCache {
		if slot != nil && slot.ptr == entry.ptr && slot.display == entry.display {
			projCache[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		projCache[projCacheNext] = entry
		projCacheNext = (projCacheNext + 1) % projCacheSlots
	}
	projCacheMu.Unlock()
}

func projectReadingCached(rows []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) ([]Entry, bool) {
	if len(rows) < minCachedChatRows || display == DisplayFull {
		return nil, false
	}
	ptr := unsafe.SliceData(rows)

	var hit *projCacheEntry
	projCacheMu.RLock()
	for _, slot := range projCache {
		if slot == nil || slot.ptr != ptr || slot.display != display || slot.settledLen > len(rows) {
			continue
		}
		if latestTurnOpen && slot.settledLen == len(rows) {
			continue
		}
		hit = slot
		break
	}
	projCacheMu.RUnlock()

	if hit != nil && hit.matchesSettledCallbacks(expanded, pinned, held) {
		// Check exact full hit first (same total len, same latestTurnOpen, same tail callbacks + tail digest).
		if hit.fullEntries != nil && hit.fullLen == len(rows) && hit.fullOpen == latestTurnOpen &&
			checksMatch(hit.fullTailTurns, hit.fullTailPinned, expanded, pinned, held) {
			h1, h2 := hashRowsSlice(rows[:hit.settledLen])
			if h1 == hit.settledRawHash && h2 == hit.settledDetHash {
				if hit.settledLen == len(rows) {
					return hit.fullEntries[:len(hit.fullEntries):len(hit.fullEntries)], true
				}
				th1, th2 := hashRowsSlice(rows[hit.settledLen:])
				if th1 == hit.fullTailRawHash && th2 == hit.fullTailDetHash {
					return hit.fullEntries[:len(hit.fullEntries):len(hit.fullEntries)], true
				}
				// Settled prefix matched, only the tail changed (streaming token update!).
				tailRows := rows[hit.settledLen:]
				tailVisible := filterVisible(tailRows)
				if len(tailVisible) == 0 || isTurnBoundary(&rows[hit.settledLen-1], &tailVisible[0]) {
					return finishSettledHit(hit, rows, tailRows, tailVisible, th1, th2, display, latestTurnOpen, expanded, pinned, held), true
				}
			}
		} else {
			tailRows := rows[hit.settledLen:]
			tailVisible := filterVisible(tailRows)
			boundaryOK := len(tailVisible) == 0 || isTurnBoundary(&rows[hit.settledLen-1], &tailVisible[0])
			if boundaryOK {
				h1, h2 := hashRowsSlice(rows[:hit.settledLen])
				if h1 == hit.settledRawHash && h2 == hit.settledDetHash {
					th1, th2 := hashRowsSlice(tailRows)
					return finishSettledHit(hit, rows, tailRows, tailVisible, th1, th2, display, latestTurnOpen, expanded, pinned, held), true
				}
			}
		}
	}

	// Cache miss: build settled prefix snapshot.
	settledLen := len(rows)
	if latestTurnOpen {
		settledLen = findLastTurnStart(rows)
	}
	if settledLen < minCachedChatRows/2 {
		return nil, false
	}
	settledRows := rows[:settledLen]
	for i := range settledRows {
		if hiddenByApprovalPtr(&settledRows[i]) {
			return nil, false
		}
	}

	var turnChecks []cachedTurnCheck
	var pinnedChecks []cachedPinnedCheck
	var recPinned func(string) bool
	if pinned != nil {
		recPinned = func(k string) bool {
			v := pinned(k)
			pinnedChecks = append(pinnedChecks, cachedPinnedCheck{key: k, val: v})
			return v
		}
	}

	var settledEntries []Entry
	if display == DisplayCollapseTurns {
		settledEntries, turnChecks = projectCollapseTurnsRecording(settledRows, false, expanded, recPinned, held)
	} else {
		settledEntries = groupToolCalls(settledRows, recPinned)
	}
	markReplies(settledEntries)

	h1, h2 := hashRowsSlice(settledRows)
	cachedSettled := make([]Entry, len(settledEntries))
	copy(cachedSettled, settledEntries)

	if settledLen == len(rows) {
		entry := &projCacheEntry{
			ptr:            ptr,
			display:        display,
			settledLen:     settledLen,
			settledRawHash: h1,
			settledDetHash: h2,
			hasPinned:      pinned != nil,
			hasHeld:        held != nil,
			turns:          turnChecks,
			pinned:         pinnedChecks,
			settledEntries: cachedSettled,
			fullLen:        len(rows),
			fullOpen:       latestTurnOpen,
			fullEntries:    cachedSettled,
		}
		storeProjCache(entry)
		return cachedSettled[:len(cachedSettled):len(cachedSettled)], true
	}

	tailRows := rows[settledLen:]
	tailVisible := filterVisible(tailRows)
	th1, th2 := hashRowsSlice(tailRows)
	tailEntries, tailTurns, tailPinned := projectTailRecording(tailVisible, display, latestTurnOpen, expanded, pinned, held)

	out := make([]Entry, len(cachedSettled)+len(tailEntries))
	copy(out, cachedSettled)
	copy(out[len(cachedSettled):], tailEntries)

	entry := &projCacheEntry{
		ptr:             ptr,
		display:         display,
		settledLen:      settledLen,
		settledRawHash:  h1,
		settledDetHash:  h2,
		hasPinned:       pinned != nil,
		hasHeld:         held != nil,
		turns:           turnChecks,
		pinned:          pinnedChecks,
		settledEntries:  cachedSettled,
		fullLen:         len(rows),
		fullOpen:        latestTurnOpen,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullTailPinned:  tailPinned,
		fullEntries:     out,
	}
	storeProjCache(entry)
	return out[:len(out):len(out)], true
}

func finishSettledHit(hit *projCacheEntry, rows, tailRows, tailVisible []protocol.TimelineRow, th1, th2 uint64, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) []Entry {
	var tailEntries []Entry
	var tailTurns []cachedTurnCheck
	var tailPinned []cachedPinnedCheck
	if len(tailVisible) > 0 {
		tailEntries, tailTurns, tailPinned = projectTailRecording(tailVisible, display, latestTurnOpen, expanded, pinned, held)
	}
	out := make([]Entry, len(hit.settledEntries)+len(tailEntries))
	copy(out, hit.settledEntries)
	copy(out[len(hit.settledEntries):], tailEntries)

	// Publish a new immutable entry sharing settledEntries with the updated tail snapshot.
	next := &projCacheEntry{
		ptr:             hit.ptr,
		display:         hit.display,
		settledLen:      hit.settledLen,
		settledRawHash:  hit.settledRawHash,
		settledDetHash:  hit.settledDetHash,
		hasPinned:       hit.hasPinned,
		hasHeld:         hit.hasHeld,
		turns:           hit.turns,
		pinned:          hit.pinned,
		settledEntries:  hit.settledEntries,
		fullLen:         len(rows),
		fullOpen:        latestTurnOpen,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullTailPinned:  tailPinned,
		fullEntries:     out,
	}
	storeProjCache(next)
	return out[:len(out):len(out)]
}

func projectTailRecording(tailVisible []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) ([]Entry, []cachedTurnCheck, []cachedPinnedCheck) {
	var tailPinned []cachedPinnedCheck
	var recPinned func(string) bool
	if pinned != nil {
		recPinned = func(k string) bool {
			v := pinned(k)
			tailPinned = append(tailPinned, cachedPinnedCheck{key: k, val: v})
			return v
		}
	}
	var tailEntries []Entry
	var tailTurns []cachedTurnCheck
	var buf [32]Entry
	if display == DisplayCollapseTurns {
		tailEntries, tailTurns = projectCollapseTurnsRecordingInto(buf[:0], tailVisible, latestTurnOpen, expanded, recPinned, held)
	} else {
		tailEntries = groupToolCallsInto(buf[:0], tailVisible, recPinned)
		if last := len(tailEntries) - 1; latestTurnOpen && last >= 0 && tailEntries[last].Kind == EntryToolGroup {
			tailEntries[last].Live = true
		}
	}
	markReplies(tailEntries)
	return tailEntries, tailTurns, tailPinned
}

func projectCollapseTurnsRecording(visible []protocol.TimelineRow, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) ([]Entry, []cachedTurnCheck) {
	initCap := len(visible) / 4
	if initCap < 16 {
		initCap = len(visible)
	}
	return projectCollapseTurnsRecordingInto(make([]Entry, 0, initCap), visible, latestTurnOpen, expanded, pinned, held)
}

func projectCollapseTurnsRecordingInto(out []Entry, visible []protocol.TimelineRow, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) ([]Entry, []cachedTurnCheck) {
	var scratch []Entry
	var turns []cachedTurnCheck
	if !latestTurnOpen || len(visible) >= 32 {
		turns = make([]cachedTurnCheck, 0, max(4, len(visible)/16))
	}

	for start := 0; start < len(visible); {
		end := start + 1
		for end < len(visible) && !isTurnBoundary(&visible[end-1], &visible[end]) {
			end++
		}
		hasHost := start > 0 || isTurnTriggerPtr(&visible[start])
		if !hasHost {
			out = groupToolCallsInto(out, visible[start:end], pinned)
			if latestTurnOpen && end == len(visible) && len(out) > 0 && out[len(out)-1].Kind == EntryToolGroup {
				out[len(out)-1].Live = true
			}
			start = end
			continue
		}
		host := &visible[start]
		if isGroupablePtr(host) {
			scratch = groupToolCallsInto(scratch[:0], visible[start:end], pinned)
			if latestTurnOpen && end == len(visible) && len(scratch) > 0 && scratch[len(scratch)-1].Kind == EntryToolGroup {
				scratch[len(scratch)-1].Live = true
			}
			out = collapseTurnsInto(out, scratch, latestTurnOpen && end == len(visible), expanded, pinned, held)
			start = end
			continue
		}
		out = append(out, Entry{Kind: EntryRow, Key: rowKey(host.Sequence), Row: *host})
		bodyStart := start + 1
		if bodyStart >= end {
			start = end
			continue
		}
		closed := end < len(visible) || !latestTurnOpen
		hostCanFold := host.Item.Type == protocol.TimelineUserMessage || host.Item.Type == protocol.TimelineToolCall
		reply := -1
		if hostCanFold && closed {
			reply = lastRowReplyIndex(visible, bodyStart, end)
		}
		if !hostCanFold || !closed || reply <= bodyStart {
			out = groupToolCallsInto(out, visible[bodyStart:end], pinned)
			if latestTurnOpen && end == len(visible) && len(out) > 0 && out[len(out)-1].Kind == EntryToolGroup {
				out[len(out)-1].Live = true
			}
			start = end
			continue
		}
		lastSeq := visible[end-1].Sequence
		isHeld := held != nil && held(host.Sequence, lastSeq)
		if isHeld {
			turns = append(turns, cachedTurnCheck{hostSeq: host.Sequence, lastSeq: lastSeq, held: true})
			out = groupToolCallsInto(out, visible[bodyStart:end], pinned)
			start = end
			continue
		}
		foldedRows := visible[bodyStart:reply]
		sum, hasReply := summarizeRowsAndReply(foldedRows)
		if !sum.HasWork() && !hasReply {
			if held != nil {
				turns = append(turns, cachedTurnCheck{hostSeq: host.Sequence, lastSeq: lastSeq, held: false})
			}
			out = groupToolCallsInto(out, visible[bodyStart:end], pinned)
			start = end
			continue
		}
		hostSeq := host.Sequence
		open := expanded != nil && expanded(hostSeq)
		turns = append(turns, cachedTurnCheck{
			hostSeq:       hostSeq,
			lastSeq:       lastSeq,
			expanded:      open,
			held:          false,
			checkExpanded: true,
		})
		out = append(out, Entry{Kind: EntryTurnSummary, Key: turnSummaryKey(hostSeq), HostSeq: hostSeq, Expanded: open, Summary: sum})
		if open {
			if pinned == nil {
				for i := range foldedRows {
					r := &foldedRows[i]
					out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: *r, Nested: true})
				}
			} else {
				scratch = groupToolCallsInto(scratch[:0], foldedRows, pinned)
				for i := range scratch {
					if pinned(scratch[i].Key) {
						out = append(out, scratch[i])
						continue
					}
					out = appendFlattenedEntry(out, &scratch[i], true)
				}
			}
		} else {
			for i := range foldedRows {
				r := &foldedRows[i]
				if rowStaysVisibleWhenCollapsed(r) {
					out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: *r})
				}
			}
		}
		out = groupToolCallsInto(out, visible[reply:end], pinned)
		start = end
	}
	return out, turns
}

func phoneChecksMatch(turns []phoneTurnCheck, unfolded func(int64) bool) bool {
	for i := range turns {
		t := &turns[i]
		if (unfolded != nil && unfolded(t.turn)) != t.unfolded {
			return false
		}
	}
	return true
}

func storePhoneCache(entry *phoneCacheEntry) {
	phoneCacheMu.Lock()
	replaced := false
	for i, slot := range phoneCache {
		if slot != nil && slot.ptr == entry.ptr {
			phoneCache[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		phoneCache[phoneCacheNext] = entry
		phoneCacheNext = (phoneCacheNext + 1) % projCacheSlots
	}
	phoneCacheMu.Unlock()
}

func phoneTurnsCached(rows []protocol.TimelineRow, open, working bool, unfolded func(turn int64) bool) ([]PhoneEntry, bool) {
	if len(rows) < minCachedChatRows {
		return nil, false
	}
	ptr := unsafe.SliceData(rows)

	var hit *phoneCacheEntry
	phoneCacheMu.RLock()
	for _, slot := range phoneCache {
		if slot == nil || slot.ptr != ptr || slot.settledLen > len(rows) {
			continue
		}
		if open && slot.settledLen == len(rows) {
			continue
		}
		hit = slot
		break
	}
	phoneCacheMu.RUnlock()

	if hit != nil && phoneChecksMatch(hit.turns, unfolded) {
		if hit.fullEntries != nil && hit.fullLen == len(rows) && hit.fullOpen == open && hit.fullWorking == working &&
			phoneChecksMatch(hit.fullTailTurns, unfolded) {
			h1, h2 := hashRowsSlice(rows[:hit.settledLen])
			if h1 == hit.settledRawHash && h2 == hit.settledDetHash {
				if hit.settledLen == len(rows) {
					return hit.fullEntries[:len(hit.fullEntries):len(hit.fullEntries)], true
				}
				th1, th2 := hashRowsSlice(rows[hit.settledLen:])
				if th1 == hit.fullTailRawHash && th2 == hit.fullTailDetHash {
					return hit.fullEntries[:len(hit.fullEntries):len(hit.fullEntries)], true
				}
				tailRows := rows[hit.settledLen:]
				tailVisible := filterVisible(tailRows)
				if len(tailVisible) == 0 || isTurnTriggerPtr(&tailVisible[0]) || !continuesTurnPtr(&rows[hit.settledLen-1], &tailVisible[0]) {
					return finishPhoneSettledHit(hit, rows, tailVisible, th1, th2, open, working, unfolded), true
				}
			}
		} else {
			tailRows := rows[hit.settledLen:]
			tailVisible := filterVisible(tailRows)
			boundaryOK := len(tailVisible) == 0 || isTurnTriggerPtr(&tailVisible[0]) || !continuesTurnPtr(&rows[hit.settledLen-1], &tailVisible[0])
			if boundaryOK {
				h1, h2 := hashRowsSlice(rows[:hit.settledLen])
				if h1 == hit.settledRawHash && h2 == hit.settledDetHash {
					th1, th2 := hashRowsSlice(tailRows)
					return finishPhoneSettledHit(hit, rows, tailVisible, th1, th2, open, working, unfolded), true
				}
			}
		}
	}

	settledLen := len(rows)
	if open {
		settledLen = findLastPhoneTurnStart(rows)
	}
	if settledLen < minCachedChatRows/2 {
		return nil, false
	}
	settledRows := rows[:settledLen]
	for i := range settledRows {
		if hiddenByApprovalPtr(&settledRows[i]) {
			return nil, false
		}
	}

	initCap := len(settledRows) / 3
	if initCap < 8 {
		initCap = len(settledRows)
	}
	settledEntries := make([]PhoneEntry, 0, initCap)
	var restScratch []PhoneEntry
	var last time.Time
	turnChecks := make([]phoneTurnCheck, 0, max(8, len(settledRows)/16))
	recUnfolded := func(turn int64) bool {
		v := unfolded != nil && unfolded(turn)
		turnChecks = append(turnChecks, phoneTurnCheck{turn: turn, unfolded: v})
		return v
	}
	for start := 0; start < len(settledRows); {
		end := start + 1
		for end < len(settledRows) && !isTurnTriggerPtr(&settledRows[end]) && continuesTurnPtr(&settledRows[end-1], &settledRows[end]) {
			end++
		}
		turn := settledRows[start:end]
		if first := &turn[0]; !first.Timestamp.IsZero() && first.Timestamp.Sub(last) >= timeGap {
			settledEntries = append(settledEntries, PhoneEntry{Kind: PhoneTime, Key: atKey(first.Sequence), At: first.Timestamp})
		}
		settledEntries, restScratch = appendPhoneTurn(settledEntries, restScratch[:0], turn, false, false, recUnfolded)
		last = turn[len(turn)-1].Timestamp
		start = end
	}

	h1, h2 := hashRowsSlice(settledRows)
	cachedSettled := make([]PhoneEntry, len(settledEntries))
	copy(cachedSettled, settledEntries)

	if settledLen == len(rows) {
		entry := &phoneCacheEntry{
			ptr:            ptr,
			settledLen:     settledLen,
			settledRawHash: h1,
			settledDetHash: h2,
			lastTime:       last,
			turns:          turnChecks,
			settledEntries: cachedSettled,
			fullLen:        len(rows),
			fullOpen:       open,
			fullWorking:    working,
			fullEntries:    cachedSettled,
		}
		storePhoneCache(entry)
		return cachedSettled[:len(cachedSettled):len(cachedSettled)], true
	}

	tailRows := rows[settledLen:]
	tailVisible := filterVisible(tailRows)
	th1, th2 := hashRowsSlice(tailRows)
	var tailBuf [32]PhoneEntry
	var tailTurns []phoneTurnCheck
	recTailUnfolded := func(turn int64) bool {
		v := unfolded != nil && unfolded(turn)
		tailTurns = append(tailTurns, phoneTurnCheck{turn: turn, unfolded: v})
		return v
	}
	tail := appendPhoneTurnsSlice(tailBuf[:0], restScratch[:0], tailVisible, last, open, working, recTailUnfolded)
	out := make([]PhoneEntry, len(cachedSettled)+len(tail))
	copy(out, cachedSettled)
	copy(out[len(cachedSettled):], tail)

	entry := &phoneCacheEntry{
		ptr:             ptr,
		settledLen:      settledLen,
		settledRawHash:  h1,
		settledDetHash:  h2,
		lastTime:        last,
		turns:           turnChecks,
		settledEntries:  cachedSettled,
		fullLen:         len(rows),
		fullOpen:        open,
		fullWorking:     working,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullEntries:     out,
	}
	storePhoneCache(entry)
	return out[:len(out):len(out)], true
}

func finishPhoneSettledHit(hit *phoneCacheEntry, rows, tailVisible []protocol.TimelineRow, th1, th2 uint64, open, working bool, unfolded func(int64) bool) []PhoneEntry {
	var tailBuf [32]PhoneEntry
	var restBuf [16]PhoneEntry
	var tailTurns []phoneTurnCheck
	recTailUnfolded := func(turn int64) bool {
		v := unfolded != nil && unfolded(turn)
		tailTurns = append(tailTurns, phoneTurnCheck{turn: turn, unfolded: v})
		return v
	}
	var tail []PhoneEntry
	if len(tailVisible) > 0 {
		tail = appendPhoneTurnsSlice(tailBuf[:0], restBuf[:0], tailVisible, hit.lastTime, open, working, recTailUnfolded)
	}
	out := make([]PhoneEntry, len(hit.settledEntries)+len(tail))
	copy(out, hit.settledEntries)
	copy(out[len(hit.settledEntries):], tail)

	next := &phoneCacheEntry{
		ptr:             hit.ptr,
		settledLen:      hit.settledLen,
		settledRawHash:  hit.settledRawHash,
		settledDetHash:  hit.settledDetHash,
		lastTime:        hit.lastTime,
		turns:           hit.turns,
		settledEntries:  hit.settledEntries,
		fullLen:         len(rows),
		fullOpen:        open,
		fullWorking:     working,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullEntries:     out,
	}
	storePhoneCache(next)
	return out[:len(out):len(out)]
}

func appendPhoneTurnsSlice(out, restScratch []PhoneEntry, visible []protocol.TimelineRow, last time.Time, open, working bool, unfolded func(int64) bool) []PhoneEntry {
	for start := 0; start < len(visible); {
		end := start + 1
		for end < len(visible) && !isTurnTriggerPtr(&visible[end]) && continuesTurnPtr(&visible[end-1], &visible[end]) {
			end++
		}
		turn := visible[start:end]
		if first := &turn[0]; !first.Timestamp.IsZero() && first.Timestamp.Sub(last) >= timeGap {
			out = append(out, PhoneEntry{Kind: PhoneTime, Key: atKey(first.Sequence), At: first.Timestamp})
		}
		latest := end == len(visible)
		out, restScratch = appendPhoneTurn(out, restScratch[:0], turn, latest && open, latest && working, unfolded)
		last = turn[len(turn)-1].Timestamp
		start = end
	}
	return out
}
