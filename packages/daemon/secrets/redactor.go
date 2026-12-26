package secrets

import (
	"encoding/base64"
	"net/url"
	"sort"
	"strings"
	"sync"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type trieEdge struct {
	b    byte
	next int32
}

// trieNode is pointer-free (12 bytes, noscan) for dense L1 cache packing and zero GC scanning.
// markerIdx == 0 means no marker; non-zero indexes into Redactor.markers.
type trieNode struct {
	edgeStart uint32
	edgeCount uint32
	markerIdx uint32
}

type flatTrie struct {
	rootFast [256]uint8
	rootNext [256]int32
	nodes    []trieNode
	edges    []trieEdge
}

func (t *flatTrie) step(node int32, c byte) int32 {
	n := &t.nodes[node]
	cnt := n.edgeCount
	if cnt == 0 {
		return 0
	}
	start := n.edgeStart
	if cnt == 1 {
		if t.edges[start].b == c {
			return t.edges[start].next
		}
		return 0
	}
	if cnt <= 8 {
		end := start + cnt
		for i := start; i < end; i++ {
			e := t.edges[i]
			if e.b == c {
				return e.next
			}
			if e.b > c {
				return 0
			}
		}
		return 0
	}
	lo, hi := start, start+cnt
	for lo < hi {
		mid := lo + (hi-lo)/2
		b := t.edges[mid].b
		if b < c {
			lo = mid + 1
		} else if b > c {
			hi = mid
		} else {
			return t.edges[mid].next
		}
	}
	return 0
}

type triePattern struct {
	pattern   string
	markerIdx uint32
}

type trieBuildEdge struct {
	b        byte
	next     int32
	nextEdge int32
}

type trieBuildNode struct {
	firstEdge int32
	edgeCount uint32
	markerIdx uint32
}

type trieBuildScratch struct {
	nodes []trieBuildNode
	edges []trieBuildEdge
}

var trieBuildScratchPool = sync.Pool{
	New: func() any {
		return &trieBuildScratch{
			nodes: make([]trieBuildNode, 0, 2048),
			edges: make([]trieBuildEdge, 0, 2048),
		}
	},
}

func buildFlatTrie(pats []triePattern, reverse bool) flatTrie {
	sc := trieBuildScratchPool.Get().(*trieBuildScratch)
	bnodes := append(sc.nodes[:0], trieBuildNode{firstEdge: -1})
	bedges := sc.edges[:0]

	for _, tp := range pats {
		p := tp.pattern
		if len(p) == 0 {
			continue
		}
		cur := int32(0)
		if !reverse {
			for i := 0; i < len(p); i++ {
				c := p[i]
				next := int32(0)
				for ei := bnodes[cur].firstEdge; ei >= 0; ei = bedges[ei].nextEdge {
					if bedges[ei].b == c {
						next = bedges[ei].next
						break
					}
				}
				if next == 0 {
					next = int32(len(bnodes))
					bnodes = append(bnodes, trieBuildNode{firstEdge: -1})
					ei := int32(len(bedges))
					bedges = append(bedges, trieBuildEdge{b: c, next: next, nextEdge: bnodes[cur].firstEdge})
					bnodes[cur].firstEdge = ei
					bnodes[cur].edgeCount++
				}
				cur = next
			}
		} else {
			for i := len(p) - 1; i >= 0; i-- {
				c := p[i]
				next := int32(0)
				for ei := bnodes[cur].firstEdge; ei >= 0; ei = bedges[ei].nextEdge {
					if bedges[ei].b == c {
						next = bedges[ei].next
						break
					}
				}
				if next == 0 {
					next = int32(len(bnodes))
					bnodes = append(bnodes, trieBuildNode{firstEdge: -1})
					ei := int32(len(bedges))
					bedges = append(bedges, trieBuildEdge{b: c, next: next, nextEdge: bnodes[cur].firstEdge})
					bnodes[cur].firstEdge = ei
					bnodes[cur].edgeCount++
				}
				cur = next
			}
		}
		if bnodes[cur].markerIdx == 0 {
			bnodes[cur].markerIdx = tp.markerIdx
		}
	}

	var ft flatTrie
	ft.nodes = make([]trieNode, len(bnodes))
	ft.edges = make([]trieEdge, 0, len(bedges))

	for i := range bnodes {
		cnt := bnodes[i].edgeCount
		start := uint32(len(ft.edges))
		if cnt == 1 {
			e := bedges[bnodes[i].firstEdge]
			ft.edges = append(ft.edges, trieEdge{b: e.b, next: e.next})
		} else if cnt > 1 {
			for ei := bnodes[i].firstEdge; ei >= 0; ei = bedges[ei].nextEdge {
				e := bedges[ei]
				ft.edges = append(ft.edges, trieEdge{b: e.b, next: e.next})
			}
			// Insertion sort in-place on the small per-node edge slice (typically 2-16 edges).
			seg := ft.edges[start : start+cnt]
			for j := 1; j < len(seg); j++ {
				key := seg[j]
				k := j - 1
				for k >= 0 && seg[k].b > key.b {
					seg[k+1] = seg[k]
					k--
				}
				seg[k+1] = key
			}
		}
		ft.nodes[i] = trieNode{
			edgeStart: start,
			edgeCount: cnt,
			markerIdx: bnodes[i].markerIdx,
		}
		if i == 0 {
			for j := start; j < start+cnt; j++ {
				e := ft.edges[j]
				ft.rootFast[e.b] = 1
				ft.rootNext[e.b] = e.next
			}
		}
	}
	if cap(bnodes) <= 32768 && cap(bedges) <= 32768 {
		sc.nodes = bnodes[:0]
		sc.edges = bedges[:0]
		trieBuildScratchPool.Put(sc)
	}
	return ft
}

// isURLUnreserved reports whether every byte in s is RFC 3986 unreserved ([A-Za-z0-9._~-]),
// for which url.QueryEscape, url.PathEscape, and url.UserPassword escaping are all identity no-ops.
func isURLUnreserved(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			continue
		}
		return false
	}
	return true
}

