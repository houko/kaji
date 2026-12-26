package modals

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
)

// paletteScope is what part of the command center a query searches.
type paletteScope uint8

const (
	// scopeAll searches every row; with no words it is the empty query, which shows Needs you, Recent and the actions that apply.
	scopeAll paletteScope = iota
	// scopeActions (">") searches the actions only.
	scopeActions
	// scopeSessions ("@") searches the sessions.
	scopeSessions
	// scopeForge ("#") searches the change requests and issues.
	scopeForge
	// scopeSettings (",") searches the settings of state.SettingsIndex and Settings' sections.
	scopeSettings
	// scopeWorkspaces searches the workspaces the label:, host: and is:archived filters keep.
	scopeWorkspaces
	scopeFiles
)

// palettePrefixes maps the first character of a query to the scope it narrows the search to.
var palettePrefixes = map[byte]paletteScope{'>': scopeActions, '@': scopeSessions, '#': scopeForge, ',': scopeSettings}

// paletteQuery is a command center query read: the scope its prefix or filters narrow it to, the words that match rows, and the workspace filters.
type paletteQuery struct {
	Scope paletteScope
	// Text is the query's words without its prefix and filters.
	Text string
	// Labels and Hosts are the lower-case values of its label: and host: filters, each a part of a label's or a host's name; Archived is is:archived.
	Labels   []string
	Hosts    []string
	Archived bool
}

// Empty reports whether the query is the empty query, which shows Needs you, Recent and the actions instead of a search.
func (q paletteQuery) Empty() bool { return q.Scope == scopeAll && q.Text == "" }

// sameScope reports whether a and b search the same rows, whatever their words.
func sameScope(a, b paletteQuery) bool {
	return a.Scope == b.Scope && a.Archived == b.Archived && slices.Equal(a.Labels, b.Labels) && slices.Equal(a.Hosts, b.Hosts)
}

// isNormalizedSingleSpacedASCII reports whether s (already trimmed) contains only ASCII bytes with no tabs, newlines, or consecutive spaces, so strings.Join(strings.Fields(s), " ") == s.
func isNormalizedSingleSpacedASCII(s string) bool {
	prevSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return false
		}
		if c == ' ' {
			if prevSpace {
				return false
			}
			prevSpace = true
		} else if c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			return false
		} else {
			prevSpace = false
		}
	}
	return true
}

// parsePaletteQuery reads query: a leading ">", "@", "#" or "," narrows it to the actions, the sessions, the change requests and issues or the settings; otherwise label:x, host:x and is:archived words narrow it to the workspaces they keep, and the other words match rows.
func parsePaletteQuery(query string) paletteQuery {
	query = strings.TrimSpace(query)
	if query == "" {
		return paletteQuery{}
	}
	if scope, ok := palettePrefixes[query[0]]; ok {
		rest := strings.TrimSpace(query[1:])
		if rest == "" || isNormalizedSingleSpacedASCII(rest) {
			return paletteQuery{Scope: scope, Text: rest}
		}
		return paletteQuery{Scope: scope, Text: strings.Join(strings.Fields(rest), " ")}
	}
	// Fast path: without ':' no token can be label:, host:, or is:archived.
	if strings.IndexByte(query, ':') < 0 {
		if isNormalizedSingleSpacedASCII(query) {
			return paletteQuery{Text: query}
		}
		return paletteQuery{Text: strings.Join(strings.Fields(query), " ")}
	}
	var q paletteQuery
	var words []string
	for _, w := range strings.Fields(query) {
		lower := strings.ToLower(w)
		switch {
		case strings.HasPrefix(lower, "label:"):
			q.Labels = append(q.Labels, strings.TrimPrefix(lower, "label:"))
		case strings.HasPrefix(lower, "host:"):
			q.Hosts = append(q.Hosts, strings.TrimPrefix(lower, "host:"))
		case lower == "is:archived":
			q.Archived = true
		default:
			words = append(words, w)
		}
	}
	if q.Labels != nil || q.Hosts != nil || q.Archived {
		q.Scope = scopeWorkspaces
	}
	q.Text = strings.Join(words, " ")
	return q
}

