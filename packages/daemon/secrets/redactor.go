package secrets

import (
	"encoding/base64"
	"net/url"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type trieEdge struct {
	b    byte
	next int32
}

type trieNode struct {
	edgeStart uint32
	edgeCount uint32
	marker    string
	hasChild  bool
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
	pattern string
	marker  string
}

func buildFlatTrie(pats []triePattern, reverse bool) flatTrie {
	type buildEdge struct {
		b    byte
		next int32
	}
	type buildNode struct {
		children []buildEdge
		marker   string
	}

	bnodes := make([]buildNode, 1, 64)
	for _, tp := range pats {
		p := tp.pattern
		if len(p) == 0 {
			continue
		}
		cur := int32(0)
		if !reverse {
			for i := 0; i < len(p); i++ {
				c := p[i]
				bn := &bnodes[cur]
				next := int32(0)
				for _, e := range bn.children {
					if e.b == c {
						next = e.next
						break
					}
				}
				if next == 0 {
					next = int32(len(bnodes))
					bnodes = append(bnodes, buildNode{})
					bnodes[cur].children = append(bnodes[cur].children, buildEdge{b: c, next: next})
				}
				cur = next
			}
		} else {
			for i := len(p) - 1; i >= 0; i-- {
				c := p[i]
				bn := &bnodes[cur]
				next := int32(0)
				for _, e := range bn.children {
					if e.b == c {
						next = e.next
						break
					}
				}
				if next == 0 {
					next = int32(len(bnodes))
					bnodes = append(bnodes, buildNode{})
					bnodes[cur].children = append(bnodes[cur].children, buildEdge{b: c, next: next})
				}
				cur = next
			}
		}
		if bnodes[cur].marker == "" {
			bnodes[cur].marker = tp.marker
		}
	}

	var ft flatTrie
	ft.nodes = make([]trieNode, len(bnodes))
	totalEdges := 0
	for i := range bnodes {
		totalEdges += len(bnodes[i].children)
	}
	ft.edges = make([]trieEdge, 0, totalEdges)

	for i := range bnodes {
		ch := bnodes[i].children
		if len(ch) > 1 {
			sort.Slice(ch, func(a, b int) bool { return ch[a].b < ch[b].b })
		}
		start := uint32(len(ft.edges))
		for _, e := range ch {
			ft.edges = append(ft.edges, trieEdge{b: e.b, next: e.next})
		}
		ft.nodes[i] = trieNode{
			edgeStart: start,
			edgeCount: uint32(len(ch)),
			marker:    bnodes[i].marker,
			hasChild:  len(ch) > 0,
		}
		if i == 0 {
			for _, e := range ch {
				ft.rootFast[e.b] = 1
				ft.rootNext[e.b] = e.next
			}
		}
	}
	return ft
}

// Redactor replaces every registered secret value, and its common encodings, with protocol.RedactedMarker of the secret's name. A nil Redactor redacts nothing.
type Redactor struct {
	fwd    flatTrie
	rev    flatTrie
	minLen int
	maxLen int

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
	owner := make(map[string]string)
	for _, nv := range values {
		name, v := nv.name, nv.value
		if len(v) < protocol.MinSecretValueLen {
			continue
		}
		forms := [8]string{
			v,
			base64.StdEncoding.EncodeToString([]byte(v)),
			base64.URLEncoding.EncodeToString([]byte(v)),
			base64.RawStdEncoding.EncodeToString([]byte(v)),
			base64.RawURLEncoding.EncodeToString([]byte(v)),
			url.QueryEscape(v),
			url.PathEscape(v),
			// The password of an address escapes other characters than a query or a path does.
			strings.TrimPrefix(url.UserPassword("", v).String(), ":"),
		}
		for _, f := range forms {
			if _, taken := owner[f]; !taken {
				owner[f] = name
			}
		}
	}
	if len(owner) == 0 {
		return nil
	}
	pats := make([]triePattern, 0, len(owner))
	minLen := int(^uint(0) >> 1)
	maxLen := 0
	for f, name := range owner {
		if len(f) < minLen {
			minLen = len(f)
		}
		if len(f) > maxLen {
			maxLen = len(f)
		}
		pats = append(pats, triePattern{
			pattern: f,
			marker:  protocol.RedactedMarker(name),
		})
	}
	r := &Redactor{
		fwd:    buildFlatTrie(pats, false),
		rev:    buildFlatTrie(pats, true),
		minLen: minLen,
		maxLen: maxLen,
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
		for i := range r.wmShift {
			r.wmShift[i] = uint8(maxShift)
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
		for i := range r.wmShift {
			r.wmShift[i] = uint8(maxShift)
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
	if m := r.fwd.nodes[node].marker; m != "" {
		bestEnd = i + 1
		bestMarker = m
	}
	n := len(s)
	for j := i + 1; j < n; j++ {
		node = r.fwd.step(node, s[j])
		if node == 0 {
			break
		}
		if m := r.fwd.nodes[node].marker; m != "" {
			bestEnd = j + 1
			bestMarker = m
		}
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
		for pos < n {
			c := s[pos]
			sh := int(r.wmShift[wmHash3(s[pos-2], s[pos-1], c)])
			if sh > 0 {
				pos += sh
				continue
			}
			start := pos - m + 1
			if r.fwd.rootFast[s[start]] != 0 && r.hasFwdPair(s[start], s[start+1]) {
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
		for pos < n {
			sh := int(r.wmShift[wmHash2(s[pos-1], s[pos])])
			if sh > 0 {
				pos += sh
				continue
			}
			start := pos - m + 1
			if r.fwd.rootFast[s[start]] != 0 && r.hasFwdPair(s[start], s[start+1]) {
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
			if r.fwd.nodes[node].hasChild || r.fwd.nodes[node].marker != "" {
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
				if r.fwd.nodes[node].marker != "" {
					return false
				}
				j++
			}
			if node != 0 && r.fwd.nodes[node].hasChild {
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
		if r.fwd.nodes[node].hasChild || r.fwd.nodes[node].marker != "" {
			return false
		}
	}
	// Check complete matches anywhere in s using Wu-Manber shift skips.
	pos := m - 1
	if m >= 4 {
		for pos < n {
			c := s[pos]
			sh := int(r.wmShift[wmHash3(s[pos-2], s[pos-1], c)])
			if sh > 0 {
				pos += sh
				continue
			}
			start := pos - m + 1
			if r.fwd.rootFast[s[start]] != 0 && r.hasFwdPair(s[start], s[start+1]) {
				if bestEnd, _ := r.matchAt(s, start); bestEnd > 0 {
					return false
				}
			}
			pos++
		}
	} else {
		for pos < n {
			sh := int(r.wmShift[wmHash2(s[pos-1], s[pos])])
			if sh > 0 {
				pos += sh
				continue
			}
			start := pos - m + 1
			if r.fwd.rootFast[s[start]] != 0 && r.hasFwdPair(s[start], s[start+1]) {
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
			if r.fwd.nodes[node].marker != "" {
				return false
			}
			j++
		}
		if node != 0 && r.fwd.nodes[node].hasChild {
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
		if r.fwd.nodes[node].marker != "" {
			return false
		}
		j := i + 1
		for j < n {
			node = r.fwd.step(node, s[j])
			if node == 0 {
				break
			}
			if r.fwd.nodes[node].marker != "" {
				return false
			}
			j++
		}
		if node != 0 && r.fwd.nodes[node].hasChild {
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
		if node != 0 && r.fwd.nodes[node].hasChild {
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
				if j+1 > i && r.fwd.nodes[node].marker != "" {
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
		if ok && r.rev.nodes[node].hasChild {
			return n
		}
	}
	return 0
}
