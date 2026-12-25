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

// parsePaletteQuery reads query: a leading ">", "@", "#" or "," narrows it to the actions, the sessions, the change requests and issues or the settings; otherwise label:x, host:x and is:archived words narrow it to the workspaces they keep, and the other words match rows.
func parsePaletteQuery(query string) paletteQuery {
	query = strings.TrimSpace(query)
	if query == "" {
		return paletteQuery{}
	}
	if scope, ok := palettePrefixes[query[0]]; ok {
		return paletteQuery{Scope: scope, Text: strings.Join(strings.Fields(query[1:]), " ")}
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

// isASCII reports whether s contains only 7-bit ASCII bytes.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// containsFoldLower reports whether strings.Contains(strings.ToLower(s), lowerNeedle), avoiding allocations for ASCII inputs.
func containsFoldLower(s, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if !isASCII(lowerNeedle) || !isASCII(s) {
		return strings.Contains(strings.ToLower(s), lowerNeedle)
	}
	if len(s) < n {
		return false
	}
	first := lowerNeedle[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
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

// paletteFilter caches pre-folded lowercase text for a command item slice and narrows matches incrementally across keystrokes, matching base.FilterCommands semantics identically.
type paletteFilter struct {
	// items pins the backing array so (&items[0], len(items)) uniquely identifies the slice.
	items       []base.CommandItem
	folded      []string
	labelLens   []int
	lastQuery   string
	lastMatched []int
	scratchIdx  []int
	scratchSc   []int
}

func (f *paletteFilter) rebuild(items []base.CommandItem) {
	f.items = items
	f.lastQuery = ""
	f.lastMatched = nil
	n := len(items)
	if cap(f.folded) < n {
		f.folded = make([]string, n)
		f.labelLens = make([]int, n)
	} else {
		f.folded = f.folded[:n]
		f.labelLens = f.labelLens[:n]
	}
	for i := range items {
		it := &items[i]
		if len(it.Keywords) == 0 {
			low := strings.ToLower(it.Label)
			f.folded[i] = low
			f.labelLens[i] = len(low)
			continue
		}
		total := len(it.Label)
		for _, k := range it.Keywords {
			total += 1 + len(k)
		}
		var b strings.Builder
		b.Grow(total)
		b.WriteString(strings.ToLower(it.Label))
		f.labelLens[i] = b.Len()
		for _, k := range it.Keywords {
			b.WriteByte('\n')
			b.WriteString(strings.ToLower(k))
		}
		f.folded[i] = b.String()
	}
}

func (f *paletteFilter) score(i int, terms []string) (int, bool) {
	text := f.folded[i]
	lLen := f.labelLens[i]
	label, keywords := text[:lLen], text[lLen:]
	score := 0
	for _, term := range terms {
		switch {
		case label == term:
		case strings.HasPrefix(label, term):
			score++
		case strings.Contains(label, term):
			score += 2
		case strings.Contains(keywords, term):
			score += 3
		default:
			return 0, false
		}
	}
	return score, true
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
	lowerQ := strings.ToLower(trimmed)
	var singleTerm [1]string
	var terms []string
	var normQ string
	if !strings.ContainsAny(lowerQ, " \t\n\r\v\f") {
		singleTerm[0] = lowerQ
		terms = singleTerm[:]
		normQ = lowerQ
	} else {
		terms = strings.Fields(lowerQ)
		if len(terms) == 0 {
			return items
		}
		normQ = strings.Join(terms, " ")
	}

	useNarrow := f.lastQuery != "" && strings.Contains(normQ, f.lastQuery)
	var matchedIdx []int
	if useNarrow {
		matchedIdx = f.scratchIdx[:0]
	} else {
		matchedIdx = f.scratchIdx[:0]
	}
	matchedSc := f.scratchSc[:0]

	maxScore := 3 * len(terms)
	var counts [32]int
	useBucket := maxScore < len(counts)

	if useNarrow {
		for _, idx := range f.lastMatched {
			if sc, ok := f.score(idx, terms); ok {
				matchedIdx = append(matchedIdx, idx)
				matchedSc = append(matchedSc, sc)
				if useBucket {
					counts[sc]++
				}
			}
		}
	} else {
		for idx := range items {
			if sc, ok := f.score(idx, terms); ok {
				matchedIdx = append(matchedIdx, idx)
				matchedSc = append(matchedSc, sc)
				if useBucket {
					counts[sc]++
				}
			}
		}
	}

	// Swap scratchIdx and lastMatched so lastMatched keeps the ascending index list without extra allocations.
	f.scratchIdx = f.lastMatched
	f.lastMatched = matchedIdx
	f.scratchSc = matchedSc
	f.lastQuery = normQ

	n := len(matchedIdx)
	if n == 0 {
		return nil
	}
	out := make([]base.CommandItem, n)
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