// matchesAll reports whether every filter value is part of one of names, ignoring case; an empty value matches any name, and no names match no value.
func matchesAll(values, names []string) bool {
	for _, v := range values {
		found := false
		for _, n := range names {
			if containsFoldLower(n, v) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// isASCII reports whether s contains only 7-bit ASCII bytes, scanning 8 bytes at a time.
func isASCII(s string) bool {
	i := 0
	for ; i+8 <= len(s); i += 8 {
		w := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if w&0x8080808080808080 != 0 {
			return false
		}
	}
	for ; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// toLowerFast lowercases s without allocating when s is already lowercase ASCII.
func toLowerFast(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= utf8.RuneSelf {
			return strings.ToLower(s)
		}
	}
	return s
}

// findFoldAnchor picks the best non-letter byte index in a pre-lowercased ASCII needle for SIMD IndexByte anchoring, preferring non-space punctuation/digits over space. Returns -1 if all bytes are ASCII letters.
func findFoldAnchor(lowerNeedle string) int {
	spaceIdx := -1
	for i := 0; i < len(lowerNeedle); i++ {
		b := lowerNeedle[i]
		if b < 'a' || b > 'z' {
			if b != ' ' {
				return i
			}
			if spaceIdx < 0 {
				spaceIdx = i
			}
		}
	}
	return spaceIdx
}

// containsFoldASCIIAnchored reports whether strings.Contains(strings.ToLower(s), lowerNeedle) for a pre-verified ASCII lowerNeedle with precomputed anchorIdx from findFoldAnchor.
func containsFoldASCIIAnchored(s, lowerNeedle string, anchorIdx int) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if !isASCII(s) {
		return strings.Contains(strings.ToLower(s), lowerNeedle)
	}
	if len(s) < n {
		return false
	}
	if anchorIdx >= 0 {
		anchor := lowerNeedle[anchorIdx]
		tail := n - anchorIdx - 1
		searchStart := anchorIdx
		searchEnd := len(s) - tail
		for searchStart < searchEnd {
			off := strings.IndexByte(s[searchStart:searchEnd], anchor)
			if off < 0 {
				return false
			}
			start := searchStart + off - anchorIdx
			matched := true
			for j := 0; j < n; j++ {
				if j == anchorIdx {
					continue
				}
				b := s[start+j]
				nb := lowerNeedle[j]
				if nb >= 'a' && nb <= 'z' {
					if (b | 0x20) != nb {
						matched = false
						break
					}
				} else if b != nb {
					matched = false
					break
				}
			}
			if matched {
				return true
			}
			searchStart += off + 1
		}
		return false
	}
	// All needle bytes are ASCII letters 'a'..'z'; for 7-bit ASCII s, (b|0x20) == nb iff b is nb or its uppercase.
	first := lowerNeedle[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		if (s[i] | 0x20) != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			if (s[i+j] | 0x20) != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// containsFoldLower reports whether strings.Contains(strings.ToLower(s), lowerNeedle), avoiding allocations for ASCII inputs.
func containsFoldLower(s, lowerNeedle string) bool {
	if len(lowerNeedle) == 0 {
		return true
	}
	if !isASCII(lowerNeedle) {
		return strings.Contains(strings.ToLower(s), lowerNeedle)
	}
	return containsFoldASCIIAnchored(s, lowerNeedle, findFoldAnchor(lowerNeedle))
}

// hasPrefixFoldLower reports whether strings.HasPrefix(strings.ToLower(s), lowerPrefix), avoiding allocations for ASCII inputs.
func hasPrefixFoldLower(s, lowerPrefix string) bool {
	n := len(lowerPrefix)
	if n == 0 {
		return true
	}
	if !isASCII(lowerPrefix) || !isASCII(s) {
		return strings.HasPrefix(strings.ToLower(s), lowerPrefix)
	}
	if len(s) < n {
		return false
	}
	for i := 0; i < n; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

// equalFoldLower reports whether strings.ToLower(s) == lowerTarget, avoiding allocations for ASCII inputs.
func equalFoldLower(s, lowerTarget string) bool {
	if !isASCII(lowerTarget) || !isASCII(s) {
		return strings.ToLower(s) == lowerTarget
	}
	if len(s) != len(lowerTarget) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerTarget[i] {
			return false
		}
	}
	return true
}

type paletteItemSpan struct {
	labelMask  uint64
	allMask    uint64
	labelStart uint32
	labelEnd   uint32
	kwEnd      uint32
}

// charMaskTable maps each lowercased byte to a single bit in a 64-bit bloom mask (zero false negatives).
var charMaskTable = func() [256]uint64 {
	var t [256]uint64
	for c := 'a'; c <= 'z'; c++ {
		t[c] = uint64(1) << (c - 'a')
	}
	for c := '0'; c <= '9'; c++ {
		t[c] = uint64(1) << (26 + c - '0')
	}
	extras := []byte{' ', '-', '_', '/', '.', ':', '@', '#', '+', '=', ',', ';', '(', ')', '[', ']', '{', '}', '!', '?', '&', '*', '$', '%', '^', '~', '\''}
	for i, c := range extras {
		t[c] = uint64(1) << (36 + i)
	}
	for c := 0; c < 128; c++ {
		if t[c] == 0 {
			t[c] = uint64(1) << 62
		}
	}
	for c := 128; c < 256; c++ {
		t[c] = uint64(1) << 63
	}
	return t
}()

func stringCharMask(s string) uint64 {
	var m uint64
	for i := 0; i < len(s); i++ {
		m |= charMaskTable[s[i]]
	}
	return m
}

// writeLowerStringMask writes strings.ToLower(s) into b without intermediate allocations for ASCII inputs and returns its character presence mask.
func writeLowerStringMask(b *strings.Builder, s string) uint64 {
	var mask uint64
	hasUpper := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			low := strings.ToLower(s)
			b.WriteString(low)
			return stringCharMask(low)
		}
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
			mask |= charMaskTable[c+('a'-'A')]
		} else {
			mask |= charMaskTable[c]
		}
	}
	if !hasUpper {
		b.WriteString(s)
		return mask
	}
	var buf [128]byte
	for off := 0; off < len(s); off += len(buf) {
		end := min(off+len(buf), len(s))
		chunk := buf[:end-off]
		for i := range chunk {
			c := s[off+i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			chunk[i] = c
		}
		b.Write(chunk)
	}
	return mask
}

// splitQueryTerms splits a lowercased query into whitespace-separated terms using dst for ASCII inputs without heap allocation.
func splitQueryTerms(s string, dst []string) []string {
	if !isASCII(s) {
		return strings.Fields(s)
	}
	terms := dst[:0]
	i := 0
	n := len(s)
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\v' || s[i] == '\f') {
			i++
		}
		if i >= n {
			break
		}
		start := i
		for i < n && !(s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\v' || s[i] == '\f') {
			i++
		}
		terms = append(terms, s[start:i])
	}
	return terms
}

