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
	"unsafe"

	"github.com/bmatcuk/doublestar/v4"
	"golang.org/x/text/cases"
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

func isSearchField(field string) bool {
	switch field {
	case "in", "provider", "model", "status", "workspace", "project", "label",
		"archived", "pinned", "parent", "file", "pr", "after", "before", "commit":
		return true
	}
	return false
}

// ParseSearchQuery parses a session search query; now anchors relative dates (today, 3d) in its location. Unknown fields stay as literal terms and every token the parser could not use is reported as a warning.
func ParseSearchQuery(q string, now time.Time) (SearchQuery, []SearchWarning) {
	out := SearchQuery{Archived: SearchArchivedFalse}
	var warns []SearchWarning
	var tokBuf [16]searchToken
	toks := scanSearchTokensInto(q, tokBuf[:0])
	if len(toks) == 0 {
		return out, nil
	}

	// Pre-count per-bucket upper bounds so all slice fields share a single backing []string allocation.
	var (
		nTerms, nExclude, nKinds, nProviders, nModels, nStatuses int
		nWorkspaces, nProjects, nLabels, nParents, nFiles, nCommits int
		fieldNames [16]string
	)
	var extraFields []string
	if len(toks) > len(fieldNames) {
		extraFields = make([]string, len(toks))
	}
	fields := fieldNames[:min(len(toks), len(fieldNames))]
	if extraFields != nil {
		fields = extraFields
	}
	for i := range toks {
		tok := &toks[i]
		if tok.field == "" {
			if tok.neg {
				nExclude++
			} else {
				nTerms++
			}
			continue
		}
		f := lowerASCIIFast(tok.field)
		fields[i] = f
		if !isSearchField(f) {
			if tok.neg {
				nExclude++
			} else {
				nTerms++
			}
			continue
		}
		if tok.neg || strings.TrimSpace(tok.value) == "" {
			continue
		}
		switch f {
		case "in":
			nKinds++
		case "provider":
			nProviders++
		case "model":
			nModels++
		case "status":
			nStatuses++
		case "workspace":
			nWorkspaces++
		case "project":
			nProjects++
		case "label":
			nLabels++
		case "parent":
			nParents++
		case "file":
			nFiles++
		case "commit":
			nCommits++
		}
	}
	total := nTerms + nExclude + nKinds + nProviders + nModels + nStatuses +
		nWorkspaces + nProjects + nLabels + nParents + nFiles + nCommits
	var slab []string
	off := 0
	if total > 0 {
		slab = make([]string, total)
	}
	carve := func(n int) []string {
		if n == 0 {
			return nil
		}
		s := slab[off : off : off+n]
		off += n
		return s
	}
	// Pre-sized slices remain nil when empty (exact parity with append(nil, ...)) unless populated.
	termsBuf := carve(nTerms)
	excludeBuf := carve(nExclude)
	kindsBuf := carve(nKinds)
	providersBuf := carve(nProviders)
	modelsBuf := carve(nModels)
	statusesBuf := carve(nStatuses)
	workspacesBuf := carve(nWorkspaces)
	projectsBuf := carve(nProjects)
	labelsBuf := carve(nLabels)
	parentsBuf := carve(nParents)
	filesBuf := carve(nFiles)
	commitsBuf := carve(nCommits)

	addTermInto := func(text string, neg bool) {
		t := NormalizeSearchText(text)
		if t == "" {
			return
		}
		if neg {
			excludeBuf = append(excludeBuf, t)
		} else {
			termsBuf = append(termsBuf, t)
		}
	}

	for i := range toks {
		tok := &toks[i]
		if tok.field == "" {
			addTermInto(tok.value, tok.neg)
			continue
		}
		field := fields[i]
		v := strings.TrimSpace(tok.value)
		if !isSearchField(field) {
			// A bare "name:" is still being typed, so it is searched as text without a warning yet.
			if v != "" {
				warns = append(warns, SearchWarning{Code: SearchWarnUnknownField, Token: tok.raw})
			}
			addTermInto(strings.TrimPrefix(tok.raw, "-"), tok.neg)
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
		ok := true
		switch field {
		case "in":
			switch lowerASCIIFast(v) {
			case "title", "titles":
				kindsBuf = appendUnique(kindsBuf, SearchKindTitle)
			case "message", "messages":
				kindsBuf = appendUnique(kindsBuf, SearchKindMessage)
			case "tool", "tools":
				kindsBuf = appendUnique(kindsBuf, SearchKindTool)
			default:
				ok = false
			}
		case "provider":
			providersBuf = appendUnique(providersBuf, lowerASCIIFast(v))
		case "model":
			modelsBuf = appendUnique(modelsBuf, v)
		case "status":
			lv := lowerASCIIFast(v)
			switch lv {
			case SearchStatusRunning, SearchStatusIdle, SearchStatusError, SearchStatusAttention:
				statusesBuf = appendUnique(statusesBuf, lv)
			default:
				ok = false
			}
		case "workspace":
			workspacesBuf = appendUnique(workspacesBuf, v)
		case "project":
			projectsBuf = appendUnique(projectsBuf, v)
		case "label":
			labelsBuf = appendUnique(labelsBuf, v)
		case "archived":
			lv := lowerASCIIFast(v)
			switch lv {
			case SearchArchivedTrue, SearchArchivedFalse, SearchArchivedAny:
				out.Archived = lv
			default:
				ok = false
			}
		case "pinned":
			b, err := strconv.ParseBool(lowerASCIIFast(v))
			if err != nil {
				ok = false
			} else {
				out.Pinned = &b
			}
		case "parent":
			parentsBuf = appendUnique(parentsBuf, v)
		case "file":
			filesBuf = appendUnique(filesBuf, v)
		case "pr":
			lv := lowerASCIIFast(v)
			n := strings.TrimPrefix(lv, "#")
			if lv != "true" && lv != "false" {
				if num, err := strconv.Atoi(n); err != nil || num <= 0 {
					ok = false
				} else {
					out.PR = n
				}
			} else {
				out.PR = lv
			}
		case "after", "before":
			t, valid := ParseSearchDate(v, now)
			if !valid {
				ok = false
			} else if field == "after" {
				out.After = t
			} else {
				out.Before = t
			}
		case "commit":
			commitsBuf = appendUnique(commitsBuf, v)
		}
		if !ok {
			warns = append(warns, SearchWarning{Code: SearchWarnInvalidValue, Token: tok.raw})
		}
		if field == "commit" {
			warns = append(warns, SearchWarning{Code: SearchWarnCommitUnindexed, Token: tok.raw})
		}
	}
	if len(termsBuf) > 0 {
		out.Terms = termsBuf
	}
	if len(excludeBuf) > 0 {
		out.Exclude = excludeBuf
	}
	if len(kindsBuf) > 0 {
		out.Kinds = kindsBuf
	}
	if len(providersBuf) > 0 {
		out.Providers = providersBuf
	}
	if len(modelsBuf) > 0 {
		out.Models = modelsBuf
	}
	if len(statusesBuf) > 0 {
		out.Statuses = statusesBuf
	}
	if len(workspacesBuf) > 0 {
		out.Workspaces = workspacesBuf
	}
	if len(projectsBuf) > 0 {
		out.Projects = projectsBuf
	}
	if len(labelsBuf) > 0 {
		out.Labels = labelsBuf
	}
	if len(parentsBuf) > 0 {
		out.Parents = parentsBuf
	}
	if len(filesBuf) > 0 {
		out.Files = filesBuf
	}
	if len(commitsBuf) > 0 {
		out.Commits = commitsBuf
	}
	return out, warns
}

func lowerASCIIFast(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return strings.ToLower(s)
		}
		if c >= 'A' && c <= 'Z' {
			var buf [64]byte
			var dst []byte
			if len(s) <= len(buf) {
				dst = buf[:len(s)]
			} else {
				dst = make([]byte, len(s))
			}
			copy(dst, s[:i])
			for j := i; j < len(s); j++ {
				cj := s[j]
				if cj >= utf8.RuneSelf {
					return strings.ToLower(s)
				}
				if cj >= 'A' && cj <= 'Z' {
					cj += 'a' - 'A'
				}
				dst[j] = cj
			}
			return string(dst)
		}
	}
	return s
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
	lv := lowerASCIIFast(v)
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
	v = lowerASCIIFast(strings.TrimSpace(v))
	switch v {
	case "today":
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()), true
	case "yesterday":
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -1), true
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
	loc := now.Location()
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