// Redactor replaces every registered secret value, and its common encodings, with protocol.RedactedMarker of the secret's name. A nil Redactor redacts nothing.
type Redactor struct {
	fwd     flatTrie
	rev     flatTrie
	markers []string
	minLen  int
	maxLen  int

	// Fast prefilters:
	// - rootCount <= 2 enables SIMD strings.IndexByte screening.
	// - inPattern marks every byte occurring anywhere in any registered pattern, letting SafeCut, CutTail, ValueStart and isCleanPiece stop at the first non-pattern delimiter (spaces, newlines, punctuation) in O(1).
	// - fwdPair / revPair are exact 65536-bit (8 KB) 2-byte prefix/suffix bitmaps that reject >99.9% of false starts without touching trie nodes.
	// - wmShift is a Wu-Manber shift table (8 KB, L1-resident): 3-byte blocks when minLen >= 4 (eliminating 2-byte base64 collisions), 2-byte blocks when minLen in [2, 3].
	rootCount int
	rootB0    byte
	rootB1    byte
	inPattern [256]uint8
	fwdPair   [1024]uint64
	revPair   [1024]uint64
	wmShift   [16384]uint8
}

func wmHash2(a, b byte) uint32 {
	return ((uint32(a) << 7) ^ uint32(b) ^ (uint32(a) >> 1)) & 16383
}

func wmHash3(a, b, c byte) uint32 {
	return ((uint32(a) << 11) ^ (uint32(b) << 6) ^ uint32(c) ^ (uint32(a) >> 2) ^ (uint32(b) >> 3)) & 16383
}

func (r *Redactor) hasFwdPair(a, b byte) bool {
	idx := uint16(a)<<8 | uint16(b)
	return r.fwdPair[idx>>6]&(1<<(idx&63)) != 0
}

func (r *Redactor) hasRevPair(a, b byte) bool {
	idx := uint16(a)<<8 | uint16(b)
	return r.revPair[idx>>6]&(1<<(idx&63)) != 0
}

// NewRedactor builds the redactor for values by secret name, or nil when there are none. Each value is matched as written, in standard and URL base64 (padded and not) and URL-escaped. Where two forms overlap the longest wins, and where two secrets share a form the first name in order does.
func NewRedactor(values map[string]string) *Redactor {
	pairs := make([]namedValue, 0, len(values))
	for name, v := range values {
		pairs = append(pairs, namedValue{name: name, value: v})
	}
	return newRedactor(pairs)
}

// namedValue is one secret value; a name may have several, as when a workspace secret hides a project secret of the same name that can still be printed from elsewhere.
type namedValue struct{ name, value string }

