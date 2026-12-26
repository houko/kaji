//go:build !js

package session

import (
	"container/list"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	maxCachedTimelineViews      = 16
	maxCachedTimelineViewBytes  = 32 << 20
	maxSingleTimelineViewBytes  = 16 << 20
	deepActivityCacheThreshold  = 500
	cachedReadEntryOverheadByte = 128
	maxCachedTermPostings       = 256
)

type trigramBloom [8]uint64

func buildTrigramBloom(s string) trigramBloom {
	var b trigramBloom
	if len(s) < 3 {
		return b
	}
	for i := 0; i <= len(s)-3; i++ {
		h := (uint32(s[i])*131+uint32(s[i+1]))*131 + uint32(s[i+2])
		h ^= h >> 16
		bit := h & 511
		b[bit>>6] |= 1 << (bit & 63)
	}
	return b
}

func (b *trigramBloom) mightContain(q *trigramBloom) bool {
	return (b[0]&q[0] == q[0]) &&
		(b[1]&q[1] == q[1]) &&
		(b[2]&q[2] == q[2]) &&
		(b[3]&q[3] == q[3]) &&
		(b[4]&q[4] == q[4]) &&
		(b[5]&q[5] == q[5]) &&
		(b[6]&q[6] == q[6]) &&
		(b[7]&q[7] == q[7])
}

type cachedReadEntry struct {
	seq        int64
	compaction bool
	line       string
	lower      string
	bloom      trigramBloom
}

type cachedTimelineView struct {
	mu           sync.RWMutex
	agentID      string
	epoch        int
	headSeq      int64
	hasLower     bool
	readEntries  []cachedReadEntry
	baseEntries  []readEntry
	actLines     []string
	termPostings map[string][]int
	bytes        int
}

// timelineViewCache is a bounded LRU cache of rendered timeline read/activity lines per agent.
// Entries are validated against the agent's store TimelineHeadSeq and live Epoch (detecting appends
// and rewinds automatically) and explicitly invalidated on in-place row updates or retirements.
type timelineViewCache struct {
	mu         sync.Mutex
	entries    map[string]*list.Element
	lru        *list.List
	totalBytes int
	// builds are the views being read from the store. An invalidation drops those of its agent, since they may hold a row from before the change.
	builds map[*cachedTimelineView]struct{}
}

// startBuild announces a view that is about to be read from the store.
func (c *timelineViewCache) startBuild(v *cachedTimelineView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.builds == nil {
		c.builds = make(map[*cachedTimelineView]struct{})
	}
	c.builds[v] = struct{}{}
}

// abandonBuild forgets a view that could not be read.
func (c *timelineViewCache) abandonBuild(v *cachedTimelineView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.builds, v)
}

func (c *timelineViewCache) peek(agentID string) *cachedTimelineView {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return nil
	}
	elem := c.entries[agentID]
	if elem == nil {
		return nil
	}
	c.lru.MoveToFront(elem)
	return elem.Value.(*cachedTimelineView)
}

func (c *timelineViewCache) has(agentID string) bool {
	c.mu.Lock()
	ok := c.entries != nil && c.entries[agentID] != nil
	c.mu.Unlock()
	return ok
}

// put ends the build of v and keeps v, unless one of its rows may have changed since startBuild.
func (c *timelineViewCache) put(v *cachedTimelineView) {
	if v.bytes > maxSingleTimelineViewBytes {
		c.invalidate(v.agentID)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, current := c.builds[v]; !current {
		return
	}
	delete(c.builds, v)
	if c.entries == nil {
		c.entries = make(map[string]*list.Element, 8)
		c.lru = list.New()
	}
	if elem, ok := c.entries[v.agentID]; ok {
		old := elem.Value.(*cachedTimelineView)
		c.totalBytes -= old.bytes
		elem.Value = v
		c.totalBytes += v.bytes
		c.lru.MoveToFront(elem)
	} else {
		elem := c.lru.PushFront(v)
		c.entries[v.agentID] = elem
		c.totalBytes += v.bytes
	}
	for len(c.entries) > maxCachedTimelineViews || (c.totalBytes > maxCachedTimelineViewBytes && len(c.entries) > 1) {
		oldest := c.lru.Back()
		if oldest == nil {
			break
		}
		c.lru.Remove(oldest)
		evicted := oldest.Value.(*cachedTimelineView)
		delete(c.entries, evicted.agentID)
		c.totalBytes -= evicted.bytes
	}
}

func (c *timelineViewCache) invalidate(agentID string) {
	c.mu.Lock()
	for v := range c.builds {
		if v.agentID == agentID {
			delete(c.builds, v)
		}
	}
	if c.entries != nil {
		if elem, ok := c.entries[agentID]; ok {
			c.lru.Remove(elem)
			evicted := elem.Value.(*cachedTimelineView)
			c.totalBytes -= evicted.bytes
			delete(c.entries, agentID)
		}
	}
	c.mu.Unlock()
}

func (m *Manager) invalidateTimelineView(agentID string) {
	if agentID != "" {
		m.timelineViews.invalidate(agentID)
	}
}

func (m *Manager) agentEpoch(agentID string) int {
	if la, ok := m.lookup(agentID); ok {
		la.mu.Lock()
		ep := la.snap.Epoch
		la.mu.Unlock()
		return ep
	}
	return 0
}

// lowerASCIIFast returns strings.ToLower(s) without allocating when s is already lowercase ASCII.
func lowerASCIIFast(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return strings.ToLower(s)
		}
		if c >= 'A' && c <= 'Z' {
			b := make([]byte, len(s))
			copy(b, s[:i])
			for j := i; j < len(s); j++ {
				cj := s[j]
				if cj >= utf8.RuneSelf {
					return strings.ToLower(s)
				}
				if cj >= 'A' && cj <= 'Z' {
					cj += 'a' - 'A'
				}
				b[j] = cj
			}
			return string(b)
		}
	}
	return s
}

