package protocol

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
	"golang.org/x/text/cases"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Session search query language, shared by the command center, the CLI and the sessions' MCP tools (Amp's thread search filters, Alma's in:/model:/before: fields). Free terms and "quoted phrases" must all appear in one indexed entry, -term excludes entries holding it, and field:value filters narrow the sessions searched; a field repeated with different values matches any of them.

// Kinds of entry a ChatSearchMatch points at.
const (
	SearchKindTitle   = "title"
	SearchKindMessage = "message"
	SearchKindTool    = "tool"
	SearchKindFile    = "file"
)

// Values of the archived: field.
const (
	SearchArchivedFalse = "false"
	SearchArchivedTrue  = "true"
	SearchArchivedAny   = "any"
)

// Values of the status: field; attention matches sessions waiting on the user whatever their run state.
const (
	SearchStatusRunning   = "running"
	SearchStatusIdle      = "idle"
	SearchStatusError     = "error"
	SearchStatusAttention = "attention"
)

// SearchFields lists the fields the query language understands, in the order they are suggested.
var SearchFields = []string{"in", "provider", "model", "status", "workspace", "project", "label", "archived", "pinned", "parent", "file", "pr", "after", "before", "commit"}

var searchFieldSet = map[string]bool{
	"in": true, "provider": true, "model": true, "status": true,
	"workspace": true, "project": true, "label": true, "archived": true,
	"pinned": true, "parent": true, "file": true, "pr": true,
	"after": true, "before": true, "commit": true,
}

// searchFieldValues are the fixed values a field takes; fields that take free values (provider IDs, paths, dates) are absent.
var searchFieldValues = map[string][]string{
	"in":       {"title", "messages", "tools"},
	"status":   {SearchStatusRunning, SearchStatusIdle, SearchStatusError, SearchStatusAttention},
	"archived": {SearchArchivedTrue, SearchArchivedFalse, SearchArchivedAny},
	"pinned":   {"true", "false"},
	"pr":       {"true", "false"},
	"after":    {"today", "yesterday", "24h", "3d", "2w"},
	"before":   {"today", "yesterday", "24h", "3d", "2w"},
}

// SearchFieldValues returns the fixed values field takes, nil for a field with free values.
func SearchFieldValues(field string) []string {
	return searchFieldValues[field]
}

// SearchWarningCode classifies a part of a query the parser could not use as written.
type SearchWarningCode string

const (
	// SearchWarnUnknownField: a field:value with an unknown field, searched as literal text.
	SearchWarnUnknownField SearchWarningCode = "unknown_field"
	// SearchWarnInvalidValue: a known field with a value it does not take, or a negated field; the filter is ignored.
	SearchWarnInvalidValue SearchWarningCode = "invalid_value"
	// SearchWarnCommitUnindexed: commit: is understood but no commit index exists yet, so it filters nothing.
	SearchWarnCommitUnindexed SearchWarningCode = "commit_unindexed"
)

// SearchWarning reports one token of a query the parser could not use as written.
type SearchWarning struct {
	Code  SearchWarningCode `json:"code"`
	Token string            `json:"token"`
}

// String is the English wording the daemon returns to the CLI and MCP tools; the app words warnings in its own language from Code.
func (w SearchWarning) String() string {
	switch w.Code {
	case SearchWarnUnknownField:
		return fmt.Sprintf("unknown field in %q, searched as text", w.Token)
	case SearchWarnCommitUnindexed:
		return "commit: needs commit trailers"
	default:
		return fmt.Sprintf("%q is not a valid filter and is ignored", w.Token)
	}
}

// SearchQuery is a parsed session search query. Terms and Exclude are normalized with NormalizeSearchText; field values are kept as typed.
type SearchQuery struct {
	Terms   []string
	Exclude []string
	// Kinds limits text matches to titles, messages or tool calls (in:); empty searches all of them.
	Kinds      []string
	Providers  []string
	Models     []string
	Statuses   []string
	Workspaces []string
	Projects   []string
	Labels     []string
	Parents    []string
	Files      []string
	Commits    []string
	// Archived is SearchArchivedFalse unless archived: says otherwise.
	Archived string
	// Pinned is nil unless pinned: is given; it filters on the session's workspace being pinned.
	Pinned *bool
	// PR is "", "true", "false" or a change request number.
	PR string
	// After and Before bound when an entry was recorded; zero means unbounded.
	After  time.Time
	Before time.Time
}

// HasText reports whether the query searches text rather than only filtering sessions.
func (q SearchQuery) HasText() bool {
	return len(q.Terms) > 0 || len(q.Exclude) > 0
}

