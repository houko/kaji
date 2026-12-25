//go:build !js

package files

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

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
)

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
	re, regexErr := contentSearchPattern(req.Query, req.CaseSensitive, req.WholeWord, req.Regex)
	out.RegexError = regexErr
	// A literal cannot span lines, so a file without it anywhere is skipped before splitting it into lines; a regular expression may hold anchors that only match per line.
	literal := !req.Regex || regexErr != ""

	capped, err := walkWorkspace(ctx, absRoot, func(rel string, d os.DirEntry) error {
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > contentSearchMaxFileSize || info.Size() == 0 {
			return nil
		}
		data, err := store.ReadFile(filepath.Join(absRoot, filepath.FromSlash(rel)))
		if err != nil || bytes.IndexByte(data[:min(len(data), contentSearchSniffBytes)], 0) >= 0 || (literal && !re.Match(data)) {
			return nil
		}
		for lineNo := 1; len(data) > 0; lineNo++ {
			line := data
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				line, data = data[:i], data[i+1:]
			} else {
				data = nil
			}
			m, ok := matchLine(re, bytes.TrimSuffix(line, []byte("\r")))
			if !ok {
				continue
			}
			if len(out.Matches) == limit {
				out.Truncated = true
				return filepath.SkipAll
			}
			m.Path, m.Line = rel, lineNo
			out.Matches = append(out.Matches, m)
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	out.Truncated = out.Truncated || capped
	return out, nil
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

// matchLine finds re's non-empty matches in line and returns the line as a match: its text cut to contentSearchMaxLineRunes around the first match, the matches' byte ranges in that text and the first match's UTF-16 column. Invalid UTF-8 is replaced first so the ranges stay valid once the text is JSON.
func matchLine(re *regexp.Regexp, line []byte) (protocol.FileContentMatch, bool) {
	if !utf8.Valid(line) {
		line = bytes.ToValidUTF8(line, []byte("\uFFFD"))
	}
	var locs [][]int
	for _, loc := range re.FindAllIndex(line, contentSearchMaxLineRunes) {
		// Patterns such as "a*" also match nothing between characters; those are not results.
		if loc[1] > loc[0] {
			locs = append(locs, loc)
		}
	}
	if len(locs) == 0 {
		return protocol.FileContentMatch{}, false
	}
	m := protocol.FileContentMatch{Column: utf16Len(line[:locs[0][0]])}
	start, end, prefix, suffix := 0, len(line), "", ""
	if utf8.RuneCount(line) > contentSearchMaxLineRunes {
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
	m.Text = prefix + string(line[start:end]) + suffix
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
	for _, r := range string(b) {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
