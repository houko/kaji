//go:build !js

package files

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	contentReadBufDefaultCap = 32 * 1024
	contentReadBufMaxPoolCap = 256 * 1024
)

var contentReadBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, contentReadBufDefaultCap)
		return &b
	},
}

func getContentReadBuf() *[]byte {
	return contentReadBufPool.Get().(*[]byte)
}

func putContentReadBuf(bp *[]byte, buf []byte) {
	if cap(buf) <= contentReadBufMaxPoolCap {
		*bp = buf[:cap(buf)]
		contentReadBufPool.Put(bp)
	} else {
		// Return original poolable buffer if it wasn't oversized; otherwise let oversized buffer be GC'd.
		if cap(*bp) <= contentReadBufMaxPoolCap {
			contentReadBufPool.Put(bp)
		}
	}
}

const (
	contentSearchDefaultLimit = 500
	contentSearchMaxLimit     = 2000
	// contentSearchMaxFileSize skips generated bundles, lockfiles and data dumps, which are large and rarely what a search is after.
	contentSearchMaxFileSize = 2 << 20
	// contentSearchSniffBytes is how much of a file is checked for a NUL byte, the mark of a binary file (as Git decides).
	contentSearchSniffBytes = 8 << 10
	// contentSearchMaxLineRunes is the longest line text a match carries; longer lines are cut to a window around the first match.
	contentSearchMaxLineRunes = 400
	// contentSearchLeadRunes is how much of a cut line shows before its first match.
	contentSearchLeadRunes = 80
	// contentSearchBatchSize groups files for parallel worker-pool scanning while preserving deterministic path order.
	contentSearchBatchSize = 64
)

// lineMatcher abstracts fast literal search vs regexp search with identical semantics.
type lineMatcher struct {
	re            *regexp.Regexp
	literal       bool
	fastLiteral   bool
	caseSensitive bool
	wholeWord     bool
	// hasUnicodeFoldRisk is true when an ASCII case-insensitive query contains 'k'/'s', which Unicode
	// simple case-folding maps to non-ASCII U+212A (K) / U+017F (ſ); non-ASCII files fall back to re.
	hasUnicodeFoldRisk bool
	hasReplacementChar bool
	needle             []byte // exact needle (case-sensitive) or lowercase ASCII needle (case-insensitive)
	anchorIdx          int    // index of rarest byte in needle for SIMD two-cursor scan
	anchorLo           byte
	anchorHi           byte
	anchorIsLetter     bool
}

// asciiByteRank estimates rarity of ASCII bytes in source code (lower = rarer, better SIMD anchor).
func asciiByteRank(b byte) int {
	switch b {
	case ' ', '\t', '\n', 'e', 't', 'a', 'o', 'i', 'n', 's', 'r':
		return 4
	case 'l', 'c', 'u', 'd', 'p', 'm', 'h', '/', '.', '_':
		return 3
	case 'g', 'b', 'f', 'y', 'w', 'k', 'v', '0', '1', '2', '(', ')':
		return 2
	case 'x', 'z', 'q', 'j':
		return 1
	default:
		return 0
	}
}

