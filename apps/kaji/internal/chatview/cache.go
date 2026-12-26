package chatview

import (
	"math/bits"
	"sync"
	"sync/atomic"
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

	entryTailPool = sync.Pool{
		New: func() any {
			s := make([]Entry, 0, 32)
			return &s
		},
	}
	phoneTailPool = sync.Pool{
		New: func() any {
			return &phoneTailScratch{
				tail: make([]PhoneEntry, 0, 32),
				rest: make([]PhoneEntry, 0, 16),
			}
		},
	}
)

type phoneTailScratch struct {
	tail []PhoneEntry
	rest []PhoneEntry
}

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

// projTailSnapshot is immutable once published via atomic.Pointer.
type projTailSnapshot struct {
	fullLen         int
	fullOpen        bool
	fullTailRawHash uint64
	fullTailDetHash uint64
	fullTailTurns   []cachedTurnCheck
	fullTailPinned  []cachedPinnedCheck
	fullEntries     []Entry
}

// projCacheEntry keeps settled prefix state immutable and updates tail snapshots lock-free.
type projCacheEntry struct {
	ptr            *protocol.TimelineRow
	display        Display
	settledLen     int
	firstSeq       int64
	settledLastSeq int64
	settledRawHash uint64
	settledDetHash uint64
	hasPinned      bool
	hasHeld        bool
	turns          []cachedTurnCheck
	pinned         []cachedPinnedCheck
	settledEntries []Entry

	tail atomic.Pointer[projTailSnapshot]
}

type phoneTurnCheck struct {
	turn     int64
	unfolded bool
}

// phoneTailSnapshot is immutable once published via atomic.Pointer.
type phoneTailSnapshot struct {
	fullLen         int
	fullOpen        bool
	fullWorking     bool
	fullTailRawHash uint64
	fullTailDetHash uint64
	fullTailTurns   []phoneTurnCheck
	fullEntries     []PhoneEntry
}

// phoneCacheEntry keeps settled prefix state immutable and updates tail snapshots lock-free.
type phoneCacheEntry struct {
	ptr            *protocol.TimelineRow
	settledLen     int
	firstSeq       int64
	settledLastSeq int64
	settledRawHash uint64
	settledDetHash uint64
	lastTime       time.Time
	turns          []phoneTurnCheck
	settledEntries []PhoneEntry

	tail atomic.Pointer[phoneTailSnapshot]
}

func strSig(s string) uint64 {
	return uint64(uintptr(unsafe.Pointer(unsafe.StringData(s)))) ^ (uint64(len(s)) << 37)
}

func timeSig(t *time.Time) uint64 {
	w := (*[2]uint64)(unsafe.Pointer(t))
	return w[0] ^ (w[1] * 0x9e3779b97f4a7c15)
}