func nextSpaceOrLen(s string, i int) (pos int, isSpace bool, sz int) {
	if i >= len(s) {
		return i, false, 0
	}
	c := s[i]
	if c < utf8.RuneSelf {
		return i, isASCIISpace(c), 1
	}
	r, n := utf8.DecodeRuneInString(s[i:])
	return i, unicode.IsSpace(r), n
}

func scanSearchTokens(q string) []searchToken {
	return scanSearchTokensInto(q, nil)
}

func scanSearchTokensInto(q string, out []searchToken) []searchToken {
	n := len(q)
	for i := 0; i < n; {
		if _, sp, sz := nextSpaceOrLen(q, i); sp {
			i += sz
			continue
		}
		start := i
		tok := searchToken{}
		if q[i] == '-' && i+1 < n && q[i+1] != '-' {
			if _, sp, _ := nextSpaceOrLen(q, i+1); !sp {
				tok.neg = true
				i++
			}
		}
		if q[i] == '"' {
			j := i + 1
			if k := strings.IndexByte(q[j:], '"'); k >= 0 {
				tok.value = q[j : j+k]
				j = j + k + 1
			} else {
				tok.value = q[j:]
				j = n
			}
			i = j
			tok.raw = q[start:i]
			out = append(out, tok)
			continue
		}
		j := i
		for j < n {
			c := q[j]
			if c < utf8.RuneSelf {
				if isASCIISpace(c) || c == ':' {
					break
				}
				j++
				continue
			}
			r, sz := utf8.DecodeRuneInString(q[j:])
			if unicode.IsSpace(r) {
				break
			}
			j += sz
		}
		name := q[i:j]
		if j < n && q[j] == ':' && isSearchFieldName(name) && !(j+2 < n && q[j+1] == '/' && q[j+2] == '/') {
			tok.field = name
			j++
			if j < n && q[j] == '"' {
				k := j + 1
				if end := strings.IndexByte(q[k:], '"'); end >= 0 {
					tok.value = q[k : k+end]
					j = k + end + 1
				} else {
					tok.value = q[k:]
					j = n
				}
			} else {
				k := j
				for k < n {
					c := q[k]
					if c < utf8.RuneSelf {
						if isASCIISpace(c) {
							break
						}
						k++
						continue
					}
					r, sz := utf8.DecodeRuneInString(q[k:])
					if unicode.IsSpace(r) {
						break
					}
					k += sz
				}
				tok.value = q[j:k]
				j = k
			}
		} else {
			for j < n {
				c := q[j]
				if c < utf8.RuneSelf {
					if isASCIISpace(c) {
						break
					}
					j++
					continue
				}
				r, sz := utf8.DecodeRuneInString(q[j:])
				if unicode.IsSpace(r) {
					break
				}
				j += sz
			}
			tok.value = q[i:j]
		}
		i = j
		tok.raw = q[start:i]
		out = append(out, tok)
	}
	return out
}