func newRedactor(values []namedValue) *Redactor {
	sort.SliceStable(values, func(i, j int) bool { return values[i].name < values[j].name })
	owner := make(map[string]string, len(values)*4)
	addForm := func(f, name string) {
		if _, taken := owner[f]; !taken {
			owner[f] = name
		}
	}
	for _, nv := range values {
		name, v := nv.name, nv.value
		if len(v) < protocol.MinSecretValueLen {
			continue
		}
		addForm(v, name)
		vb := unsafe.Slice(unsafe.StringData(v), len(v))
		b64Std := base64.StdEncoding.EncodeToString(vb)
		addForm(b64Std, name)
		rawStd := strings.TrimRight(b64Std, "=")
		if rawStd != b64Std {
			addForm(rawStd, name)
		}
		if strings.IndexByte(b64Std, '+') >= 0 || strings.IndexByte(b64Std, '/') >= 0 {
			b64URL := base64.URLEncoding.EncodeToString(vb)
			addForm(b64URL, name)
			rawURL := strings.TrimRight(b64URL, "=")
			if rawURL != b64URL {
				addForm(rawURL, name)
			}
		}
		if !isURLUnreserved(v) {
			if qe := url.QueryEscape(v); qe != v {
				addForm(qe, name)
			}
			if pe := url.PathEscape(v); pe != v {
				addForm(pe, name)
			}
			// The password of an address escapes other characters than a query or a path does.
			if up := strings.TrimPrefix(url.UserPassword("", v).String(), ":"); up != v {
				addForm(up, name)
			}
		}
	}
	if len(owner) == 0 {
		return nil
	}
	pats := make([]triePattern, 0, len(owner))
	markers := make([]string, 1, len(values)+1) // index 0 is ""
	markerIdxByName := make(map[string]uint32, len(values))
	minLen := int(^uint(0) >> 1)
	maxLen := 0
	for f, name := range owner {
		if len(f) < minLen {
			minLen = len(f)
		}
		if len(f) > maxLen {
			maxLen = len(f)
		}
		idx, ok := markerIdxByName[name]
		if !ok {
			idx = uint32(len(markers))
			markers = append(markers, protocol.RedactedMarker(name))
			markerIdxByName[name] = idx
		}
		pats = append(pats, triePattern{
			pattern:   f,
			markerIdx: idx,
		})
	}
	r := &Redactor{
		fwd:     buildFlatTrie(pats, false),
		rev:     buildFlatTrie(pats, true),
		markers: markers,
		minLen:  minLen,
		maxLen:  maxLen,
	}
	for b := 0; b < 256; b++ {
		if r.fwd.rootFast[b] != 0 {
			switch r.rootCount {
			case 0:
				r.rootB0 = byte(b)
			case 1:
				r.rootB1 = byte(b)
			}
			r.rootCount++
		}
	}
	for _, tp := range pats {
		p := tp.pattern
		for i := 0; i < len(p); i++ {
			r.inPattern[p[i]] = 1
		}
	}
	if minLen >= 4 {
		maxShift := minLen - 2
		if maxShift > 255 {
			maxShift = 255
		}
		r.wmShift[0] = uint8(maxShift)
		for filled := 1; filled < len(r.wmShift); filled *= 2 {
			copy(r.wmShift[filled:], r.wmShift[:filled])
		}
		for _, tp := range pats {
			p := tp.pattern
			fp := uint16(p[0])<<8 | uint16(p[1])
			r.fwdPair[fp>>6] |= 1 << (fp & 63)
			rp := uint16(p[len(p)-1])<<8 | uint16(p[len(p)-2])
			r.revPair[rp>>6] |= 1 << (rp & 63)
			for j := 0; j < minLen-2; j++ {
				d := (minLen - 3) - j
				if d > 255 {
					d = 255
				}
				h := wmHash3(p[j], p[j+1], p[j+2])
				if uint8(d) < r.wmShift[h] {
					r.wmShift[h] = uint8(d)
				}
			}
		}
	} else if minLen >= 2 {
		maxShift := minLen - 1
		if maxShift > 255 {
			maxShift = 255
		}
		r.wmShift[0] = uint8(maxShift)
		for filled := 1; filled < len(r.wmShift); filled *= 2 {
			copy(r.wmShift[filled:], r.wmShift[:filled])
		}
		for _, tp := range pats {
			p := tp.pattern
			fp := uint16(p[0])<<8 | uint16(p[1])
			r.fwdPair[fp>>6] |= 1 << (fp & 63)
			rp := uint16(p[len(p)-1])<<8 | uint16(p[len(p)-2])
			r.revPair[rp>>6] |= 1 << (rp & 63)
			for j := 0; j < minLen-1; j++ {
				d := (minLen - 2) - j
				if d > 255 {
					d = 255
				}
				h := wmHash2(p[j], p[j+1])
				if uint8(d) < r.wmShift[h] {
					r.wmShift[h] = uint8(d)
				}
			}
		}
	}
	return r
}