func hashRowLanes(r *protocol.TimelineRow) (uint64, uint64) {
	it := &r.Item
	typ := string(it.Type)
	x := uint64(r.Sequence) ^ (uint64(r.Epoch) << 48) ^ timeSig(&r.Timestamp)
	if r.Retired {
		x ^= 0x100000001
	}
	x ^= strSig(typ)
	x = (x * 0x9e3779b97f4a7c15) ^ strSig(it.TurnID)
	x = (x * 0xbf58476d1ce4e5b9) ^ strSig(it.Text)

	var y uint64
	// Dispatch on length + first byte to avoid full string compares on every row.
	if len(typ) == 9 {
		if typ[0] == 't' && typ == string(protocol.TimelineToolCall) {
			y = strSig(it.ToolName) ^ (strSig(string(it.ToolStatus)) * 0x94d049bb133111eb)
			if d := it.Detail; d != nil {
				y ^= uint64(uintptr(unsafe.Pointer(d))) ^ (strSig(string(d.Type)) * 0x517cc1b727220a95) ^ strSig(d.FilePath)
				if d.ExitCode != nil {
					y ^= uint64(*d.ExitCode+1) * 0x2545f4914f6cdd1d
				}
			}
			if it.TurnDurationMs != 0 {
				y ^= uint64(it.TurnDurationMs)
			}
			if td := it.TurnDiff; td != nil {
				y ^= uint64(uintptr(unsafe.Pointer(td))) ^ (uint64(td.Files) << 16)
			}
			return x, y
		}
		if typ[0] == 'r' && typ == string(protocol.TimelineReasoning) {
			if it.Streaming {
				y = 1
			}
			if it.TurnDurationMs != 0 {
				y ^= uint64(it.TurnDurationMs)
			}
			if td := it.TurnDiff; td != nil {
				y ^= uint64(uintptr(unsafe.Pointer(td))) ^ (uint64(td.Files) << 16)
			}
			return x, y
		}
	} else if (len(typ) == 12 && typ == string(protocol.TimelineUserMessage)) ||
		(len(typ) == 17 && typ == string(protocol.TimelineAssistantMessage)) {
		y = uint64(it.TurnDurationMs) ^ (uint64(len(it.Attachments)) << 32)
		if it.Streaming {
			y ^= 1
		}
		if it.ProviderMessageID != "" {
			y ^= strSig(it.ProviderMessageID) * 0x9e3779b97f4a7c15
		}
		if td := it.TurnDiff; td != nil {
			y ^= uint64(uintptr(unsafe.Pointer(td))) ^ (uint64(td.Files) << 16)
		}
		return x, y
	}
	y = uint64(it.TurnDurationMs) ^ (uint64(len(it.Attachments)) << 32) ^ (uint64(len(it.Todos)) << 48)
	if it.Streaming {
		y ^= 1
	}
	y ^= strSig(it.ProviderMessageID) * 0x9e3779b97f4a7c15
	if td := it.TurnDiff; td != nil {
		y ^= uint64(uintptr(unsafe.Pointer(td))) ^ (uint64(td.Files) << 16)
	}
	rare := uint64(len(it.Title)) | uint64(len(it.VisualID)) | uint64(len(it.ErrorCode)) | uint64(len(it.Interrupted)) |
		uint64(uintptr(unsafe.Pointer(it.Goal))) | uint64(uintptr(unsafe.Pointer(it.Compaction))) | uint64(uintptr(unsafe.Pointer(it.Restack))) |
		uint64(uintptr(unsafe.Pointer(it.Handover))) | uint64(uintptr(unsafe.Pointer(it.Retry))) | uint64(uintptr(unsafe.Pointer(it.Limit))) | uint64(uintptr(unsafe.Pointer(it.Repeat)))
	if rare != 0 {
		y ^= strSig(it.Title) ^ (strSig(it.VisualID) << 5) ^ (strSig(it.ErrorCode) << 17) ^ (strSig(it.Interrupted) << 29)
		y ^= uint64(uintptr(unsafe.Pointer(it.Goal))) ^ uint64(uintptr(unsafe.Pointer(it.Compaction))) ^ uint64(uintptr(unsafe.Pointer(it.Restack)))
		y ^= uint64(uintptr(unsafe.Pointer(it.Handover))) ^ uint64(uintptr(unsafe.Pointer(it.Retry))) ^ uint64(uintptr(unsafe.Pointer(it.Limit))) ^ uint64(uintptr(unsafe.Pointer(it.Repeat)))
	}
	return x, y
}