// paletteFilter caches pre-folded lowercase text for a command item slice and narrows matches incrementally across keystrokes, matching base.FilterCommands semantics identically.
// Returned slices may alias an internal reusable buffer and are valid until the next Filter call on the same paletteFilter.
type paletteFilter struct {
	// items pins the backing array so (&items[0], len(items)) uniquely identifies the slice.
	items            []base.CommandItem
	blob             string
	spans            []paletteItemSpan
	lastTerms        []string
	lastMatched      []int
	lastScores       []int
	lastPrefixLen    int
	lastPrefixScores []int
	scratchIdx       []int
	scratchSc        []int
	scratchPrefixSc  []int
	outBuf           []base.CommandItem
	lastOut          []base.CommandItem
}

func (f *paletteFilter) rebuild(items []base.CommandItem) {
	f.items = items
	f.lastTerms = f.lastTerms[:0]
	f.lastMatched = f.lastMatched[:0]
	f.lastScores = f.lastScores[:0]
	f.lastPrefixLen = 0
	f.lastPrefixScores = f.lastPrefixScores[:0]
	f.lastOut = nil
	n := len(items)
	if cap(f.spans) < n {
		f.spans = make([]paletteItemSpan, n)
	} else {
		f.spans = f.spans[:n]
	}
	total := 0
	for i := range items {
		it := &items[i]
		total += len(it.Label)
		for _, k := range it.Keywords {
			total += 1 + len(k)
		}
	}
	var b strings.Builder
	b.Grow(total)
	for i := range items {
		it := &items[i]
		lStart := uint32(b.Len())
		lMask := writeLowerStringMask(&b, it.Label)
		lEnd := uint32(b.Len())
		allMask := lMask
		for _, k := range it.Keywords {
			b.WriteByte('\n')
			allMask |= writeLowerStringMask(&b, k)
		}
		f.spans[i] = paletteItemSpan{
			labelMask:  lMask,
			allMask:    allMask,
			labelStart: lStart,
			labelEnd:   lEnd,
			kwEnd:      uint32(b.Len()),
		}
	}
	f.blob = b.String()
}