func (r *Redactor) matchAt(s string, i int) (bestEnd int, bestMarker string) {
	node := r.fwd.rootNext[s[i]]
	var bestIdx uint32
	if idx := r.fwd.nodes[node].markerIdx; idx != 0 {
		bestEnd = i + 1
		bestIdx = idx
	}
	n := len(s)
	for j := i + 1; j < n; j++ {
		node = r.fwd.step(node, s[j])
		if node == 0 {
			break
		}
		if idx := r.fwd.nodes[node].markerIdx; idx != 0 {
			bestEnd = j + 1
			bestIdx = idx
		}
	}
	if bestIdx != 0 {
		bestMarker = r.markers[bestIdx]
	}
	return bestEnd, bestMarker
}

func (r *Redactor) noRootByte(s string) bool {
	if r.rootCount == 1 {
		return strings.IndexByte(s, r.rootB0) < 0
	}
	if r.rootCount == 2 {
		return strings.IndexByte(s, r.rootB0) < 0 && strings.IndexByte(s, r.rootB1) < 0
	}
	return false
}

// Redact returns s with every secret value masked.
func (r *Redactor) Redact(s string) string {
	if r == nil || len(s) < r.minLen {
		return s
	}
	n := len(s)
	m := r.minLen
	if r.rootCount == 1 || (r.rootCount == 2 && (m < 4 || n <= 64)) {
		if r.noRootByte(s) {
			return s
		}
	}
	if m < 2 {
		return r.redactSimple(s)
	}
	var b strings.Builder
	lastCopied := 0
	pos := m - 1
	if m >= 4 {
		wm := &r.wmShift
		for pos < n {
			c := s[pos]
			sh := int(wm[wmHash3(s[pos-2], s[pos-1], c)])
			if sh > 0 {
				pos += sh
				continue
			}
			start := pos - m + 1
			if r.hasFwdPair(s[start], s[start+1]) {
				if bestEnd, bestMarker := r.matchAt(s, start); bestEnd > 0 {
					if b.Cap() == 0 {
						b.Grow(n)
					}
					b.WriteString(s[lastCopied:start])
					b.WriteString(bestMarker)
					lastCopied = bestEnd
					pos = bestEnd + m - 1
					continue
				}
			}
			pos++
		}
	} else {
		wm := &r.wmShift
		for pos < n {
			sh := int(wm[wmHash2(s[pos-1], s[pos])])
			if sh > 0 {
				pos += sh
				continue
			}
			start := pos - m + 1
			if r.hasFwdPair(s[start], s[start+1]) {
				if bestEnd, bestMarker := r.matchAt(s, start); bestEnd > 0 {
					if b.Cap() == 0 {
						b.Grow(n)
					}
					b.WriteString(s[lastCopied:start])
					b.WriteString(bestMarker)
					lastCopied = bestEnd
					pos = bestEnd + m - 1
					continue
				}
			}
			pos++
		}
	}
	if lastCopied == 0 {
		return s
	}
	b.WriteString(s[lastCopied:])
	return b.String()
}

func (r *Redactor) redactSimple(s string) string {
	n := len(s)
	var b strings.Builder
	lastCopied := 0
	i := 0
	for i < n {
		for i < n && r.fwd.rootFast[s[i]] == 0 {
			i++
		}
		if i >= n {
			break
		}
		if bestEnd, bestMarker := r.matchAt(s, i); bestEnd > 0 {
			if b.Cap() == 0 {
				b.Grow(n)
			}
			b.WriteString(s[lastCopied:i])
			b.WriteString(bestMarker)
			lastCopied = bestEnd
			i = bestEnd
			continue
		}
		i++
	}
	if lastCopied == 0 {
		return s
	}
	b.WriteString(s[lastCopied:])
	return b.String()
}