// isSearchFieldName reports whether s could name a field: ASCII letters only, so times (10:30), drive letters and most code stay plain text.
func isSearchFieldName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// isFoldedMark reports the combining marks search ignores (accents), keeping the kana voicing marks that tell distinct Japanese words apart.
func isFoldedMark(r rune) bool {
	return unicode.Is(unicode.Mn, r) && r != 0x3099 && r != 0x309A
}

const maxPooledSearchBytes = 64 * 1024

type searchNormScratch struct {
	iterNFKD norm.Iter
	iterNFC  norm.Iter
	clean    []byte
	nfc      []byte
	folded   []byte
	caser    transform.Transformer
}

var searchNormPool = sync.Pool{
	New: func() any {
		return &searchNormScratch{
			caser: cases.Fold(),
		}
	},
}

func getSearchNormScratch() *searchNormScratch {
	return searchNormPool.Get().(*searchNormScratch)
}

func putSearchNormScratch(sc *searchNormScratch) {
	if cap(sc.clean) > maxPooledSearchBytes {
		sc.clean = nil
	}
	if cap(sc.nfc) > maxPooledSearchBytes {
		sc.nfc = nil
	}
	if cap(sc.folded) > maxPooledSearchBytes {
		sc.folded = nil
	}
	searchNormPool.Put(sc)
}

type snippetScratch struct {
	norm []byte
	from []int32
}

var snippetScratchPool = sync.Pool{
	New: func() any { return &snippetScratch{} },
}

func putSnippetScratch(sc *snippetScratch) {
	if cap(sc.norm) > maxPooledSearchBytes {
		sc.norm = nil
	}
	if cap(sc.from) > maxPooledSearchBytes/2 {
		sc.from = nil
	}
	snippetScratchPool.Put(sc)
}

