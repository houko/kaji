//go:build !js

package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	contentReadBufDefaultCap = 16 * 1024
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
	preRe         *regexp.Regexp // multiline whole-file prefilter for safe regexes (zero false negatives on valid UTF-8)
	preLit        *lineMatcher   // required literal substring extracted from regex AST for SIMD whole-file prefiltering
	literal       bool
	fastLiteral   bool
	caseSensitive bool
	wholeWord     bool
	// hasUnicodeFoldRisk is true when an ASCII case-insensitive query contains 'k'/'s', which Unicode
	// simple case-folding maps to non-ASCII U+212A (K) / U+017F (ſ); non-ASCII files fall back to re.
	hasUnicodeFoldRisk bool
	hasReplacementChar bool
	hasLineBreak       bool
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
		hasLineBreak:       strings.ContainsAny(query, "\r\n"),
	}
	if !literal {
		// Compile a safe multiline whole-file prefilter when the regex cannot suffer false negatives
		// from CRLF stripping or end-of-text/inline-flag interactions.
		if !strings.Contains(query, "$") &&
			!strings.Contains(query, `\A`) &&
			!strings.Contains(query, `\z`) &&
			!strings.Contains(query, `\Z`) &&
			!strings.Contains(query, "(?") {
			expr := query
			if wholeWord {
				expr = `\b(?:` + expr + `)\b`
			}
			if !caseSensitive {
				expr = "(?i)" + expr
			}
			if preRe, err := regexp.Compile("(?m)" + expr); err == nil {
				m.preRe = preRe
			}
		}
		if reqLit, litCaseSensitive := extractRequiredRegexLiteral(query, caseSensitive); len(reqLit) >= 2 {
			lm, _ := newLineMatcher(reqLit, litCaseSensitive, false, false)
			if lm.fastLiteral {
				m.preLit = &lm
			}
		}
		return m, regexErr
	}
	if len(query) == 0 {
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
	i := 0
	n := len(b)
	for i+32 <= n {
		_ = b[i+31]
		w0 := binary.LittleEndian.Uint64(b[i : i+8])
		w1 := binary.LittleEndian.Uint64(b[i+8 : i+16])
		w2 := binary.LittleEndian.Uint64(b[i+16 : i+24])
		w3 := binary.LittleEndian.Uint64(b[i+24 : i+32])
		if (w0|w1|w2|w3)&0x8080808080808080 != 0 {
			return false
		}
		i += 32
	}
	for i+8 <= n {
		if binary.LittleEndian.Uint64(b[i:i+8])&0x8080808080808080 != 0 {
			return false
		}
		i += 8
	}
	for ; i < n; i++ {
		if b[i] >= 0x80 {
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

// findLineLocs appends up to contentSearchMaxLineRunes non-empty match ranges on line into dst.
func (m *lineMatcher) findLineLocs(line []byte, useFast bool, dst [][2]int) [][2]int {
	dst = dst[:0]
	if useFast {
		n := len(m.needle)
		at := m.indexFast(line, 0)
		if at < 0 {
			return nil
		}
		for at >= 0 && len(dst) < contentSearchMaxLineRunes {
			dst = append(dst, [2]int{at, at + n})
			at = m.indexFast(line, at+n)
		}
		return dst
	}
	rawLocs := m.re.FindAllIndex(line, contentSearchMaxLineRunes)
	if len(rawLocs) == 0 {
		return nil
	}
	for _, loc := range rawLocs {
		if loc[1] > loc[0] {
			dst = append(dst, [2]int{loc[0], loc[1]})
		}
	}
	return dst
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
	files := walk.regularFiles
	for _, dir := range s.searchDirs(root) {
		walk, err := s.cachedWorkspaceEntries(ctx, dir)
		if err != nil {
			if ctx.Err() != nil {
				return out, err
			}
			continue
		}
		capped = capped || walk.capped
		// A copy: the walk is shared with other searches.
		files = slices.Clip(files)
		for _, f := range walk.regularFiles {
			files = append(files, cachedRegularFile{rel: filepath.ToSlash(f.absPath), absPath: f.absPath})
		}
	}
	if len(files) == 0 {
		out.Truncated = capped
		return out, nil
	}

	workers := min(max(runtime.GOMAXPROCS(0), 2), 12)

	// Process files in ordered batches so workers scan in parallel while results merge in exact
	// path order and stop immediately once limit is reached.
	type fileResult struct {
		matches   []protocol.FileContentMatch
		truncated bool
	}

	if workers <= 1 || len(files) <= 1 {
		bp := getContentReadBuf()
		buf := *bp
		defer func() { putContentReadBuf(bp, buf) }()
		for i := range files {
			if i&31 == 0 {
				if err := ctx.Err(); err != nil {
					return out, err
				}
			}
			remaining := limit - len(out.Matches)
			var ms []protocol.FileContentMatch
			var trunc bool
			ms, trunc, buf = searchOneFile(files[i], &matcher, remaining, buf)
			if len(ms) == 0 {
				continue
			}
			if len(out.Matches)+len(ms) > limit {
				out.Matches = append(out.Matches, ms[:limit-len(out.Matches)]...)
				out.Truncated = true
				break
			}
			out.Matches = append(out.Matches, ms...)
			if trunc {
				out.Truncated = true
				break
			}
		}
		out.Truncated = out.Truncated || capped
		return out, nil
	}

	// Keep one persistent worker pool across all batches so each worker reuses a single read buffer
	// and claims small chunks to minimize atomic contention.
	const workerClaimChunk = 8
	type batchTask struct {
		batch     []cachedRegularFile
		results   []fileResult
		remaining int
		nextIdx   atomic.Int64
		done      sync.WaitGroup
	}

	numWorkers := min(workers, len(files))
	taskCh := make(chan *batchTask, numWorkers)
	var poolWg sync.WaitGroup
	poolWg.Add(numWorkers)
	for range numWorkers {
		go func() {
			defer poolWg.Done()
			bp := getContentReadBuf()
			buf := *bp
			defer func() { putContentReadBuf(bp, buf) }()
			for task := range taskCh {
				n := int64(len(task.batch))
				for {
					start := int(task.nextIdx.Add(workerClaimChunk) - workerClaimChunk)
					if int64(start) >= n {
						break
					}
					if ctx.Err() != nil {
						break
					}
					end := min(start+workerClaimChunk, int(n))
					for idx := start; idx < end; idx++ {
						var ms []protocol.FileContentMatch
						var trunc bool
						ms, trunc, buf = searchOneFile(task.batch[idx], &matcher, task.remaining, buf)
						task.results[idx] = fileResult{matches: ms, truncated: trunc}
					}
				}
				task.done.Done()
			}
		}()
	}

	batchSize := contentSearchBatchSize
	if limit >= 100 {
		batchSize = max(batchSize, numWorkers*64)
	}
	batchSize = min(batchSize, len(files))
	resultsBuf := make([]fileResult, batchSize)
	var task batchTask
	for start := 0; start < len(files); start += batchSize {
		if err := ctx.Err(); err != nil {
			close(taskCh)
			poolWg.Wait()
			return out, err
		}
		end := min(start+batchSize, len(files))
		batch := files[start:end]
		results := resultsBuf[:len(batch)]
		clear(results)

		task.batch = batch
		task.results = results
		task.remaining = limit - len(out.Matches)
		task.nextIdx.Store(0)
		active := min(numWorkers, len(batch))
		task.done.Add(active)
		for range active {
			taskCh <- &task
		}
		task.done.Wait()

		if err := ctx.Err(); err != nil {
			close(taskCh)
			poolWg.Wait()
			return out, err
		}

		done := false
		for i := range results {
			res := &results[i]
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
	close(taskCh)
	poolWg.Wait()

	out.Truncated = out.Truncated || capped
	return out, nil
}

var nlByte = []byte{'\n'}

func searchOneFile(file cachedRegularFile, matcher *lineMatcher, maxMatches int, buf []byte) ([]protocol.FileContentMatch, bool, []byte) {
	// Before the file is opened, not once it matches: closing it is what drops the locks of the database.
	if store.OwnFile(file.absPath) {
		return nil, false, buf
	}
	data, buf, ok := readRegularFileForSearch(file.absPath, buf, contentSearchMaxFileSize)
	if !ok {
		return nil, false, buf
	}
	if bytes.IndexByte(data[:min(len(data), contentSearchSniffBytes)], 0) >= 0 {
		return nil, false, buf
	}

	useFast := false
	validUTF8 := false
	firstHit := -1
	if matcher.fastLiteral {
		if matcher.caseSensitive || !matcher.hasUnicodeFoldRisk {
			useFast = true
		} else if isPureASCII(data) {
			useFast = true
			validUTF8 = true
		}
	}

	if useFast {
		firstHit = matcher.indexFast(data, 0)
		if firstHit < 0 {
			return nil, false, buf
		}
	} else if matcher.literal {
		if !matcher.re.Match(data) {
			return nil, false, buf
		}
	} else if matcher.preRe != nil || matcher.preLit != nil {
		if matcher.preLit != nil {
			pl := matcher.preLit
			canFast := pl.caseSensitive || !pl.hasUnicodeFoldRisk
			if !canFast {
				if isPureASCII(data) {
					canFast = true
					validUTF8 = true
				}
			}
			if canFast && pl.indexFast(data, 0) < 0 {
				return nil, false, buf
			}
		}
		if matcher.preRe != nil {
			if validUTF8 || isPureASCII(data) || utf8.Valid(data) {
				validUTF8 = true
				if !matcher.preRe.Match(data) {
					return nil, false, buf
				}
			}
		}
	}

	var matches []protocol.FileContentMatch
	var locsStack [4][2]int

	// Fast jump-to-match loop for literal searches without line-break or U+FFFD replacement ambiguity.
	if useFast && !matcher.hasLineBreak && !matcher.hasReplacementChar {
		lineNo := 1
		countedTo := 0
		hit := firstHit
		for hit >= 0 {
			lineStart := 0
			if nl := bytes.LastIndexByte(data[:hit], '\n'); nl >= 0 {
				lineStart = nl + 1
			}
			lineNo += bytes.Count(data[countedTo:lineStart], nlByte)
			countedTo = lineStart

			lineEnd := len(data)
			nextScan := len(data)
			if nl := bytes.IndexByte(data[lineStart:], '\n'); nl >= 0 {
				lineEnd = lineStart + nl
				nextScan = lineEnd + 1
			}
			line := data[lineStart:lineEnd]
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			m, matched := matchLineWith(matcher, line, true, validUTF8, locsStack[:0])
			if matched {
				if len(matches) == maxMatches {
					return matches, true, buf
				}
				m.Path, m.Line = file.rel, lineNo
				matches = append(matches, m)
			}
			if nextScan >= len(data) {
				break
			}
			hit = matcher.indexFast(data, nextScan)
		}
		return matches, false, buf
	}

	rest := data
	for lineNo := 1; len(rest) > 0; lineNo++ {
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i], rest[i+1:]
		} else {
			rest = nil
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		m, matched := matchLineWith(matcher, line, useFast, validUTF8, locsStack[:0])
		if !matched {
			continue
		}
		if len(matches) == maxMatches {
			return matches, true, buf
		}
		m.Path, m.Line = file.rel, lineNo
		matches = append(matches, m)
	}
	return matches, false, buf
}

// extractRequiredRegexLiteral inspects the parsed regex AST and returns the longest pure-ASCII
// literal substring guaranteed to appear in every match (zero false negatives).
func extractRequiredRegexLiteral(query string, caseSensitive bool) (string, bool) {
	flags := syntax.Perl
	if !caseSensitive {
		flags |= syntax.FoldCase
	}
	re, err := syntax.Parse(query, flags)
	if err != nil {
		return "", false
	}
	re = re.Simplify()
	var best string
	var bestCS bool
	consider := func(node *syntax.Regexp) {
		if node.Op != syntax.OpLiteral || len(node.Rune) <= len(best) {
			return
		}
		var b strings.Builder
		b.Grow(len(node.Rune))
		for _, r := range node.Rune {
			if r >= utf8.RuneSelf || r == '\r' || r == '\n' {
				return
			}
			b.WriteByte(byte(r))
		}
		best = b.String()
		bestCS = (node.Flags & syntax.FoldCase) == 0
	}
	var walk func(n *syntax.Regexp)
	walk = func(n *syntax.Regexp) {
		switch n.Op {
		case syntax.OpLiteral:
			consider(n)
		case syntax.OpCapture:
			if len(n.Sub) == 1 {
				walk(n.Sub[0])
			}
		case syntax.OpConcat:
			for _, sub := range n.Sub {
				walk(sub)
			}
		case syntax.OpPlus:
			if len(n.Sub) == 1 {
				walk(n.Sub[0])
			}
		}
	}
	walk(re)
	return best, bestCS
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
func matchLineWith(matcher *lineMatcher, line []byte, useFast, validUTF8 bool, locsBuf [][2]int) (protocol.FileContentMatch, bool) {
	if useFast && !matcher.hasReplacementChar {
		// Fast check before validating UTF-8: a literal without U+FFFD cannot start matching after replacement.
		if matcher.indexFast(line, 0) < 0 {
			return protocol.FileContentMatch{}, false
		}
	}
	if !validUTF8 && !utf8.Valid(line) {
		line = bytes.ToValidUTF8(line, []byte("\uFFFD"))
	}
	locs := matcher.findLineLocs(line, useFast, locsBuf)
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