// isCleanPiece reports whether s contains no complete secret pattern and no trailing proper prefix
// of any secret pattern, allowing Stream.Write to pass s through in a single zero-alloc scan.
func (r *Redactor) isCleanPiece(s string) bool {
	n := len(s)
	if n == 0 {
		return true
	}
	m := r.minLen
	lastInPat := r.inPattern[s[n-1]] != 0
	if n < m {
		// Shorter than minLen: no complete match can exist. If the last byte does not occur
		// anywhere in any pattern, no suffix can be a proper prefix either.
		if !lastInPat {
			return true
		}
		if r.rootCount <= 2 && r.noRootByte(s) {
			return true
		}
		if m < 2 {
			return r.isCleanSimple(s)
		}
		// Check 1-byte trailing prefix at s[n-1] first (O(1)).
		if r.fwd.rootFast[s[n-1]] != 0 {
			node := r.fwd.rootNext[s[n-1]]
			if r.fwd.nodes[node].edgeCount > 0 || r.fwd.nodes[node].markerIdx != 0 {
				return false
			}
		}
		// Tighten tailStart to the last non-pattern barrier byte.
		tailStart := max(0, n-r.maxLen+1)
		for k := n - 2; k >= tailStart; k-- {
			if r.inPattern[s[k]] == 0 {
				tailStart = k + 1
				break
			}
		}
		for i := tailStart; i < n-1; i++ {
			if r.fwd.rootFast[s[i]] == 0 || !r.hasFwdPair(s[i], s[i+1]) {
				continue
			}
			node := r.fwd.rootNext[s[i]]
			j := i + 1
			for j < n {
				node = r.fwd.step(node, s[j])
				if node == 0 {
					break
				}
				if r.fwd.nodes[node].markerIdx != 0 {
					return false
				}
				j++
			}
			if node != 0 && r.fwd.nodes[node].edgeCount > 0 {
				return false
			}
		}
		return true
	}
	if r.rootCount == 1 || (r.rootCount == 2 && (m < 4 || n <= 64)) {
		if r.noRootByte(s) {
			return true
		}
	}
	if m < 2 {
		return r.isCleanSimple(s)
	}
	// Check 1-byte trailing prefix at s[n-1] first (O(1)).
	if lastInPat && r.fwd.rootFast[s[n-1]] != 0 {
		node := r.fwd.rootNext[s[n-1]]
		if r.fwd.nodes[node].edgeCount > 0 || r.fwd.nodes[node].markerIdx != 0 {
			return false
		}
	}
	// Check complete matches anywhere in s using Wu-Manber shift skips.
	pos := m - 1
	if m >= 4 {
		wm := &r.wmShift
		for pos < n {
			c := s[pos]
			sh := int(wm[wmHash3(s[pos-2], s[pos-1], c)])
			if sh > 0 {
				pos += sh
				continue
			}
			start := pos - m + 1
			if r.hasFwdPair(s[start], s[start+1]) {
				if bestEnd, _ := r.matchAt(s, start); bestEnd > 0 {
					return false
				}
			}
			pos++
		}
	} else {
		wm := &r.wmShift
		for pos < n {
			sh := int(wm[wmHash2(s[pos-1], s[pos])])
			if sh > 0 {
				pos += sh
				continue
			}
			start := pos - m + 1
			if r.hasFwdPair(s[start], s[start+1]) {
				if bestEnd, _ := r.matchAt(s, start); bestEnd > 0 {
					return false
				}
			}
			pos++
		}
	}
	if !lastInPat {
		return true
	}
	// Check trailing proper prefixes of length >= 2 starting after the last non-pattern byte.
	tailStart := max(0, n-r.maxLen+1)
	for k := n - 2; k >= tailStart; k-- {
		if r.inPattern[s[k]] == 0 {
			tailStart = k + 1
			break
		}
	}
	for i := tailStart; i < n-1; i++ {
		if r.fwd.rootFast[s[i]] == 0 || !r.hasFwdPair(s[i], s[i+1]) {
			continue
		}
		node := r.fwd.rootNext[s[i]]
		j := i + 1
		for j < n {
			node = r.fwd.step(node, s[j])
			if node == 0 {
				break
			}
			if r.fwd.nodes[node].markerIdx != 0 {
				return false
			}
			j++
		}
		if node != 0 && r.fwd.nodes[node].edgeCount > 0 {
			return false
		}
	}
	return true
}