// foldString runs NFKD -> strip folded combining marks -> NFC -> Unicode case fold
// into sc.folded using pooled buffers and norm.Iter with zero heap allocations on steady-state inputs.
// Pure ASCII bytes not followed by a non-ASCII byte (which could be a combining mark) bypass NFKD/NFC/cases.Fold.
func (sc *searchNormScratch) foldString(s string) []byte {
	out := sc.folded[:0]
	if cap(out) < len(s) {
		out = make([]byte, 0, len(s)+16)
	}
	i := 0
	for i < len(s) {
		// Fast-path ASCII bytes that cannot be base characters for a following combining mark.
		if s[i] < utf8.RuneSelf && (i+1 == len(s) || s[i+1] < utf8.RuneSelf) {
			c := s[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			out = append(out, c)
			i++
			continue
		}
		// Non-ASCII run (possibly starting with 1 ASCII base character before a combining mark).
		start := i
		if s[i] < utf8.RuneSelf {
			i++
		}
		for i < len(s) {
			if s[i] < utf8.RuneSelf {
				// Stop before an ASCII byte that is not followed by a non-ASCII byte.
				if i+1 == len(s) || s[i+1] < utf8.RuneSelf {
					break
				}
				i++
				continue
			}
			_, sz := utf8.DecodeRuneInString(s[i:])
			i += sz
		}
		sc.iterNFKD.InitString(norm.NFKD, s[start:i])
		seg := sc.finishFold(i - start)
		out = append(out, seg...)
	}
	sc.folded = out
	return out
}

func (sc *searchNormScratch) foldBytes(b []byte) []byte {
	sc.iterNFKD.Init(norm.NFKD, b)
	return sc.finishFold(len(b))
}

func (sc *searchNormScratch) finishFold(sizeHint int) []byte {
	clean := sc.clean[:0]
	if cap(clean) < sizeHint {
		clean = make([]byte, 0, sizeHint+16)
	}
	hasNonASCII := false
	for !sc.iterNFKD.Done() {
		seg := sc.iterNFKD.Next()
		for i := 0; i < len(seg); {
			c := seg[i]
			if c < utf8.RuneSelf {
				clean = append(clean, c)
				i++
				continue
			}
			r, sz := utf8.DecodeRune(seg[i:])
			if !isFoldedMark(r) {
				hasNonASCII = true
				clean = append(clean, seg[i:i+sz]...)
			}
			i += sz
		}
	}
	sc.clean = clean
	if !hasNonASCII {
		for i, c := range clean {
			if c >= 'A' && c <= 'Z' {
				clean[i] = c + ('a' - 'A')
			}
		}
		return clean
	}
	nfc := sc.nfc[:0]
	if cap(nfc) < len(clean) {
		nfc = make([]byte, 0, len(clean))
	}
	sc.iterNFC.Init(norm.NFC, clean)
	for !sc.iterNFC.Done() {
		nfc = append(nfc, sc.iterNFC.Next()...)
	}
	sc.nfc = nfc
	return sc.caseFoldIntoScratch(nfc)
}

func (sc *searchNormScratch) caseFoldIntoScratch(src []byte) []byte {
	sc.caser.Reset()
	need := len(src) + len(src)/4 + 16
	if cap(sc.clean) < need {
		sc.clean = make([]byte, need)
	}
	dst := sc.clean[:cap(sc.clean)]
	nDst, nSrc := 0, 0
	for {
		nd, ns, err := sc.caser.Transform(dst[nDst:], src[nSrc:], true)
		nDst += nd
		nSrc += ns
		if err == nil {
			sc.clean = dst[:nDst]
			return sc.clean
		}
		if err != transform.ErrShortDst {
			sc.clean = append(sc.clean[:0], strings.ToLower(string(src))...)
			return sc.clean
		}
		grown := make([]byte, max(len(dst)*2, nDst+len(src)-nSrc+32))
		copy(grown, dst[:nDst])
		dst = grown
	}
}

func isASCIISpace(c byte) bool {
	return c == ' ' || (c >= '\t' && c <= '\r')
}

// writeCollapsedWhitespace writes s with Unicode whitespace runs collapsed to single spaces and ends trimmed.
func writeCollapsedWhitespace(b *strings.Builder, s string) {
	inSpace := true
	started := false
	i := 0
	for i < len(s) {
		c := s[i]
		if c < utf8.RuneSelf {
			if isASCIISpace(c) {
				inSpace = true
				i++
				continue
			}
			runStart := i
			i++
			for i < len(s) && s[i] < utf8.RuneSelf && !isASCIISpace(s[i]) {
				i++
			}
			if started && inSpace {
				b.WriteByte(' ')
			}
			started = true
			b.WriteString(s[runStart:i])
			inSpace = false
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			inSpace = true
			i += sz
			continue
		}
		runStart := i
		i += sz
		for i < len(s) {
			if s[i] < utf8.RuneSelf {
				if isASCIISpace(s[i]) {
					break
				}
				i++
				continue
			}
			nr, nsz := utf8.DecodeRuneInString(s[i:])
			if unicode.IsSpace(nr) {
				break
			}
			i += nsz
		}
		if started && inSpace {
			b.WriteByte(' ')
		}
		started = true
		b.WriteString(s[runStart:i])
		inSpace = false
	}
}

// collapseWhitespace collapses Unicode whitespace runs into single spaces and trims ends in one pass.
func collapseWhitespace(s string) string {
	return collapseWhitespaceOwned(s, false)
}

func collapseWhitespaceOwned(s string, mustCopy bool) string {
	if s == "" {
		return ""
	}
	// Fast path for pure ASCII: return s with zero allocations when already collapsed and trimmed
	// (unless mustCopy is set because s aliases a mutable pooled byte slice), otherwise collapse in a single byte copy.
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
			prevSpace = false
		}
	}
	if ascii {
		if prevSpace {
			needsChange = true
		}
		if !needsChange {
			if mustCopy {
				return string([]byte(s))
			}
			return s
		}
		dst := make([]byte, len(s))
		w := 0
		inSpace := true
		for i := 0; i < len(s); i++ {
			c := s[i]
			if isASCIISpace(c) {
				inSpace = true
				continue
			}
			if w > 0 && inSpace {
				dst[w] = ' '
				w++
			}
			inSpace = false
			dst[w] = c
			w++
		}
		return unsafe.String(unsafe.SliceData(dst), w)
	}
	var b strings.Builder
	b.Grow(len(s))
	writeCollapsedWhitespace(&b, s)
	return b.String()
}