func (f *paletteFilter) scoreTerm(i int, term string, termMask uint64) (int, bool) {
	sp := &f.spans[i]
	if sp.allMask&termMask != termMask {
		return 0, false
	}
	if sp.labelMask&termMask == termMask {
		label := f.blob[sp.labelStart:sp.labelEnd]
		var idx int
		if len(term) == 1 {
			idx = strings.IndexByte(label, term[0])
		} else {
			idx = strings.Index(label, term)
		}
		if idx >= 0 {
			if idx == 0 {
				if len(label) == len(term) {
					return 0, true
				}
				return 1, true
			}
			return 2, true
		}
	}
	if sp.labelEnd < sp.kwEnd {
		kw := f.blob[sp.labelEnd:sp.kwEnd]
		if len(term) == 1 {
			if strings.IndexByte(kw, term[0]) >= 0 {
				return 3, true
			}
		} else if strings.Contains(kw, term) {
			return 3, true
		}
	}
	return 0, false
}

func (f *paletteFilter) score(i int, terms []string, termMasks []uint64, unionMask uint64) (int, bool) {
	sp := &f.spans[i]
	if sp.allMask&unionMask != unionMask {
		return 0, false
	}
	label := f.blob[sp.labelStart:sp.labelEnd]
	keywords := f.blob[sp.labelEnd:sp.kwEnd]
	score := 0
	for k, term := range terms {
		tm := termMasks[k]
		if sp.labelMask&tm == tm {
			var idx int
			if len(term) == 1 {
				idx = strings.IndexByte(label, term[0])
			} else {
				idx = strings.Index(label, term)
			}
			if idx >= 0 {
				if idx == 0 {
					if len(label) != len(term) {
						score++
					}
				} else {
					score += 2
				}
				continue
			}
		}
		if len(keywords) > 0 {
			if len(term) == 1 {
				if strings.IndexByte(keywords, term[0]) >= 0 {
					score += 3
					continue
				}
			} else if strings.Contains(keywords, term) {
				score += 3
				continue
			}
		}
		return 0, false
	}
	return score, true
}