func (r *Redactor) isCleanSimple(s string) bool {
	n := len(s)
	for i := 0; i < n; i++ {
		if r.fwd.rootFast[s[i]] == 0 {
			continue
		}
		node := r.fwd.rootNext[s[i]]
		if r.fwd.nodes[node].markerIdx != 0 {
			return false
		}
		j := i + 1
		for j < n {
			node = r.fwd.step(node, s[j])
			if node == 0 {
				break
			}
			if r.fwd.nodes[node].markerIdx != 0 {
				return false
			}
			j++
		}
		if node != 0 && r.fwd.nodes[node].edgeCount > 0 {
			return false
		}
	}
	return true
}

// RedactDetail masks secrets in every text of a tool call detail, its raw input included, and returns a copy; nil stays nil.
func (r *Redactor) RedactDetail(d *protocol.ToolCallDetail) *protocol.ToolCallDetail {
	if r == nil || d == nil {
		return d
	}
	out := *d
	out.Command = r.Redact(out.Command)
	out.Cwd = r.Redact(out.Cwd)
	out.Output = r.Redact(out.Output)
	out.FilePath = r.Redact(out.FilePath)
	out.OldString = r.Redact(out.OldString)
	out.NewString = r.Redact(out.NewString)
	out.Content = r.Redact(out.Content)
	out.Query = r.Redact(out.Query)
	out.URL = r.Redact(out.URL)
	out.Description = r.Redact(out.Description)
	out.RawInput = r.RedactMap(d.RawInput)
	return &out
}

// RedactMap masks secrets in every string of a decoded JSON object and returns a copy; nil stays nil.
func (r *Redactor) RedactMap(m map[string]any) map[string]any {
	if r == nil || m == nil {
		return m
	}
	out, _ := r.redactValue(m).(map[string]any)
	return out
}