func collapseWhitespaceBytes(s []byte) string {
	if len(s) == 0 {
		return ""
	}
	return collapseWhitespaceOwned(unsafe.String(unsafe.SliceData(s), len(s)), true)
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
		dst := make([]byte, len(s))
		w := 0
		inSpace := true
		for i := 0; i < len(s); i++ {
			c := s[i]
			if isASCIISpace(c) {
				inSpace = true
				continue
			}
			if w > 0 && inSpace {
				dst[w] = ' '
				w++
			}
			inSpace = false
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			dst[w] = c
			w++
		}
		return unsafe.String(unsafe.SliceData(dst), w)
	}

	sc := getSearchNormScratch()
	folded := sc.foldString(s)
	out := collapseWhitespaceBytes(folded)
	putSearchNormScratch(sc)
	return out
}

// SearchSnippet cuts about maxRunes of text around the first of terms (normalized) it contains, or from the start when none is found, with whitespace collapsed and ellipses where the text was cut.
func SearchSnippet(text string, terms []string, maxRunes int) string {
	at := -1
	if len(terms) > 0 && len(text) > 0 {
		// Normalize rune by rune into pooled buffers, remembering where each normalized byte came from, so a match maps back to the original text.
		sn := snippetScratchPool.Get().(*snippetScratch)
		normBuf := sn.norm[:0]
		if cap(normBuf) < len(text) {
			normBuf = make([]byte, 0, len(text))
		}
		from := sn.from[:0]
		if cap(from) < len(text) {
			from = make([]int32, 0, len(text))
		}
		var foldSc *searchNormScratch
		var runeBuf [utf8.UTFMax]byte
		space := true
		for i := 0; i < len(text); {
			c := text[i]
			if c < utf8.RuneSelf {
				off := int32(i)
				i++
				if isASCIISpace(c) {
					if space {
						continue
					}
					space = true
					normBuf = append(normBuf, ' ')
					from = append(from, off)
					continue
				}
				space = false
				if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
				}
				normBuf = append(normBuf, c)
				from = append(from, off)
				continue
			}
			off := int32(i)
			r, sz := utf8.DecodeRuneInString(text[i:])
			i += sz
			if unicode.IsSpace(r) {
				if space {
					continue
				}
				space = true
				normBuf = append(normBuf, ' ')
				from = append(from, off)
				continue
			}
			if foldSc == nil {
				foldSc = getSearchNormScratch()
			}
			n := utf8.EncodeRune(runeBuf[:], r)
			p := foldSc.foldBytes(runeBuf[:n])
			if len(p) == 0 {
				continue
			}
			space = false
			normBuf = append(normBuf, p...)
			for range len(p) {
				from = append(from, off)
			}
		}
		if foldSc != nil {
			putSearchNormScratch(foldSc)
		}
		if len(normBuf) > 0 {
			normalized := unsafe.String(unsafe.SliceData(normBuf), len(normBuf))
			for _, t := range terms {
				if idx := strings.Index(normalized, t); idx >= 0 {
					orig := int(from[idx])
					if at < 0 || orig < at {
						at = orig
					}
				}
			}
		}
		sn.norm = normBuf
		sn.from = from
		putSnippetScratch(sn)
	}

	// Slice [start, end] in rune coordinates without allocating []rune(text) or scanning text[:at] twice.
	byteStart := 0
	if at > 0 {
		back := maxRunes / 3
		pos := at
		for back > 0 && pos > 0 {
			if text[pos-1] < utf8.RuneSelf {
				pos--
			} else {
				_, sz := utf8.DecodeLastRuneInString(text[:pos])
				pos -= sz
			}
			back--
		}
		byteStart = pos
	}
	byteEnd := byteStart
	for rem := maxRunes; byteEnd < len(text) && rem > 0; rem-- {
		if text[byteEnd] < utf8.RuneSelf {
			byteEnd++
		} else {
			_, sz := utf8.DecodeRuneInString(text[byteEnd:])
			byteEnd += sz
		}
	}
	leading := byteStart > 0
	trailing := byteEnd < len(text)
	window := text[byteStart:byteEnd]
	var out strings.Builder
	extra := 0
	if leading {
		extra += len("…")
	}
	if trailing {
		extra += len("…")
	}
	out.Grow(len(window) + extra)
	if leading {
		out.WriteString("…")
	}
	writeCollapsedWhitespace(&out, window)
	if trailing {
		out.WriteString("…")
	}
	return out.String()
}