func newLineMatcher(query string, caseSensitive, wholeWord, isRegex bool) (lineMatcher, string) {
	re, regexErr := contentSearchPattern(query, caseSensitive, wholeWord, isRegex)
	literal := !isRegex || regexErr != ""
	m := lineMatcher{
		re:                 re,
		literal:            literal,
		caseSensitive:      caseSensitive,
		wholeWord:          wholeWord,
		hasReplacementChar: strings.ContainsRune(query, '\uFFFD'),
	}
	if !literal || len(query) == 0 {
		return m, regexErr
	}
	if caseSensitive {
		m.fastLiteral = true
		m.needle = []byte(query)
		return m, regexErr
	}
	// Check pure ASCII for fast case-insensitive scan.
	ascii := true
	lower := make([]byte, len(query))
	bestIdx := 0
	bestRank := 99
	for i := 0; i < len(query); i++ {
		c := query[i]
		if c >= 0x80 {
			ascii = false
			break
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c == 'k' || c == 's' {
			m.hasUnicodeFoldRisk = true
		}
		lower[i] = c
		if rk := asciiByteRank(c); rk < bestRank {
			bestRank = rk
			bestIdx = i
		}
	}
	if ascii {
		m.fastLiteral = true
		m.needle = lower
		m.anchorIdx = bestIdx
		m.anchorLo = lower[bestIdx]
		if m.anchorLo >= 'a' && m.anchorLo <= 'z' {
			m.anchorIsLetter = true
			m.anchorHi = m.anchorLo - ('a' - 'A')
		} else {
			m.anchorHi = m.anchorLo
		}
	}
	return m, regexErr
}

func (m *lineMatcher) canUseFastForData(data []byte) bool {
	if !m.fastLiteral {
		return false
	}
	if m.caseSensitive || !m.hasUnicodeFoldRisk {
		return true
	}
	// Only fall back to RE2 if the data actually contains non-ASCII bytes.
	return isPureASCII(data)
}

func isPureASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func wordBoundaryMatch(data []byte, start, end int) bool {
	beforeWord := start > 0 && isWordByte(data[start-1])
	startWord := isWordByte(data[start])
	if beforeWord == startWord {
		return false
	}
	endWord := isWordByte(data[end-1])
	afterWord := end < len(data) && isWordByte(data[end])
	return endWord != afterWord
}

// indexFast finds the first match >= from in data using SIMD bytes.Index (case-sensitive)
// or bitwise ASCII fold (case-insensitive), enforcing whole-word boundaries when configured.
func (m *lineMatcher) indexFast(data []byte, from int) int {
	n := len(m.needle)
	if n == 0 || from+n > len(data) {
		return -1
	}
	if m.caseSensitive {
		pos := from
		for pos+n <= len(data) {
			idx := bytes.Index(data[pos:], m.needle)
			if idx < 0 {
				return -1
			}
			at := pos + idx
			if !m.wholeWord || wordBoundaryMatch(data, at, at+n) {
				return at
			}
			pos = at + 1
		}
		return -1
	}

	// Case-insensitive ASCII scan using two-cursor SIMD bytes.IndexByte on the rarest byte of needle.
	anchorIdx := m.anchorIdx
	anchorLo := m.anchorLo
	anchorHi := m.anchorHi
	anchorLetter := m.anchorIsLetter
	needle := m.needle

	searchStart := from + anchorIdx
	searchEnd := len(data) - (n - anchorIdx) + 1 // exclusive upper bound for anchor position
	if searchStart >= searchEnd {
		return -1
	}

	if !anchorLetter {
		for searchStart < searchEnd {
			off := bytes.IndexByte(data[searchStart:searchEnd], anchorLo)
			if off < 0 {
				return -1
			}
			anchorPos := searchStart + off
			start := anchorPos - anchorIdx
			if equalFoldASCII(data[start:start+n], needle) {
				if !m.wholeWord || wordBoundaryMatch(data, start, start+n) {
					return start
				}
			}
			searchStart = anchorPos + 1
		}
		return -1
	}

	// Two-cursor SIMD scan: cache next occurrence of anchorLo and anchorHi so a missing case is scanned only once.
	nextLo := bytes.IndexByte(data[searchStart:searchEnd], anchorLo)
	if nextLo >= 0 {
		nextLo += searchStart
	}
	nextHi := bytes.IndexByte(data[searchStart:searchEnd], anchorHi)
	if nextHi >= 0 {
		nextHi += searchStart
	}
	for nextLo >= 0 || nextHi >= 0 {
		var anchorPos int
		if nextLo >= 0 && (nextHi < 0 || nextLo < nextHi) {
			anchorPos = nextLo
			if anchorPos+1 < searchEnd {
				if off := bytes.IndexByte(data[anchorPos+1:searchEnd], anchorLo); off >= 0 {
					nextLo = anchorPos + 1 + off
				} else {
					nextLo = -1
				}
			} else {
				nextLo = -1
			}
		} else {
			anchorPos = nextHi
			if anchorPos+1 < searchEnd {
				if off := bytes.IndexByte(data[anchorPos+1:searchEnd], anchorHi); off >= 0 {
					nextHi = anchorPos + 1 + off
				} else {
					nextHi = -1
				}
			} else {
				nextHi = -1
			}
		}
		start := anchorPos - anchorIdx
		if equalFoldASCII(data[start:start+n], needle) {
			if !m.wholeWord || wordBoundaryMatch(data, start, start+n) {
				return start
			}
		}
	}
	return -1
}

// equalFoldASCII compares raw against an already-lowercased ASCII needle of equal length.
func equalFoldASCII(raw, lowerNeedle []byte) bool {
	for i := 0; i < len(lowerNeedle); i++ {
		c := raw[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerNeedle[i] {
			return false
		}
	}
	return true
}

// matchDataFast checks whether data contains at least one match (whole-file prefilter).
func (m *lineMatcher) matchData(data []byte, useFast bool) bool {
	if !m.literal {
		return true
	}
	if useFast {
		return m.indexFast(data, 0) >= 0
	}
	return m.re.Match(data)
}

// findLineLocs returns up to contentSearchMaxLineRunes non-empty match ranges on line.
func (m *lineMatcher) findLineLocs(line []byte, useFast bool) [][2]int {
	if useFast {
		n := len(m.needle)
		at := m.indexFast(line, 0)
		if at < 0 {
			return nil
		}
		locs := make([][2]int, 0, 4)
		for at >= 0 && len(locs) < contentSearchMaxLineRunes {
			locs = append(locs, [2]int{at, at + n})
			at = m.indexFast(line, at+n)
		}
		return locs
	}
	rawLocs := m.re.FindAllIndex(line, contentSearchMaxLineRunes)
	if len(rawLocs) == 0 {
		return nil
	}
	locs := make([][2]int, 0, len(rawLocs))
	for _, loc := range rawLocs {
		if loc[1] > loc[0] {
			locs = append(locs, [2]int{loc[0], loc[1]})
		}
	}
	return locs
}

// ContentSearch searches the text of every file under root for req.Query, line by line, in path order (T3 Code WorkspaceSearchIndex.searchContents). It walks with the same Git-ignore aware walk as Search, skips binary files, files over 2 MB and Kaji's own database, and stops at req.Limit matching lines with Truncated set. An invalid regular expression is searched as a literal and reported in RegexError.
func (s *Service) ContentSearch(ctx context.Context, root string, req protocol.FileContentSearchRequest) (protocol.FileContentSearchResponse, error) {
	out := protocol.FileContentSearchResponse{Matches: []protocol.FileContentMatch{}}
	if root == "" {
		return out, errors.New("workspace directory is required")
	}
	absRoot, err := resolveSafe(root, ".")
	if err != nil {
		return out, err
	}
	if req.Query == "" {
		return out, nil
	}
	limit := req.Limit
	if limit <= 0 {
		limit = contentSearchDefaultLimit
	}
	limit = min(limit, contentSearchMaxLimit)
	matcher, regexErr := newLineMatcher(req.Query, req.CaseSensitive, req.WholeWord, req.Regex)
	out.RegexError = regexErr

	walk, err := s.cachedWorkspaceEntries(ctx, absRoot)
	if err != nil {
		return out, err
	}
	capped := walk.capped

	// Collect regular files in exact deterministic path order.
	files := make([]string, 0, len(walk.entries))
	for i := range walk.entries {
		e := &walk.entries[i]
		if !e.isDir && e.isRegular {
			files = append(files, e.rel)
		}
	}

	workers := min(max(runtime.GOMAXPROCS(0), 2), 8)

	// Process files in ordered batches so workers scan in parallel while results merge in exact
	// path order and stop immediately once limit is reached.
	type fileResult struct {
		matches   []protocol.FileContentMatch
		truncated bool
	}

	for start := 0; start < len(files); start += contentSearchBatchSize {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		end := min(start+contentSearchBatchSize, len(files))
		batch := files[start:end]
		remaining := limit - len(out.Matches)
		results := make([]fileResult, len(batch))

		numWorkers := min(workers, len(batch))
		if numWorkers <= 1 {
			for i, rel := range batch {
				ms, trunc := searchOneFile(absRoot, rel, &matcher, remaining)
				results[i] = fileResult{matches: ms, truncated: trunc}
			}
		} else {
			jobs := make(chan int, len(batch))
			for i := range batch {
				jobs <- i
			}
			close(jobs)
			var wg sync.WaitGroup
			wg.Add(numWorkers)
			for range numWorkers {
				go func() {
					defer wg.Done()
					for idx := range jobs {
						if ctx.Err() != nil {
							return
						}
						ms, trunc := searchOneFile(absRoot, batch[idx], &matcher, remaining)
						results[idx] = fileResult{matches: ms, truncated: trunc}
					}
				}()
			}
			wg.Wait()
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}

		done := false
		for _, res := range results {
			if len(res.matches) == 0 {
				continue
			}
			if len(out.Matches)+len(res.matches) > limit {
				need := limit - len(out.Matches)
				out.Matches = append(out.Matches, res.matches[:need]...)
				out.Truncated = true
				done = true
				break
			}
			out.Matches = append(out.Matches, res.matches...)
			if res.truncated {
				out.Truncated = true
				done = true
				break
			}
		}
		if done {
			break
		}
	}

	out.Truncated = out.Truncated || capped
	return out, nil
}

func searchOneFile(absRoot, rel string, matcher *lineMatcher, maxMatches int) ([]protocol.FileContentMatch, bool) {
	fullPath := filepath.Join(absRoot, filepath.FromSlash(rel))
	if store.OwnFile(fullPath) {
		return nil, false
	}
	f, err := os.Open(fullPath)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > contentSearchMaxFileSize {
		return nil, false
	}

	bp := getContentReadBuf()
	buf := *bp
	need := int(info.Size()) + 1
	if cap(buf) < need {
		buf = make([]byte, min(need, contentSearchMaxFileSize+1))
	} else {
		buf = buf[:cap(buf)]
	}
	defer putContentReadBuf(bp, buf)

	n := 0
	for {
		if n == len(buf) {
			if n > contentSearchMaxFileSize {
				return nil, false
			}
			nextCap := min(max(len(buf)*2, contentReadBufDefaultCap), contentSearchMaxFileSize+1)
			nb := make([]byte, nextCap)
			copy(nb, buf[:n])
			buf = nb
		}
		nr, rerr := f.Read(buf[n:])
		n += nr
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, false
		}
	}
	if n == 0 || n > contentSearchMaxFileSize {
		return nil, false
	}
	data := buf[:n]
	if bytes.IndexByte(data[:min(len(data), contentSearchSniffBytes)], 0) >= 0 {
		return nil, false
	}
	useFast := matcher.canUseFastForData(data)
	if !matcher.matchData(data, useFast) {
		return nil, false
	}
	var matches []protocol.FileContentMatch
	for lineNo := 1; len(data) > 0; lineNo++ {
		line := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			data = nil
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		m, ok := matchLineWith(matcher, line, useFast)
		if !ok {
			continue
		}
		if len(matches) == maxMatches {
			return matches, true
		}
		m.Path, m.Line = rel, lineNo
		matches = append(matches, m)
	}
	return matches, false
}

// contentSearchPattern compiles the search: the query as a literal unless isRegex, wrapped in word boundaries for wholeWord and case-folded unless caseSensitive. An invalid regular expression falls back to the literal and returns why it failed.
func contentSearchPattern(query string, caseSensitive, wholeWord, isRegex bool) (*regexp.Regexp, string) {
	build := func(expr string) (*regexp.Regexp, error) {
		if wholeWord {
			expr = `\b(?:` + expr + `)\b`
		}
		if !caseSensitive {
			expr = "(?i)" + expr
		}
		return regexp.Compile(expr)
	}
	if isRegex {
		re, err := build(query)
		if err == nil {
			return re, ""
		}
		literal, _ := build(regexp.QuoteMeta(query))
		return literal, err.Error()
	}
	// A quoted literal always compiles.
	re, _ := build(regexp.QuoteMeta(query))
	return re, ""
}

// matchLineWith finds non-empty matches in line and builds the trimmed match payload.
// Invalid UTF-8 is replaced before computing ranges so byte offsets remain valid in JSON.
func matchLineWith(matcher *lineMatcher, line []byte, useFast bool) (protocol.FileContentMatch, bool) {
	if useFast && !matcher.hasReplacementChar {
		// Fast check before validating UTF-8: a literal without U+FFFD cannot start matching after replacement.
		if matcher.indexFast(line, 0) < 0 {
			return protocol.FileContentMatch{}, false
		}
	}
	if !utf8.Valid(line) {
		line = bytes.ToValidUTF8(line, []byte("\uFFFD"))
	}
	locs := matcher.findLineLocs(line, useFast)
	if len(locs) == 0 {
		return protocol.FileContentMatch{}, false
	}
	m := protocol.FileContentMatch{Column: utf16Len(line[:locs[0][0]])}
	start, end, prefix, suffix := 0, len(line), "", ""
	if len(line) > contentSearchMaxLineRunes && utf8.RuneCount(line) > contentSearchMaxLineRunes {
		start = backRunes(line, locs[0][0], contentSearchLeadRunes)
		end = forwardRunes(line, start, contentSearchMaxLineRunes)
		if end == len(line) {
			start = backRunes(line, len(line), contentSearchMaxLineRunes)
		}
		if start > 0 {
			prefix = "…"
		}
		if end < len(line) {
			suffix = "…"
		}
	}
	if prefix == "" && suffix == "" {
		m.Text = string(line)
	} else {
		m.Text = prefix + string(line[start:end]) + suffix
	}
	m.Ranges = make([][2]int, 0, len(locs))
	for _, loc := range locs {
		from, to := max(loc[0], start), min(loc[1], end)
		if from >= to {
			continue
		}
		m.Ranges = append(m.Ranges, [2]int{from - start + len(prefix), to - start + len(prefix)})
	}
	return m, true
}

// backRunes returns the byte offset n runes before offset in b, or 0.
func backRunes(b []byte, offset, n int) int {
	for ; n > 0 && offset > 0; n-- {
		_, size := utf8.DecodeLastRune(b[:offset])
		offset -= size
	}
	return offset
}

// forwardRunes returns the byte offset n runes after offset in b, or len(b).
func forwardRunes(b []byte, offset, n int) int {
	for ; n > 0 && offset < len(b); n-- {
		_, size := utf8.DecodeRune(b[offset:])
		offset += size
	}
	return offset
}

// utf16Len counts b's UTF-16 code units, the column unit of editors and language servers.
func utf16Len(b []byte) int {
	n := 0
	for i := 0; i < len(b); {
		if b[i] < utf8.RuneSelf {
			n++
			i++
			continue
		}
		r, size := utf8.DecodeRune(b[i:])
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
		i += size
	}
	return n
}