// redactValue masks the strings of a decoded JSON value, copying maps and slices.
func (r *Redactor) redactValue(v any) any {
	switch t := v.(type) {
	case string:
		return r.Redact(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = r.redactValue(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = r.redactValue(x)
		}
		return out
	}
	return v
}

// Stream redacts text that arrives in pieces, such as a session's streamed reply, so a value split across pieces is still masked. Write holds back the end of what it was given while it could be the start of a value, and Flush releases it when the text ends.
type Stream struct {
	r     *Redactor
	carry string
}

// NewStream starts a stream over r; a nil Redactor's stream passes text through.
func (r *Redactor) NewStream() *Stream { return &Stream{r: r} }

// Write takes the next piece and returns the redacted text that is safe to show now, which may be empty.
func (st *Stream) Write(piece string) string {
	if st.r == nil {
		return piece
	}
	if piece == "" {
		return ""
	}
	if st.carry == "" {
		if len(piece) < st.r.minLen && st.r.inPattern[piece[len(piece)-1]] == 0 {
			return piece
		}
		if st.r.isCleanPiece(piece) {
			return piece
		}
		cut := st.r.SafeCut(piece)
		st.carry = piece[cut:]
		if cut == 0 {
			return ""
		}
		return st.r.Redact(piece[:cut])
	}
	pending := st.carry + piece
	cut := st.r.SafeCut(pending)
	st.carry = pending[cut:]
	if cut == 0 {
		return ""
	}
	return st.r.Redact(pending[:cut])
}

// WriteTo feeds a byte slice into the stream and passes the safe-to-emit redacted text to emit without allocating a string copy of piece on the common clean path. The string passed to emit must not be retained beyond the callback.
func (st *Stream) WriteTo(piece []byte, emit func(string)) {
	if len(piece) == 0 {
		return
	}
	if st.r == nil {
		emit(unsafe.String(unsafe.SliceData(piece), len(piece)))
		return
	}
	if st.carry == "" {
		view := unsafe.String(unsafe.SliceData(piece), len(piece))
		if (len(piece) < st.r.minLen && st.r.inPattern[piece[len(piece)-1]] == 0) || st.r.isCleanPiece(view) {
			emit(view)
			return
		}
		cut := st.r.SafeCut(view)
		if cut < len(piece) {
			// Copy held tail so st.carry never aliases caller's mutable slice.
			st.carry = string(piece[cut:])
		}
		if cut == 0 {
			return
		}
		emit(st.r.Redact(view[:cut]))
		return
	}
	pending := st.carry + string(piece)
	cut := st.r.SafeCut(pending)
	st.carry = pending[cut:]
	if cut == 0 {
		return
	}
	emit(st.r.Redact(pending[:cut]))
}

// Flush returns the redacted text Write held back.
func (st *Stream) Flush() string {
	rest := st.carry
	st.carry = ""
	if st.r == nil || rest == "" {
		return rest
	}
	return st.r.Redact(rest)
}

// SafeCut is the length of the prefix of s that redacts the same whatever follows s: it ends before any tail of s that could begin a value still arriving, and before any whole value that would cross it.
func (r *Redactor) SafeCut(s string) int {
	cut := len(s)
	if r == nil || cut == 0 {
		return cut
	}
	if r.inPattern[s[cut-1]] == 0 {
		return cut
	}
	start := max(0, cut-r.maxLen+1)
	for k := cut - 2; k >= start; k-- {
		if r.inPattern[s[k]] == 0 {
			start = k + 1
			break
		}
	}
	if r.rootCount <= 2 && r.noRootByte(s[start:]) {
		return cut
	}
	usePair := r.minLen >= 2
	for i := start; i < cut; i++ {
		if r.fwd.rootFast[s[i]] == 0 {
			continue
		}
		if i+1 < cut && usePair && !r.hasFwdPair(s[i], s[i+1]) {
			continue
		}
		node := r.fwd.rootNext[s[i]]
		j := i + 1
		for j < cut {
			node = r.fwd.step(node, s[j])
			if node == 0 {
				break
			}
			j++
		}
		if node != 0 && r.fwd.nodes[node].edgeCount > 0 {
			cut = i
			break
		}
	}
	if cut == len(s) {
		return cut
	}
	return r.ValueStart(s, cut)
}

// ValueStart is where the secret value begins that i lies inside of in s, and i when it lies in none.
func (r *Redactor) ValueStart(s string, i int) int {
	if r == nil || i <= 0 || i >= len(s) {
		return i
	}
	n := len(s)
	usePair := r.minLen >= 2
	for {
		if i <= 0 || r.inPattern[s[i]] == 0 || r.inPattern[s[i-1]] == 0 {
			return i
		}
		moved := false
		start := max(0, i-r.maxLen+1)
		for k := i - 2; k >= start; k-- {
			if r.inPattern[s[k]] == 0 {
				start = k + 1
				break
			}
		}
		if r.rootCount <= 2 && r.noRootByte(s[start:i]) {
			return i
		}
		for pos := start; pos < i; pos++ {
			if r.fwd.rootFast[s[pos]] == 0 {
				continue
			}
			if usePair && !r.hasFwdPair(s[pos], s[pos+1]) {
				continue
			}
			node := r.fwd.rootNext[s[pos]]
			limit := min(n, pos+r.maxLen)
			for j := pos + 1; j < limit; j++ {
				node = r.fwd.step(node, s[j])
				if node == 0 {
					break
				}
				if j+1 > i && r.fwd.nodes[node].markerIdx != 0 {
					i = pos
					moved = true
					break
				}
			}
			if moved {
				break
			}
		}
		if !moved {
			return i
		}
	}
}

// CutTail is the length of the longest beginning of s that could be the end of a value whose first part was dropped.
func (r *Redactor) CutTail(s string) int {
	if r == nil || len(s) == 0 {
		return 0
	}
	maxN := min(r.maxLen-1, len(s))
	for k := 0; k < maxN; k++ {
		if r.inPattern[s[k]] == 0 {
			maxN = k
			break
		}
	}
	if maxN == 0 {
		return 0
	}
	usePair := r.minLen >= 2
	for n := maxN; n > 0; n-- {
		if r.rev.rootFast[s[n-1]] == 0 {
			continue
		}
		if n >= 2 && usePair && !r.hasRevPair(s[n-1], s[n-2]) {
			continue
		}
		node := r.rev.rootNext[s[n-1]]
		ok := true
		for k := n - 2; k >= 0; k-- {
			node = r.rev.step(node, s[k])
			if node == 0 {
				ok = false
				break
			}
		}
		if ok && r.rev.nodes[node].edgeCount > 0 {
			return n
		}
	}
	return 0
}