func appendRowsToView(rows []protocol.TimelineRow, withLower bool, readEntries []cachedReadEntry, baseEntries []readEntry, actLines []string, bytes int) ([]cachedReadEntry, []readEntry, []string, int) {
	for i := range rows {
		r := &rows[i]
		comp := r.Item.Type == protocol.TimelineCompaction
		act := activityLine(r.Item)
		var rline string
		if comp {
			rline = readLine(r.Item)
		} else {
			rline = act
		}
		if act != "" {
			actLines = append(actLines, act)
			if comp {
				bytes += len(act) + 16
			} else {
				bytes += 16
			}
		}
		if rline != "" {
			entry := cachedReadEntry{
				seq:        r.Sequence,
				compaction: comp,
				line:       rline,
			}
			bytes += len(rline) + cachedReadEntryOverheadByte
			if withLower {
				entry.lower = lowerASCIIFast(rline)
				entry.bloom = buildTrigramBloom(entry.lower)
				if entry.lower != rline {
					bytes += len(entry.lower)
				}
			}
			readEntries = append(readEntries, entry)
			baseEntries = append(baseEntries, readEntry{seq: r.Sequence, compaction: comp})
		}
	}
	return readEntries, baseEntries, actLines, bytes
}

func (v *cachedTimelineView) ensureLower() {
	v.mu.RLock()
	ready := v.hasLower
	v.mu.RUnlock()
	if ready {
		return
	}
	v.mu.Lock()
	if !v.hasLower {
		for i := range v.readEntries {
			e := &v.readEntries[i]
			e.lower = lowerASCIIFast(e.line)
			e.bloom = buildTrigramBloom(e.lower)
			if e.lower != e.line {
				v.bytes += len(e.lower)
			}
		}
		v.hasLower = true
	}
	v.mu.Unlock()
}

// getTimelineView returns a coherent, up-to-date rendered timeline view for agentID.
func (m *Manager) getTimelineView(agentID string, epoch int, needLower bool) (*cachedTimelineView, error) {
	headSeq, err := m.store.TimelineHeadSeq(agentID)
	if err != nil {
		return nil, err
	}
	if v := m.timelineViews.peek(agentID); v != nil {
		v.mu.RLock()
		vEpoch := v.epoch
		vHead := v.headSeq
		vHasLower := v.hasLower
		v.mu.RUnlock()

		if vEpoch == epoch && vHead == headSeq {
			if needLower && !vHasLower {
				v.ensureLower()
			}
			return v, nil
		}
		if vEpoch == epoch && headSeq > vHead {
			// Incremental append: fetch only rows added after vHead.
			var delta []protocol.TimelineRow
			after := vHead
			for {
				rows, more, _, ferr := m.store.FetchTimeline(agentID, after, 1000, false)
				if ferr != nil {
					return nil, ferr
				}
				delta = append(delta, rows...)
				if len(rows) > 0 {
					after = rows[len(rows)-1].Sequence
				}
				if !more || len(rows) == 0 {
					break
				}
			}
			v.mu.Lock()
			if v.epoch == epoch && v.headSeq == vHead {
				oldLen := len(v.readEntries)
				v.readEntries, v.baseEntries, v.actLines, v.bytes = appendRowsToView(delta, v.hasLower, v.readEntries, v.baseEntries, v.actLines, v.bytes)
				// Rows appended since the head was read are in the delta too.
				v.headSeq = max(headSeq, after)
				if len(v.termPostings) > 0 && len(v.readEntries) > oldLen {
					// Keep cached postings coherent by scanning only the newly appended entries.
					for term, hits := range v.termPostings {
						useBloom := len(term) >= 3
						var q trigramBloom
						if useBloom {
							q = buildTrigramBloom(term)
						}
						for i := oldLen; i < len(v.readEntries); i++ {
							e := &v.readEntries[i]
							if (!useBloom || e.bloom.mightContain(&q)) && strings.Contains(e.lower, term) {
								hits = append(hits, i)
							}
						}
						v.termPostings[term] = hits
					}
				}
			}
			tooBig := v.bytes > maxSingleTimelineViewBytes
			vHasLower = v.hasLower
			v.mu.Unlock()
			if tooBig {
				m.timelineViews.invalidate(agentID)
			}
			if needLower && !vHasLower {
				v.ensureLower()
			}
			return v, nil
		}
	}

	// Full build from store.
	v := &cachedTimelineView{
		agentID:  agentID,
		epoch:    epoch,
		headSeq:  headSeq,
		hasLower: needLower,
	}
	m.timelineViews.startBuild(v)
	var after int64
	for {
		rows, more, _, ferr := m.store.FetchTimeline(agentID, after, 1000, false)
		if ferr != nil {
			m.timelineViews.abandonBuild(v)
			return nil, ferr
		}
		if len(rows) > 0 {
			if cap(v.readEntries) == 0 {
				initCap := len(rows)
				if more {
					initCap = len(rows) * 4
				}
				v.readEntries = make([]cachedReadEntry, 0, initCap)
				v.baseEntries = make([]readEntry, 0, initCap)
				v.actLines = make([]string, 0, initCap)
			}
			v.readEntries, v.baseEntries, v.actLines, v.bytes = appendRowsToView(rows, needLower, v.readEntries, v.baseEntries, v.actLines, v.bytes)
			after = rows[len(rows)-1].Sequence
		}
		if !more || len(rows) == 0 {
			break
		}
	}
	// Rows appended since the head was read are in the view too.
	v.headSeq = max(headSeq, after)
	m.timelineViews.put(v)
	return v, nil
}