// hashRowsSlice computes a fast 128-bit digest over all fields of rows (and dereferenced
// Detail / TurnDiff fields) using 4x unrolled independent lanes to hide cache latency.
func hashRowsSlice(rows []protocol.TimelineRow) (uint64, uint64) {
	n := len(rows)
	if n == 0 {
		return 0, 0
	}
	const (
		c1 = 0xbf58476d1ce4e5b9
		c2 = 0x94d049bb133111eb
	)
	h1a := uint64(0x517cc1b727220a95) ^ uint64(n)
	h2a := uint64(0x9e3779b97f4a7c15) ^ (uint64(n) << 32)
	h1b := uint64(0xa0761d6478bd642f) ^ uint64(n)
	h2b := uint64(0xe7037ed1a0b428db) ^ (uint64(n) << 32)
	h1c := uint64(0x8ebc6af09c88c6e3) ^ uint64(n)
	h2c := uint64(0x589965cc75374cc3) ^ (uint64(n) << 32)
	h1d := uint64(0x1d8e4e27c47d124f) ^ uint64(n)
	h2d := uint64(0xeb44accab455d165) ^ (uint64(n) << 32)

	i := 0
	for ; i+3 < n; i += 4 {
		xa, ya := hashRowLanes(&rows[i])
		xb, yb := hashRowLanes(&rows[i+1])
		xc, yc := hashRowLanes(&rows[i+2])
		xd, yd := hashRowLanes(&rows[i+3])
		h1a = (h1a ^ xa) * c1
		h2a = (h2a ^ ya) * c2
		h1b = (h1b ^ xb) * c1
		h2b = (h2b ^ yb) * c2
		h1c = (h1c ^ xc) * c1
		h2c = (h2c ^ yc) * c2
		h1d = (h1d ^ xd) * c1
		h2d = (h2d ^ yd) * c2
	}
	for ; i < n; i++ {
		xa, ya := hashRowLanes(&rows[i])
		h1a = (h1a ^ xa) * c1
		h2a = (h2a ^ ya) * c2
	}
	h1 := h1a ^ bits.RotateLeft64(h1b, 17) ^ bits.RotateLeft64(h1c, 33) ^ bits.RotateLeft64(h1d, 49)
	h2 := h2a ^ bits.RotateLeft64(h2b, 31) ^ bits.RotateLeft64(h2c, 47) ^ bits.RotateLeft64(h2d, 13)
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
	var fallback *projCacheEntry
	firstSeq := rows[0].Sequence
	projCacheMu.RLock()
	for _, slot := range projCache {
		if slot == nil || slot.display != display || slot.settledLen > len(rows) {
			continue
		}
		if latestTurnOpen && slot.settledLen == len(rows) {
			continue
		}
		if slot.ptr == ptr {
			hit = slot
			break
		}
		if fallback == nil && slot.firstSeq == firstSeq && rows[slot.settledLen-1].Sequence == slot.settledLastSeq {
			fallback = slot
		}
	}
	projCacheMu.RUnlock()

	if hit == nil && fallback != nil && fallback.matchesSettledCallbacks(expanded, pinned, held) {
		tailRows := rows[fallback.settledLen:]
		tailVisible := filterVisible(tailRows)
		boundaryOK := len(tailVisible) == 0 || isTurnBoundary(&rows[fallback.settledLen-1], &tailVisible[0])
		if boundaryOK {
			h1, h2 := hashRowsSlice(rows[:fallback.settledLen])
			if h1 == fallback.settledRawHash && h2 == fallback.settledDetHash {
				th1, th2 := hashRowsSlice(tailRows)
				out, tailTurns, tailPinned := buildCombinedProj(fallback.settledEntries, tailVisible, display, latestTurnOpen, expanded, pinned, held)
				cloned := &projCacheEntry{
					ptr:            ptr,
					display:        display,
					settledLen:     fallback.settledLen,
					firstSeq:       fallback.firstSeq,
					settledLastSeq: fallback.settledLastSeq,
					settledRawHash: fallback.settledRawHash,
					settledDetHash: fallback.settledDetHash,
					hasPinned:      fallback.hasPinned,
					hasHeld:        fallback.hasHeld,
					turns:          fallback.turns,
					pinned:         fallback.pinned,
					settledEntries: fallback.settledEntries,
				}
				cloned.tail.Store(&projTailSnapshot{
					fullLen:         len(rows),
					fullOpen:        latestTurnOpen,
					fullTailRawHash: th1,
					fullTailDetHash: th2,
					fullTailTurns:   tailTurns,
					fullTailPinned:  tailPinned,
					fullEntries:     out,
				})
				storeProjCache(cloned)
				return out[:len(out):len(out)], true
			}
		}
	}

	if hit != nil && hit.matchesSettledCallbacks(expanded, pinned, held) {
		snap := hit.tail.Load()
		// Check exact full hit first (same total len, same latestTurnOpen, same tail callbacks + tail digest).
		if snap != nil && snap.fullEntries != nil && snap.fullLen == len(rows) && snap.fullOpen == latestTurnOpen &&
			checksMatch(snap.fullTailTurns, snap.fullTailPinned, expanded, pinned, held) {
			h1, h2 := hashRowsSlice(rows[:hit.settledLen])
			if h1 == hit.settledRawHash && h2 == hit.settledDetHash {
				if hit.settledLen == len(rows) {
					return snap.fullEntries[:len(snap.fullEntries):len(snap.fullEntries)], true
				}
				th1, th2 := hashRowsSlice(rows[hit.settledLen:])
				if th1 == snap.fullTailRawHash && th2 == snap.fullTailDetHash {
					return snap.fullEntries[:len(snap.fullEntries):len(snap.fullEntries)], true
				}
				// Settled prefix matched, only the tail changed (streaming token update!).
				tailRows := rows[hit.settledLen:]
				tailVisible := filterVisible(tailRows)
				if len(tailVisible) == 0 || isTurnBoundary(&rows[hit.settledLen-1], &tailVisible[0]) {
					return finishSettledHit(hit, rows, tailVisible, th1, th2, display, latestTurnOpen, expanded, pinned, held), true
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
					return finishSettledHit(hit, rows, tailVisible, th1, th2, display, latestTurnOpen, expanded, pinned, held), true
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
			firstSeq:       settledRows[0].Sequence,
			settledLastSeq: settledRows[settledLen-1].Sequence,
			settledRawHash: h1,
			settledDetHash: h2,
			hasPinned:      pinned != nil,
			hasHeld:        held != nil,
			turns:          turnChecks,
			pinned:         pinnedChecks,
			settledEntries: cachedSettled,
		}
		entry.tail.Store(&projTailSnapshot{
			fullLen:     len(rows),
			fullOpen:    latestTurnOpen,
			fullEntries: cachedSettled,
		})
		storeProjCache(entry)
		return cachedSettled[:len(cachedSettled):len(cachedSettled)], true
	}

	tailRows := rows[settledLen:]
	tailVisible := filterVisible(tailRows)
	th1, th2 := hashRowsSlice(tailRows)
	out, tailTurns, tailPinned := buildCombinedProj(cachedSettled, tailVisible, display, latestTurnOpen, expanded, pinned, held)

	entry := &projCacheEntry{
		ptr:            ptr,
		display:        display,
		settledLen:     settledLen,
		firstSeq:       settledRows[0].Sequence,
		settledLastSeq: settledRows[settledLen-1].Sequence,
		settledRawHash: h1,
		settledDetHash: h2,
		hasPinned:      pinned != nil,
		hasHeld:        held != nil,
		turns:          turnChecks,
		pinned:         pinnedChecks,
		settledEntries: cachedSettled,
	}
	entry.tail.Store(&projTailSnapshot{
		fullLen:         len(rows),
		fullOpen:        latestTurnOpen,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullTailPinned:  tailPinned,
		fullEntries:     out,
	})
	storeProjCache(entry)
	return out[:len(out):len(out)], true
}

func buildCombinedProj(settled []Entry, tailVisible []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) ([]Entry, []cachedTurnCheck, []cachedPinnedCheck) {
	if len(tailVisible) == 0 {
		out := make([]Entry, len(settled))
		copy(out, settled)
		return out, nil, nil
	}
	bp := entryTailPool.Get().(*[]Entry)
	tailEntries, tailTurns, tailPinned := projectTailRecordingInto((*bp)[:0], tailVisible, display, latestTurnOpen, expanded, pinned, held)
	out := make([]Entry, len(settled)+len(tailEntries))
	copy(out, settled)
	copy(out[len(settled):], tailEntries)
	clear(tailEntries)
	if cap(tailEntries) <= 256 {
		*bp = tailEntries[:0]
		entryTailPool.Put(bp)
	}
	return out, tailTurns, tailPinned
}

func finishSettledHit(hit *projCacheEntry, rows, tailVisible []protocol.TimelineRow, th1, th2 uint64, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) []Entry {
	out, tailTurns, tailPinned := buildCombinedProj(hit.settledEntries, tailVisible, display, latestTurnOpen, expanded, pinned, held)
	hit.tail.Store(&projTailSnapshot{
		fullLen:         len(rows),
		fullOpen:        latestTurnOpen,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullTailPinned:  tailPinned,
		fullEntries:     out,
	})
	return out[:len(out):len(out)]
}

func projectTailRecordingInto(buf []Entry, tailVisible []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) ([]Entry, []cachedTurnCheck, []cachedPinnedCheck) {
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
	if display == DisplayCollapseTurns {
		tailEntries, tailTurns = projectCollapseTurnsRecordingInto(buf, tailVisible, latestTurnOpen, expanded, recPinned, held)
	} else {
		tailEntries = groupToolCallsInto(buf, tailVisible, recPinned)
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
	var fallback *phoneCacheEntry
	firstSeq := rows[0].Sequence
	phoneCacheMu.RLock()
	for _, slot := range phoneCache {
		if slot == nil || slot.settledLen > len(rows) {
			continue
		}
		if open && slot.settledLen == len(rows) {
			continue
		}
		if slot.ptr == ptr {
			hit = slot
			break
		}
		if fallback == nil && slot.firstSeq == firstSeq && rows[slot.settledLen-1].Sequence == slot.settledLastSeq {
			fallback = slot
		}
	}
	phoneCacheMu.RUnlock()

	if hit == nil && fallback != nil && phoneChecksMatch(fallback.turns, unfolded) {
		tailRows := rows[fallback.settledLen:]
		tailVisible := filterVisible(tailRows)
		boundaryOK := len(tailVisible) == 0 || isTurnTriggerPtr(&tailVisible[0]) || !continuesTurnPtr(&rows[fallback.settledLen-1], &tailVisible[0])
		if boundaryOK {
			h1, h2 := hashRowsSlice(rows[:fallback.settledLen])
			if h1 == fallback.settledRawHash && h2 == fallback.settledDetHash {
				th1, th2 := hashRowsSlice(tailRows)
				out, tailTurns := buildCombinedPhone(fallback.settledEntries, fallback.lastTime, tailVisible, open, working, unfolded)
				cloned := &phoneCacheEntry{
					ptr:            ptr,
					settledLen:     fallback.settledLen,
					firstSeq:       fallback.firstSeq,
					settledLastSeq: fallback.settledLastSeq,
					settledRawHash: fallback.settledRawHash,
					settledDetHash: fallback.settledDetHash,
					lastTime:       fallback.lastTime,
					turns:          fallback.turns,
					settledEntries: fallback.settledEntries,
				}
				cloned.tail.Store(&phoneTailSnapshot{
					fullLen:         len(rows),
					fullOpen:        open,
					fullWorking:     working,
					fullTailRawHash: th1,
					fullTailDetHash: th2,
					fullTailTurns:   tailTurns,
					fullEntries:     out,
				})
				storePhoneCache(cloned)
				return out[:len(out):len(out)], true
			}
		}
	}

	if hit != nil && phoneChecksMatch(hit.turns, unfolded) {
		snap := hit.tail.Load()
		if snap != nil && snap.fullEntries != nil && snap.fullLen == len(rows) && snap.fullOpen == open && snap.fullWorking == working &&
			phoneChecksMatch(snap.fullTailTurns, unfolded) {
			h1, h2 := hashRowsSlice(rows[:hit.settledLen])
			if h1 == hit.settledRawHash && h2 == hit.settledDetHash {
				if hit.settledLen == len(rows) {
					return snap.fullEntries[:len(snap.fullEntries):len(snap.fullEntries)], true
				}
				th1, th2 := hashRowsSlice(rows[hit.settledLen:])
				if th1 == snap.fullTailRawHash && th2 == snap.fullTailDetHash {
					return snap.fullEntries[:len(snap.fullEntries):len(snap.fullEntries)], true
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
			firstSeq:       settledRows[0].Sequence,
			settledLastSeq: settledRows[settledLen-1].Sequence,
			settledRawHash: h1,
			settledDetHash: h2,
			lastTime:       last,
			turns:          turnChecks,
			settledEntries: cachedSettled,
		}
		entry.tail.Store(&phoneTailSnapshot{
			fullLen:     len(rows),
			fullOpen:    open,
			fullWorking: working,
			fullEntries: cachedSettled,
		})
		storePhoneCache(entry)
		return cachedSettled[:len(cachedSettled):len(cachedSettled)], true
	}

	tailRows := rows[settledLen:]
	tailVisible := filterVisible(tailRows)
	th1, th2 := hashRowsSlice(tailRows)
	out, tailTurns := buildCombinedPhone(cachedSettled, last, tailVisible, open, working, unfolded)

	entry := &phoneCacheEntry{
		ptr:            ptr,
		settledLen:     settledLen,
		firstSeq:       settledRows[0].Sequence,
		settledLastSeq: settledRows[settledLen-1].Sequence,
		settledRawHash: h1,
		settledDetHash: h2,
		lastTime:       last,
		turns:          turnChecks,
		settledEntries: cachedSettled,
	}
	entry.tail.Store(&phoneTailSnapshot{
		fullLen:         len(rows),
		fullOpen:        open,
		fullWorking:     working,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullEntries:     out,
	})
	storePhoneCache(entry)
	return out[:len(out):len(out)], true
}

func buildCombinedPhone(settled []PhoneEntry, last time.Time, tailVisible []protocol.TimelineRow, open, working bool, unfolded func(int64) bool) ([]PhoneEntry, []phoneTurnCheck) {
	if len(tailVisible) == 0 {
		out := make([]PhoneEntry, len(settled))
		copy(out, settled)
		return out, nil
	}
	sc := phoneTailPool.Get().(*phoneTailScratch)
	var tailTurns []phoneTurnCheck
	var recTailUnfolded func(int64) bool
	if unfolded != nil {
		recTailUnfolded = func(turn int64) bool {
			v := unfolded(turn)
			tailTurns = append(tailTurns, phoneTurnCheck{turn: turn, unfolded: v})
			return v
		}
	}
	tail := appendPhoneTurnsSlice(sc.tail[:0], sc.rest[:0], tailVisible, last, open, working, recTailUnfolded)
	out := make([]PhoneEntry, len(settled)+len(tail))
	copy(out, settled)
	copy(out[len(settled):], tail)
	clear(tail)
	clear(sc.rest[:cap(sc.rest)])
	if cap(tail) <= 256 && cap(sc.rest) <= 128 {
		sc.tail = tail[:0]
		sc.rest = sc.rest[:0]
		phoneTailPool.Put(sc)
	}
	return out, tailTurns
}

func finishPhoneSettledHit(hit *phoneCacheEntry, rows, tailVisible []protocol.TimelineRow, th1, th2 uint64, open, working bool, unfolded func(int64) bool) []PhoneEntry {
	out, tailTurns := buildCombinedPhone(hit.settledEntries, hit.lastTime, tailVisible, open, working, unfolded)
	hit.tail.Store(&phoneTailSnapshot{
		fullLen:         len(rows),
		fullOpen:        open,
		fullWorking:     working,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullEntries:     out,
	})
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