func hasSearchGlobMeta(pattern string) bool {
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*', '?', '[', '{', '\\':
			return true
		}
	}
	return false
}

// MatchSearchPath reports whether a recorded file path matches a file: pattern: the same path, a directory holding it, or a doublestar glob (src/**/*.go). A pattern without a slash also matches the file's base name, so file:manager.go finds pkg/agent/manager.go.
func MatchSearchPath(pattern, p string) bool {
	pattern = CleanSearchPath(pattern)
	p = CleanSearchPath(p)
	if pattern == "" || p == "" {
		return false
	}
	if pattern == "**" && p[0] != '/' {
		return true
	}
	pref := strings.TrimSuffix(pattern, "/")
	if pattern == p || (len(p) > len(pref) && p[len(pref)] == '/' && strings.HasPrefix(p, pref)) {
		return true
	}
	hasSlash := strings.IndexByte(pattern, '/') >= 0
	if !hasSearchGlobMeta(pattern) {
		if hasSlash {
			return false
		}
		return pattern == path.Base(p)
	}
	if ok, err := doublestar.Match(pattern, p); err == nil && ok {
		return true
	}
	if !hasSlash {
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

// isCleanSearchPathFast reports whether p is already in the exact form CleanSearchPath produces,
// allowing CleanSearchPath to return p with zero allocations.
func isCleanSearchPathFast(p string) bool {
	n := len(p)
	if n == 0 {
		return false
	}
	if p == "/" {
		return true
	}
	if p == "." || p == ".." {
		return false
	}
	for i := 0; i < n; i++ {
		c := p[i]
		if c == '\\' {
			return false
		}
		if c == '/' && i+1 < n && p[i+1] == '/' {
			return false
		}
		if c == '.' && (i == 0 || p[i-1] == '/') {
			if i+1 == n || p[i+1] == '/' {
				return false
			}
			if p[i+1] == '.' && (i+2 == n || p[i+2] == '/') {
				return false
			}
		}
	}
	return true
}

// CleanSearchPath puts a file path in the slash-separated form the files index stores, without a leading "./".
func CleanSearchPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if isCleanSearchPathFast(p) {
		return p
	}
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, "\\", "/")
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