// ParseSearchQuery parses a session search query; now anchors relative dates (today, 3d) in its location. Unknown fields stay as literal terms and every token the parser could not use is reported as a warning.
func ParseSearchQuery(q string, now time.Time) (SearchQuery, []SearchWarning) {
	out := SearchQuery{Archived: SearchArchivedFalse}
	var warns []SearchWarning
	for _, tok := range scanSearchTokens(q) {
		if tok.field == "" {
			out.addTerm(tok.value, tok.neg)
			continue
		}
		field := strings.ToLower(tok.field)
		v := strings.TrimSpace(tok.value)
		if !searchFieldSet[field] {
			// A bare "name:" is still being typed, so it is searched as text without a warning yet.
			if v != "" {
				warns = append(warns, SearchWarning{Code: SearchWarnUnknownField, Token: tok.raw})
			}
			out.addTerm(strings.TrimPrefix(tok.raw, "-"), tok.neg)
			continue
		}
		if v == "" {
			// A field still being typed filters nothing yet.
			continue
		}
		if tok.neg {
			warns = append(warns, SearchWarning{Code: SearchWarnInvalidValue, Token: tok.raw})
			continue
		}
		if !out.applyField(field, v, now) {
			warns = append(warns, SearchWarning{Code: SearchWarnInvalidValue, Token: tok.raw})
		}
		if field == "commit" {
			warns = append(warns, SearchWarning{Code: SearchWarnCommitUnindexed, Token: tok.raw})
		}
	}
	return out, warns
}

func (q *SearchQuery) addTerm(text string, neg bool) {
	t := NormalizeSearchText(text)
	if t == "" {
		return
	}
	if neg {
		q.Exclude = append(q.Exclude, t)
	} else {
		q.Terms = append(q.Terms, t)
	}
}

// applyField records one field filter, reporting false for a value the field does not take.
func (q *SearchQuery) applyField(field, v string, now time.Time) bool {
	lv := strings.ToLower(v)
	switch field {
	case "in":
		var kind string
		switch lv {
		case "title", "titles":
			kind = SearchKindTitle
		case "message", "messages":
			kind = SearchKindMessage
		case "tool", "tools":
			kind = SearchKindTool
		default:
			return false
		}
		q.Kinds = appendUnique(q.Kinds, kind)
	case "provider":
		q.Providers = appendUnique(q.Providers, lv)
	case "model":
		q.Models = appendUnique(q.Models, v)
	case "status":
		if !slices.Contains(searchFieldValues["status"], lv) {
			return false
		}
		q.Statuses = appendUnique(q.Statuses, lv)
	case "workspace":
		q.Workspaces = appendUnique(q.Workspaces, v)
	case "project":
		q.Projects = appendUnique(q.Projects, v)
	case "label":
		q.Labels = appendUnique(q.Labels, v)
	case "archived":
		if !slices.Contains(searchFieldValues["archived"], lv) {
			return false
		}
		q.Archived = lv
	case "pinned":
		b, err := strconv.ParseBool(lv)
		if err != nil {
			return false
		}
		q.Pinned = &b
	case "parent":
		q.Parents = appendUnique(q.Parents, v)
	case "file":
		q.Files = appendUnique(q.Files, v)
	case "pr":
		n := strings.TrimPrefix(lv, "#")
		if lv != "true" && lv != "false" {
			if num, err := strconv.Atoi(n); err != nil || num <= 0 {
				return false
			}
			lv = n
		}
		q.PR = lv
	case "after", "before":
		t, ok := ParseSearchDate(v, now)
		if !ok {
			return false
		}
		if field == "after" {
			q.After = t
		} else {
			q.Before = t
		}
	case "commit":
		q.Commits = appendUnique(q.Commits, v)
	}
	return true
}