func termsRefinePrevious(terms, prev []string) bool {
	if len(prev) == 0 {
		return false
	}
	// Every previous term must be a substring of some new term for new matches to be a subset of prev matches.
	for _, pt := range prev {
		found := false
		for _, nt := range terms {
			if strings.Contains(nt, pt) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (f *paletteFilter) Filter(items []base.CommandItem, query string) []base.CommandItem {
	if len(items) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return items
	}
	same := len(items) == len(f.items) && &items[0] == &f.items[0]
	if !same {
		f.rebuild(items)
	}
	lowerQ := toLowerFast(trimmed)
	var termsBuf [8]string
	terms := splitQueryTerms(lowerQ, termsBuf[:0])
	if len(terms) == 0 {
		return items
	}

	// Exact normalized query hit (e.g. trailing space "auth " after "auth").
	if len(f.lastTerms) > 0 && slices.Equal(terms, f.lastTerms) {
		return f.lastOut
	}

	matchedIdx := f.scratchIdx[:0]
	matchedSc := f.scratchSc[:0]
	matchedPrefixSc := f.scratchPrefixSc[:0]
	nextPrefixLen := 0

	maxScore := 3 * len(terms)
	var counts [32]int
	useBucket := maxScore < len(counts)

	switch {
	case len(terms) == 1:
		term := terms[0]
		termMask := stringCharMask(term)
		if len(f.lastTerms) == 1 && strings.Contains(term, f.lastTerms[0]) {
			for _, idx := range f.lastMatched {
				if sc, ok := f.scoreTerm(idx, term, termMask); ok {
					matchedIdx = append(matchedIdx, idx)
					matchedSc = append(matchedSc, sc)
					counts[sc]++
				}
			}
		} else {
			for idx := range items {
				if sc, ok := f.scoreTerm(idx, term, termMask); ok {
					matchedIdx = append(matchedIdx, idx)
					matchedSc = append(matchedSc, sc)
					counts[sc]++
				}
			}
		}

	case len(f.lastTerms) == len(terms)-1 && len(f.lastTerms) > 0 && slices.Equal(terms[:len(f.lastTerms)], f.lastTerms):
		// Appended one new term (e.g. "auth" -> "auth f"): reuse cached scores for the prefix terms.
		lastTerm := terms[len(terms)-1]
		lastMask := stringCharMask(lastTerm)
		nextPrefixLen = len(terms) - 1
		for k, idx := range f.lastMatched {
			if sc, ok := f.scoreTerm(idx, lastTerm, lastMask); ok {
				baseSc := f.lastScores[k]
				tot := baseSc + sc
				matchedIdx = append(matchedIdx, idx)
				matchedSc = append(matchedSc, tot)
				matchedPrefixSc = append(matchedPrefixSc, baseSc)
				if useBucket {
					counts[tot]++
				}
			}
		}

	case len(f.lastTerms) == len(terms) && f.lastPrefixLen == len(terms)-1 &&
		slices.Equal(terms[:f.lastPrefixLen], f.lastTerms[:f.lastPrefixLen]) &&
		strings.Contains(terms[len(terms)-1], f.lastTerms[len(f.lastTerms)-1]):
		// Extending the final term (e.g. "auth f" -> "auth fi" -> "auth fix"): reuse prefix scores.
		lastTerm := terms[len(terms)-1]
		lastMask := stringCharMask(lastTerm)
		nextPrefixLen = f.lastPrefixLen
		for k, idx := range f.lastMatched {
			if sc, ok := f.scoreTerm(idx, lastTerm, lastMask); ok {
				baseSc := f.lastPrefixScores[k]
				tot := baseSc + sc
				matchedIdx = append(matchedIdx, idx)
				matchedSc = append(matchedSc, tot)
				matchedPrefixSc = append(matchedPrefixSc, baseSc)
				if useBucket {
					counts[tot]++
				}
			}
		}

	case termsRefinePrevious(terms, f.lastTerms):
		var tmBuf [8]uint64
		termMasks := tmBuf[:0]
		var unionMask uint64
		for _, t := range terms {
			m := stringCharMask(t)
			termMasks = append(termMasks, m)
			unionMask |= m
		}
		for _, idx := range f.lastMatched {
			if sc, ok := f.score(idx, terms, termMasks, unionMask); ok {
				matchedIdx = append(matchedIdx, idx)
				matchedSc = append(matchedSc, sc)
				if useBucket {
					counts[sc]++
				}
			}
		}

	default:
		var tmBuf [8]uint64
		termMasks := tmBuf[:0]
		var unionMask uint64
		for _, t := range terms {
			m := stringCharMask(t)
			termMasks = append(termMasks, m)
			unionMask |= m
		}
		for idx := range items {
			if sc, ok := f.score(idx, terms, termMasks, unionMask); ok {
				matchedIdx = append(matchedIdx, idx)
				matchedSc = append(matchedSc, sc)
				if useBucket {
					counts[sc]++
				}
			}
		}
	}

	// Swap scratch buffers with cached state to keep zero allocations across keystrokes.
	f.scratchIdx = f.lastMatched
	f.lastMatched = matchedIdx
	f.scratchSc = f.lastScores
	f.lastScores = matchedSc
	f.scratchPrefixSc = f.lastPrefixScores
	f.lastPrefixScores = matchedPrefixSc
	f.lastPrefixLen = nextPrefixLen
	f.lastTerms = append(f.lastTerms[:0], terms...)

	n := len(matchedIdx)
	if n == 0 {
		if len(f.outBuf) > 0 {
			clear(f.outBuf)
			f.outBuf = f.outBuf[:0]
		}
		f.lastOut = nil
		return nil
	}

	if cap(f.outBuf) < n {
		f.outBuf = make([]base.CommandItem, n)
	} else {
		if len(f.outBuf) > n {
			clear(f.outBuf[n:])
		}
		f.outBuf = f.outBuf[:n]
	}
	out := f.outBuf

	if useBucket {
		var offsets [32]int
		pos := 0
		for sc := 0; sc <= maxScore; sc++ {
			offsets[sc] = pos
			pos += counts[sc]
		}
		for i, idx := range matchedIdx {
			sc := matchedSc[i]
			out[offsets[sc]] = items[idx]
			offsets[sc]++
		}
		f.lastOut = out
		return out
	}

	type scored struct{ item, score int }
	found := make([]scored, n)
	for i, idx := range matchedIdx {
		found[i] = scored{item: idx, score: matchedSc[i]}
	}
	slices.SortFunc(found, func(a, b scored) int {
		return cmp.Or(cmp.Compare(a.score, b.score), cmp.Compare(a.item, b.item))
	})
	for i, m := range found {
		out[i] = items[m.item]
	}
	f.lastOut = out
	return out
}

// paletteDigitKeys is how many Needs you rows the digit keys open: 1 to 6.
const paletteDigitKeys = 6

// digitTarget is the workspace digit n opens from the command center: the n-th of needs, while the query is empty, where a digit is otherwise typed as text; "" for none.
func digitTarget(query string, needs []string, n int) string {
	if query != "" || n < 1 || n > min(len(needs), paletteDigitKeys) {
		return ""
	}
	return needs[n-1]
}
