package state

import (
	"math/bits"
	"strings"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// FoldSearchText uses the shared search normalization for case, accents and whitespace.
func FoldSearchText(text string) string {
	return protocol.NormalizeSearchText(text)
}

// SearchTerms splits a query into folded terms. Every term must match a searchable field.
func SearchTerms(query string) []string {
	query = FoldSearchText(query)
	if query == "" {
		return nil
	}
	return strings.Fields(query)
}

// asciiByteFreqRank ranks ASCII bytes by typical frequency in workspace titles, paths, and text
// (lower rank = rarer = better anchor for strings.IndexByte pre-filtering).
var asciiByteFreqRank = [128]uint8{
	'e': 26, 't': 25, 'a': 24, 'o': 23, 'i': 22, 'n': 21, 's': 20, 'r': 19,
	'l': 18, 'd': 17, 'c': 16, 'u': 15, 'm': 14, 'p': 13, 'h': 12, 'g': 11,
	'b': 10, 'f': 9, 'y': 8, 'w': 7, 'k': 6, 'v': 5, 'x': 4, 'z': 3, 'j': 2, 'q': 1,
	'/': 24, '-': 16, '_': 15, '.': 14, '0': 12, '1': 11, '2': 10,
}

type searchTerm struct {
	text      string
	ascii     bool
	anchorOff int
	anchorLo  byte
	anchorHi  byte
}

func makeSearchTerm(term string) searchTerm {
	if hasNonASCIIByte(term) {
		return searchTerm{text: term, ascii: false}
	}
	bestOff := 0
	bestRank := uint8(255)
	for i := 0; i < len(term); i++ {
		c := term[i]
		r := asciiByteFreqRank[c]
		if r < bestRank {
			bestRank = r
			bestOff = i
			if r == 0 {
				break
			}
		}
	}
	lo := term[bestOff]
	hi := lo
	if lo >= 'a' && lo <= 'z' {
		hi = lo - ('a' - 'A')
	}
	return searchTerm{
		text:      term,
		ascii:     true,
		anchorOff: bestOff,
		anchorLo:  lo,
		anchorHi:  hi,
	}
}

func asciiContainsTerm(field string, t *searchTerm) bool {
	q := t.text
	qlen := len(q)
	if len(field) < qlen {
		return false
	}
	off := t.anchorOff
	aLo, aHi := t.anchorLo, t.anchorHi
	limit := len(field) - qlen
	for i := 0; i <= limit; {
		rem := field[i+off : limit+off+1]
		var idx int
		if aLo == aHi {
			idx = strings.IndexByte(rem, aLo)
		} else {
			iLo := strings.IndexByte(rem, aLo)
			switch {
			case iLo == 0:
				idx = 0
			case iLo > 0:
				if iHi := strings.IndexByte(rem[:iLo], aHi); iHi >= 0 {
					idx = iHi
				} else {
					idx = iLo
				}
			default:
				idx = strings.IndexByte(rem, aHi)
			}
		}
		if idx < 0 {
			return false
		}
		i += idx
		if qlen == 1 {
			return true
		}
		matched := true
		for j := 0; j < qlen; j++ {
			if j == off {
				continue
			}
			c := field[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != q[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
		i++
	}
	return false
}

// SearchMatcher is a pre-parsed query that matches across multiple fields without repeating query normalization or allocating per field on pure-ASCII inputs.
type SearchMatcher struct {
	inline  [8]searchTerm
	nInline int
	extra   []searchTerm
}

func isSearchASCIISpace(c byte) bool {
	return c == ' ' || (c >= '\t' && c <= '\r')
}

// NewSearchMatcher parses and folds query once for repeated matching across many workspaces or rows.
func NewSearchMatcher(query string) SearchMatcher {
	var m SearchMatcher
	m.init(query)
	return m
}

func (m *SearchMatcher) init(query string) {
	if query == "" {
		return
	}
	if !hasNonASCIIByte(query) {
		// Pure ASCII fast path: lowercase A-Z and split on ASCII whitespace directly.
		hasUpper := false
		for i := 0; i < len(query); i++ {
			if query[i] >= 'A' && query[i] <= 'Z' {
				hasUpper = true
				break
			}
		}
		src := query
		if hasUpper {
			buf := make([]byte, len(query))
			for i := 0; i < len(query); i++ {
				c := query[i]
				if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
				}
				buf[i] = c
			}
			src = unsafe.String(unsafe.SliceData(buf), len(buf))
		}
		i := 0
		for i < len(src) {
			for i < len(src) && isSearchASCIISpace(src[i]) {
				i++
			}
			if i >= len(src) {
				break
			}
			start := i
			for i < len(src) && !isSearchASCIISpace(src[i]) {
				i++
			}
			m.addUniqueTerm(src[start:i])
		}
		return
	}
	for _, term := range SearchTerms(query) {
		m.addUniqueTerm(term)
	}
}

func (m *SearchMatcher) addUniqueTerm(term string) {
	if term == "" {
		return
	}
	if m.extra == nil {
		for i := 0; i < m.nInline; i++ {
			if m.inline[i].text == term {
				return
			}
		}
		if m.nInline < len(m.inline) {
			m.inline[m.nInline] = makeSearchTerm(term)
			m.nInline++
			return
		}
		m.extra = make([]searchTerm, m.nInline, m.nInline+4)
		copy(m.extra, m.inline[:m.nInline])
	} else {
		for i := range m.extra {
			if m.extra[i].text == term {
				return
			}
		}
	}
	m.extra = append(m.extra, makeSearchTerm(term))
}

// Empty reports whether the matcher has no query terms and therefore matches everything.
func (m *SearchMatcher) Empty() bool {
	return m.nInline == 0 && len(m.extra) == 0
}

func (m *SearchMatcher) terms() []searchTerm {
	if m.extra != nil {
		return m.extra
	}
	return m.inline[:m.nInline]
}

type searchMatchState struct {
	terms     []searchTerm
	remMask   uint64
	remSlice  []bool
	remaining int
}

func (m *SearchMatcher) newState() searchMatchState {
	terms := m.terms()
	n := len(terms)
	if n == 0 {
		return searchMatchState{}
	}
	if n <= 64 {
		var mask uint64
		if n == 64 {
			mask = ^uint64(0)
		} else {
			mask = (uint64(1) << uint(n)) - 1
		}
		return searchMatchState{terms: terms, remMask: mask, remaining: n}
	}
	rem := make([]bool, n)
	for i := range rem {
		rem[i] = true
	}
	return searchMatchState{terms: terms, remSlice: rem, remaining: n}
}

func (st *searchMatchState) done() bool {
	return st.remaining == 0
}

func (st *searchMatchState) feed(field string) bool {
	if st.remaining == 0 || field == "" {
		return st.remaining == 0
	}
	terms := st.terms
	if !hasNonASCIIByte(field) {
		// Pure ASCII field: NormalizeSearchText only lowercases A-Z and collapses whitespace.
		// Since query terms contain no whitespace, a match exists iff the term is pure ASCII
		// and matches field case-insensitively.
		if st.remSlice == nil {
			mask := st.remMask
			for mask != 0 {
				bit := mask & -mask
				idx := bits.TrailingZeros64(mask)
				mask ^= bit
				t := &terms[idx]
				if t.ascii && asciiContainsTerm(field, t) {
					st.remMask &^= bit
					st.remaining--
					if st.remaining == 0 {
						return true
					}
				}
			}
			return false
		}
		for idx := range terms {
			if !st.remSlice[idx] {
				continue
			}
			t := &terms[idx]
			if t.ascii && asciiContainsTerm(field, t) {
				st.remSlice[idx] = false
				st.remaining--
				if st.remaining == 0 {
					return true
				}
			}
		}
		return false
	}
	folded := FoldSearchText(field)
	if folded == "" {
		return false
	}
	if st.remSlice == nil {
		mask := st.remMask
		for mask != 0 {
			bit := mask & -mask
			idx := bits.TrailingZeros64(mask)
			mask ^= bit
			if strings.Contains(folded, terms[idx].text) {
				st.remMask &^= bit
				st.remaining--
				if st.remaining == 0 {
					return true
				}
			}
		}
		return false
	}
	for idx := range terms {
		if !st.remSlice[idx] {
			continue
		}
		if strings.Contains(folded, terms[idx].text) {
			st.remSlice[idx] = false
			st.remaining--
			if st.remaining == 0 {
				return true
			}
		}
	}
	return false
}

// Matches reports whether every query term occurs in the folded searchable fields.
func (m *SearchMatcher) Matches(fields ...string) bool {
	if m.Empty() {
		return true
	}
	st := m.newState()
	for _, f := range fields {
		if st.feed(f) {
			return true
		}
	}
	return false
}

// Matches3 is a non-variadic fast path for 3 fields.
func (m *SearchMatcher) Matches3(a, b, c string) bool {
	if m.Empty() {
		return true
	}
	st := m.newState()
	return st.feed(a) || st.feed(b) || st.feed(c)
}

// Matches4 is a non-variadic fast path for 4 fields.
func (m *SearchMatcher) Matches4(a, b, c, d string) bool {
	if m.Empty() {
		return true
	}
	st := m.newState()
	return st.feed(a) || st.feed(b) || st.feed(c) || st.feed(d)
}

// matchesWorkspaceIndexed searches a workspace's fields, project name, and its pre-indexed live sessions.
func (m *SearchMatcher) matchesWorkspaceIndexed(w *protocol.Workspace, projectName string, sessions []protocol.SessionSnapshot, wsSpan map[string]idxSpan, nextIdx []int) bool {
	if m.Empty() {
		return true
	}
	st := m.newState()
	if st.feed(w.Title) || st.feed(w.Branch) || st.feed(w.Cwd) || st.feed(w.Comment) || st.feed(projectName) {
		return true
	}
	sp, ok := wsSpan[w.ID]
	if !ok {
		return false
	}
	for i := sp.head; i >= 0; i = nextIdx[i] {
		a := &sessions[i]
		if a.Archived {
			continue
		}
		if st.feed(a.Title) || st.feed(a.Provider) || st.feed(a.Model) || st.feed(a.ProfileName) || st.feed(a.LastUserText) || st.feed(a.LastAssistantText) {
			return true
		}
	}
	return false
}

// SearchMatches reports whether every query term occurs in the folded searchable fields.
func SearchMatches(query string, fields ...string) bool {
	if query == "" {
		return true
	}
	var m SearchMatcher
	m.init(query)
	return m.Matches(fields...)
}

// WorkspaceSearchMatches searches the workspace identity, project name and its agents, including provider and model labels.
func WorkspaceSearchMatches(query string, workspace protocol.Workspace, projectName string, sessions []protocol.SessionSnapshot, extra ...string) bool {
	if query == "" {
		return true
	}
	var m SearchMatcher
	m.init(query)
	if m.Empty() {
		return true
	}
	st := m.newState()
	if st.feed(workspace.Title) || st.feed(workspace.Branch) || st.feed(workspace.Cwd) || st.feed(workspace.Comment) || st.feed(projectName) {
		return true
	}
	for _, f := range extra {
		if st.feed(f) {
			return true
		}
	}
	for i := range sessions {
		a := &sessions[i]
		if a.WorkspaceID != workspace.ID || a.Archived {
			continue
		}
		if st.feed(a.Title) || st.feed(a.Provider) || st.feed(a.Model) || st.feed(a.ProfileName) || st.feed(a.LastUserText) || st.feed(a.LastAssistantText) {
			return true
		}
	}
	return false
}