func appendUnique(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// ParseSearchDate reads an after:/before: bound: an ISO date or date-time, today, yesterday, or a span back from now in hours, days or weeks (24h, 3d, 2w). Dates without a time start at midnight in now's location.
func ParseSearchDate(v string, now time.Time) (time.Time, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	loc := now.Location()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	switch v {
	case "today":
		return midnight, true
	case "yesterday":
		return midnight.AddDate(0, 0, -1), true
	}
	if len(v) >= 2 {
		if n, err := strconv.Atoi(v[:len(v)-1]); err == nil && n >= 0 {
			switch v[len(v)-1] {
			case 'h':
				return now.Add(-time.Duration(n) * time.Hour), true
			case 'd':
				return now.AddDate(0, 0, -n), true
			case 'w':
				return now.AddDate(0, 0, -7*n), true
			}
		}
	}
	if t, err := time.Parse(time.RFC3339, strings.ToUpper(v)); err == nil {
		return t, true
	}
	for _, layout := range []string{"2006-01-02t15:04:05", "2006-01-02t15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// searchToken is one whitespace-separated unit of a query: a free term, a "quoted phrase" or a field:value, optionally negated with a leading '-'.
type searchToken struct {
	raw   string
	neg   bool
	field string
	value string
}

func scanSearchTokens(q string) []searchToken {
	rs := []rune(q)
	var out []searchToken
	for i := 0; i < len(rs); {
		if unicode.IsSpace(rs[i]) {
			i++
			continue
		}
		start := i
		tok := searchToken{}
		if rs[i] == '-' && i+1 < len(rs) && !unicode.IsSpace(rs[i+1]) && rs[i+1] != '-' {
			tok.neg = true
			i++
		}
		if rs[i] == '"' {
			j := i + 1
			for j < len(rs) && rs[j] != '"' {
				j++
			}
			tok.value = string(rs[i+1 : j])
			if j < len(rs) {
				j++
			}
			i = j
			tok.raw = string(rs[start:i])
			out = append(out, tok)
			continue
		}
		j := i
		for j < len(rs) && !unicode.IsSpace(rs[j]) && rs[j] != ':' {
			j++
		}
		name := string(rs[i:j])
		if j < len(rs) && rs[j] == ':' && isSearchFieldName(name) && !(j+2 < len(rs) && rs[j+1] == '/' && rs[j+2] == '/') {
			tok.field = name
			j++
			if j < len(rs) && rs[j] == '"' {
				k := j + 1
				for k < len(rs) && rs[k] != '"' {
					k++
				}
				tok.value = string(rs[j+1 : k])
				if k < len(rs) {
					k++
				}
				j = k
			} else {
				k := j
				for k < len(rs) && !unicode.IsSpace(rs[k]) {
					k++
				}
				tok.value = string(rs[j:k])
				j = k
			}
		} else {
			for j < len(rs) && !unicode.IsSpace(rs[j]) {
				j++
			}
			tok.value = string(rs[i:j])
		}
		i = j
		tok.raw = string(rs[start:i])
		out = append(out, tok)
	}
	return out
}

// isSearchFieldName reports whether s could name a field: ASCII letters only, so times (10:30), drive letters and most code stay plain text.
func isSearchFieldName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

// isFoldedMark reports the combining marks search ignores (accents), keeping the kana voicing marks that tell distinct Japanese words apart.
func isFoldedMark(r rune) bool {
	return unicode.Is(unicode.Mn, r) && r != 0x3099 && r != 0x309A
}

var searchFolderPool = sync.Pool{
	New: func() any {
		return transform.Chain(norm.NFKD, runes.Remove(runes.Predicate(isFoldedMark)), norm.NFC, cases.Fold())
	},
}

func isASCIISpace(c byte) bool {
	return c == ' ' || (c >= '\t' && c <= '\r')
}

// collapseWhitespace collapses Unicode whitespace runs into single spaces and trims ends in one pass.
func collapseWhitespace(s string) string {
	var b strings.Builder
	inSpace := true
	started := false
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			c := s[i]
			i++
			if isASCIISpace(c) {
				inSpace = true
				continue
			}
			if started && inSpace {
				b.WriteByte(' ')
			}
			if !started {
				b.Grow(len(s) - i + 1)
				started = true
			}
			b.WriteByte(c)
			inSpace = false
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		if unicode.IsSpace(r) {
			inSpace = true
			continue
		}
		if started && inSpace {
			b.WriteByte(' ')
		}
		if !started {
			b.Grow(len(s) - i + sz)
			started = true
		}
		b.WriteRune(r)
		inSpace = false
	}
	return b.String()
}

// NormalizeSearchText is the form both the search index and queries are compared in: compatibility-decomposed, accents removed, Unicode case-folded and with whitespace runs collapsed to one space, so "Café" and "cafe" match.
func NormalizeSearchText(s string) string {
	if s == "" {
		return ""
	}
	// Fast path for pure ASCII: NFKD/NFC/combining-mark removal are no-ops, so
	// normalization is purely ASCII lowercasing and whitespace collapsing.
	ascii := true
	needsChange := false
	prevSpace := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			ascii = false
			break
		}
		if isASCIISpace(c) {
			if prevSpace || c != ' ' {
				needsChange = true
			}
			prevSpace = true
		} else {
			if c >= 'A' && c <= 'Z' {
				needsChange = true
			}
			prevSpace = false
		}
	}
	if ascii {
		if prevSpace {
			needsChange = true
		}
		if !needsChange {
			return s
		}
		var b strings.Builder
		b.Grow(len(s))
		inSpace := true
		started := false
		for i := 0; i < len(s); i++ {
			c := s[i]
			if isASCIISpace(c) {
				inSpace = true
				continue
			}
			if started && inSpace {
				b.WriteByte(' ')
			}
			started = true
			inSpace = false
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			b.WriteByte(c)
		}
		return b.String()
	}

	tr := searchFolderPool.Get().(transform.Transformer)
	tr.Reset()
	folded, _, err := transform.String(tr, s)
	searchFolderPool.Put(tr)
	if err != nil {
		folded = strings.ToLower(s)
	}
	return collapseWhitespace(folded)
}

// SearchSnippet cuts about maxRunes of text around the first of terms (normalized) it contains, or from the start when none is found, with whitespace collapsed and ellipses where the text was cut.
func SearchSnippet(text string, terms []string, maxRunes int) string {
	at := -1
	if len(terms) > 0 {
		// Normalize rune by rune, remembering where each normalized byte came from, so a match maps back to the original text.
		var b strings.Builder
		b.Grow(len(text))
		from := make([]int, 0, len(text))
		var tr transform.Transformer
		var runeBuf [utf8.UTFMax]byte
		space := true
		for off, r := range text {
			if r < utf8.RuneSelf {
				c := byte(r)
				if isASCIISpace(c) {
					if space {
						continue
					}
					space = true
					b.WriteByte(' ')
					from = append(from, off)
					continue
				}
				space = false
				if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
				}
				b.WriteByte(c)
				from = append(from, off)
				continue
			}
			if unicode.IsSpace(r) {
				if space {
					continue
				}
				space = true
				b.WriteByte(' ')
				from = append(from, off)
				continue
			}
			if tr == nil {
				tr = searchFolderPool.Get().(transform.Transformer)
			}
			tr.Reset()
			n := utf8.EncodeRune(runeBuf[:], r)
			p, _, err := transform.String(tr, string(runeBuf[:n]))
			if err != nil || p == "" {
				continue
			}
			space = false
			b.WriteString(p)
			for range len(p) {
				from = append(from, off)
			}
		}
		if tr != nil {
			searchFolderPool.Put(tr)
		}
		normalized := b.String()
		for _, t := range terms {
			if i := strings.Index(normalized, t); i >= 0 && (at < 0 || from[i] < at) {
				at = from[i]
			}
		}
	}

	// Slice [start, end] in rune coordinates without allocating []rune(text).
	startRune := 0
	if at > 0 {
		startRune = utf8.RuneCountInString(text[:at]) - maxRunes/3
		if startRune < 0 {
			startRune = 0
		}
	}
	byteStart := 0
	runeIdx := 0
	for byteStart < len(text) && runeIdx < startRune {
		if text[byteStart] < utf8.RuneSelf {
			byteStart++
		} else {
			_, sz := utf8.DecodeRuneInString(text[byteStart:])
			byteStart += sz
		}
		runeIdx++
	}
	byteEnd := byteStart
	endRune := startRune + maxRunes
	for byteEnd < len(text) && runeIdx < endRune {
		if text[byteEnd] < utf8.RuneSelf {
			byteEnd++
		} else {
			_, sz := utf8.DecodeRuneInString(text[byteEnd:])
			byteEnd += sz
		}
		runeIdx++
	}
	snippet := collapseWhitespace(text[byteStart:byteEnd])
	if startRune > 0 {
		snippet = "…" + snippet
	}
	if byteEnd < len(text) {
		snippet += "…"
	}
	return snippet
}

// MatchSearchPath reports whether a recorded file path matches a file: pattern: the same path, a directory holding it, or a doublestar glob (src/**/*.go). A pattern without a slash also matches the file's base name, so file:manager.go finds pkg/agent/manager.go.
func MatchSearchPath(pattern, p string) bool {
	pattern = CleanSearchPath(pattern)
	p = CleanSearchPath(p)
	if pattern == "" || p == "" {
		return false
	}
	if pattern == p || strings.HasPrefix(p, strings.TrimSuffix(pattern, "/")+"/") {
		return true
	}
	if ok, err := doublestar.Match(pattern, p); err == nil && ok {
		return true
	}
	if !strings.Contains(pattern, "/") {
		base := path.Base(p)
		if pattern == base {
			return true
		}
		if ok, err := doublestar.Match(pattern, base); err == nil && ok {
			return true
		}
	}
	return false
}

// SearchPathPrefix is the literal directory part of a file: pattern before any glob character, which a store can use to narrow candidates; "" when the pattern may match anywhere.
func SearchPathPrefix(pattern string) string {
	pattern = CleanSearchPath(pattern)
	if !strings.Contains(pattern, "/") {
		return ""
	}
	if i := strings.IndexAny(pattern, "*?[{\\"); i >= 0 {
		pattern = pattern[:i]
	}
	if i := strings.LastIndex(pattern, "/"); i >= 0 {
		return pattern[:i+1]
	}
	return ""
}

// CleanSearchPath puts a file path in the slash-separated form the files index stores, without a leading "./".
func CleanSearchPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" {
		return ""
	}
	trailing := strings.HasSuffix(p, "/") && len(p) > 1
	p = path.Clean(p)
	if p == "." {
		return ""
	}
	if trailing {
		p += "/"
	}
	return p
}
