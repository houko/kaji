// Package diffrank orders a diff's changed files by how much they explain the change: entry points and the largest hand-written changes first, then interface and schema files, tests beside the sources they cover, docs, and generated files last.
package diffrank

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Reading tiers, most explanatory first.
const (
	tierEntry = iota
	tierSource
	tierInterface
	tierTest
	tierDocs
	tierGenerated
)

// asciiLower returns c lowercased if it is an ASCII uppercase letter.
func asciiLower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// equalFoldASCII reports whether s equals lower (which must be all lowercase ASCII).
func equalFoldASCII(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if asciiLower(s[i]) != lower[i] {
			return false
		}
	}
	return true
}

// hasSuffixFoldASCII reports whether s ends with lower (all lowercase ASCII).
func hasSuffixFoldASCII(s, lower string) bool {
	if len(s) < len(lower) {
		return false
	}
	return equalFoldASCII(s[len(s)-len(lower):], lower)
}

// hasPrefixFoldASCII reports whether s starts with lower (all lowercase ASCII).
func hasPrefixFoldASCII(s, lower string) bool {
	if len(s) < len(lower) {
		return false
	}
	return equalFoldASCII(s[:len(lower)], lower)
}

// containsFoldASCII reports whether s contains lower (all lowercase ASCII).
func containsFoldASCII(s, lower string) bool {
	n := len(lower)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := lower[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		if asciiLower(s[i]) == first && equalFoldASCII(s[i:i+n], lower) {
			return true
		}
	}
	return false
}

// splitDirBase splits p into its directory portion (without trailing slash, "" if none) and base name,
// handling both '/' and '\\' separators without allocating.
func splitDirBase(p string) (dir, base string) {
	end := len(p)
	for end > 0 && (p[end-1] == '/' || p[end-1] == '\\') {
		end--
	}
	if end == 0 {
		return "", ""
	}
	for i := end - 1; i >= 0; i-- {
		if p[i] == '/' || p[i] == '\\' {
			return p[:i], p[i+1 : end]
		}
	}
	return "", p[:end]
}

// pathExt returns the extension of base (including leading '.'), or "".
func pathExt(base string) string {
	for i := len(base) - 1; i >= 0; i-- {
		if base[i] == '.' {
			return base[i:]
		}
	}
	return ""
}

// dirHasTestSegment reports whether any segment in dir is "test", "tests", or "__tests__" (case-insensitive).
func dirHasTestSegment(dir string) bool {
	for start := 0; start < len(dir); {
		end := start
		for end < len(dir) && dir[end] != '/' && dir[end] != '\\' {
			end++
		}
		seg := dir[start:end]
		if equalFoldASCII(seg, "test") || equalFoldASCII(seg, "tests") || equalFoldASCII(seg, "__tests__") {
			return true
		}
		start = end + 1
	}
	return false
}

// dirHasSegment2 reports whether any segment in dir equals a or b (case-insensitive).
func dirHasSegment2(dir, a, b string) bool {
	for start := 0; start < len(dir); {
		end := start
		for end < len(dir) && dir[end] != '/' && dir[end] != '\\' {
			end++
		}
		seg := dir[start:end]
		if equalFoldASCII(seg, a) || equalFoldASCII(seg, b) {
			return true
		}
		start = end + 1
	}
	return false
}

// dirHasExactSegment reports whether any segment in dir equals target exactly.
func dirHasExactSegment(dir, target string) bool {
	for start := 0; start < len(dir); {
		end := start
		for end < len(dir) && dir[end] != '/' && dir[end] != '\\' {
			end++
		}
		if dir[start:end] == target {
			return true
		}
		start = end + 1
	}
	return false
}

// IsTestPath reports whether a changed file is a test: *_test.go, *.test.* and *.spec.*, and anything under a test, tests or __tests__ folder (t3code useHideTestFiles).
func IsTestPath(p string) bool {
	dir, base := splitDirBase(p)
	if hasSuffixFoldASCII(base, "_test.go") || containsFoldASCII(base, ".test.") || containsFoldASCII(base, ".spec.") {
		return true
	}
	return dirHasTestSegment(dir)
}

const (
	dirFlagTest uint8 = 1 << iota
	dirFlagDoc
	dirFlagInterface
	dirFlagCmd
)

// scanDirFlags inspects all slash-separated segments of dir in a single pass.
func scanDirFlags(dir string) uint8 {
	var flags uint8
	for start := 0; start < len(dir); {
		end := start
		for end < len(dir) && dir[end] != '/' && dir[end] != '\\' {
			end++
		}
		seg := dir[start:end]
		switch len(seg) {
		case 3:
			if seg == "cmd" {
				flags |= dirFlagCmd
			} else if equalFoldASCII(seg, "doc") {
				flags |= dirFlagDoc
			}
		case 4:
			if equalFoldASCII(seg, "test") {
				flags |= dirFlagTest
			} else if equalFoldASCII(seg, "docs") {
				flags |= dirFlagDoc
			}
		case 5:
			if equalFoldASCII(seg, "tests") {
				flags |= dirFlagTest
			} else if equalFoldASCII(seg, "proto") {
				flags |= dirFlagInterface
			}
		case 9:
			if equalFoldASCII(seg, "__tests__") {
				flags |= dirFlagTest
			}
		case 10:
			if equalFoldASCII(seg, "migrations") {
				flags |= dirFlagInterface
			}
		}
		start = end + 1
	}
	return flags
}

// testSubjectBuf writes the source base name for test file base into buf (when it fits)
// and returns a string view for immediate map lookup without allocating.
func testSubjectBuf(base string, buf *[128]byte) string {
	ext := pathExt(base)
	stem := base[:len(base)-len(ext)]
	var s string
	var matched bool
	if trimmed, ok := strings.CutSuffix(stem, ".test"); ok {
		s, matched = trimmed, true
	} else if trimmed, ok := strings.CutSuffix(stem, ".spec"); ok {
		s, matched = trimmed, true
	} else if trimmed, ok := strings.CutSuffix(stem, "_test"); ok {
		s, matched = trimmed, true
	} else if trimmed, ok := strings.CutPrefix(stem, "test_"); ok {
		s, matched = trimmed, true
	}
	if !matched {
		return base
	}
	need := len(s) + len(ext)
	if need <= len(buf) {
		copy(buf[:len(s)], s)
		copy(buf[len(s):need], ext)
		return unsafe.String(&buf[0], need)
	}
	return s + ext
}

func isDocExt(ext string) bool {
	switch len(ext) {
	case 3:
		return equalFoldASCII(ext, ".md")
	case 4:
		return equalFoldASCII(ext, ".mdx") || equalFoldASCII(ext, ".rst") || equalFoldASCII(ext, ".txt")
	case 5:
		return equalFoldASCII(ext, ".adoc")
	}
	return false
}

func isInterfaceExt(ext string) bool {
	switch len(ext) {
	case 4:
		return equalFoldASCII(ext, ".gql") || equalFoldASCII(ext, ".fbs")
	case 5:
		return equalFoldASCII(ext, ".avsc") || equalFoldASCII(ext, ".avdl")
	case 6:
		return equalFoldASCII(ext, ".proto") || equalFoldASCII(ext, ".capnp")
	case 7:
		return equalFoldASCII(ext, ".thrift") || equalFoldASCII(ext, ".smithy")
	case 8:
		return equalFoldASCII(ext, ".graphql")
	}
	return false
}

func isEntryStem(stem string) bool {
	switch len(stem) {
	case 3:
		return equalFoldASCII(stem, "app") || equalFoldASCII(stem, "cli")
	case 4:
		return equalFoldASCII(stem, "main")
	case 5:
		return equalFoldASCII(stem, "index")
	case 6:
		return equalFoldASCII(stem, "server")
	}
	return false
}

func tierOfSplit(generated bool, dir, base string) int {
	if generated {
		return tierGenerated
	}
	if hasSuffixFoldASCII(base, "_test.go") || containsFoldASCII(base, ".test.") || containsFoldASCII(base, ".spec.") {
		return tierTest
	}
	dflags := scanDirFlags(dir)
	if dflags&dirFlagTest != 0 {
		return tierTest
	}
	ext := pathExt(base)
	if isDocExt(ext) || dflags&dirFlagDoc != 0 {
		return tierDocs
	}
	if isInterfaceExt(ext) || hasSuffixFoldASCII(base, ".d.ts") || hasPrefixFoldASCII(base, "openapi") || hasPrefixFoldASCII(base, "swagger") || containsFoldASCII(base, "schema") || dflags&dirFlagInterface != 0 {
		return tierInterface
	}
	stem := base[:len(base)-len(ext)]
	if isEntryStem(stem) || dflags&dirFlagCmd != 0 {
		return tierEntry
	}
	return tierSource
}

type rankedFile struct {
	path  string
	dir   string
	base  string
	lines int
	tier  uint8
}

// Heuristic orders files by tier; within a tier the larger change comes first, then the path. Each test follows the source file it covers when that file changed too.
func Heuristic(files []protocol.CheckoutDiffRankFile) []string {
	n := len(files)
	if n == 0 {
		return []string{}
	}
	ranked := make([]rankedFile, n)
	sourceCount := 0
	testCount := 0
	for i, f := range files {
		dir, base := splitDirBase(f.Path)
		tier := tierOfSplit(f.Generated, dir, base)
		switch tier {
		case tierEntry, tierSource, tierInterface:
			sourceCount++
		case tierTest:
			testCount++
		}
		ranked[i] = rankedFile{
			path:  f.Path,
			dir:   dir,
			base:  base,
			lines: f.Additions + f.Deletions,
			tier:  uint8(tier),
		}
	}
	slices.SortStableFunc(ranked, func(a, b rankedFile) int {
		if a.tier != b.tier {
			return cmp.Compare(a.tier, b.tier)
		}
		if a.lines != b.lines {
			return cmp.Compare(b.lines, a.lines)
		}
		return cmp.Compare(a.path, b.path)
	})

	if testCount == 0 || sourceCount == 0 {
		out := make([]string, n)
		for i := range ranked {
			out[i] = ranked[i].path
		}
		return out
	}

	// Because ranked is bucketed by ascending tier:
	//   [0, sourceCount)                      = tierEntry, tierSource, tierInterface
	//   [sourceCount, sourceCount+testCount)  = tierTest
	//   [sourceCount+testCount, n)            = tierDocs, tierGenerated
	// Pair each test with a changed source of the same name, preferring one in the same folder.
	type dirBaseKey struct {
		dir  string
		base string
	}
	firstByBase := make(map[string]int, sourceCount)
	firstByDirBase := make(map[dirBaseKey]int, sourceCount)
	for i := 0; i < sourceCount; i++ {
		f := &ranked[i]
		b := f.base
		d := f.dir
		if b == "" {
			b = path.Base(f.path)
			d = path.Dir(f.path)
		}
		if _, exists := firstByBase[b]; !exists {
			firstByBase[b] = i
		}
		k := dirBaseKey{dir: d, base: b}
		if _, exists := firstByDirBase[k]; !exists {
			firstByDirBase[k] = i
		}
	}

	// Flat singly-linked lists attach paired tests to their source index without per-source slice allocations.
	// Stored indices are 1-based so 0 means empty.
	links := make([]int, 2*sourceCount+testCount)
	head := links[:sourceCount]
	tail := links[sourceCount : 2*sourceCount]
	next := links[2*sourceCount:]
	paired := make([]bool, testCount)
	testEnd := sourceCount + testCount
	anyPaired := false
	var subjBuf [128]byte
	for i := sourceCount; i < testEnd; i++ {
		f := &ranked[i]
		subj := testSubjectBuf(f.base, &subjBuf)
		srcIdx, ok := firstByDirBase[dirBaseKey{dir: f.dir, base: subj}]
		if !ok {
			srcIdx, ok = firstByBase[subj]
		}
		if !ok {
			continue
		}
		anyPaired = true
		ti := i - sourceCount
		paired[ti] = true
		if head[srcIdx] == 0 {
			head[srcIdx] = i + 1
			tail[srcIdx] = i + 1
		} else {
			next[tail[srcIdx]-1-sourceCount] = i + 1
			tail[srcIdx] = i + 1
		}
	}

	if !anyPaired {
		out := make([]string, n)
		for i := range ranked {
			out[i] = ranked[i].path
		}
		return out
	}

	out := make([]string, 0, n)
	for i := 0; i < sourceCount; i++ {
		out = append(out, ranked[i].path)
		for cur := head[i]; cur != 0; cur = next[cur-1-sourceCount] {
			out = append(out, ranked[cur-1].path)
		}
	}
	for i := sourceCount; i < testEnd; i++ {
		if !paired[i-sourceCount] {
			out = append(out, ranked[i].path)
		}
	}
	for i := testEnd; i < n; i++ {
		out = append(out, ranked[i].path)
	}
	return out
}

// CheckPermutation reports how order fails to list every one of paths exactly once.
func CheckPermutation(order, paths []string) []string {
	want := make(map[string]bool, len(paths))
	for _, p := range paths {
		want[p] = true
	}
	var errs []string
	seen := make(map[string]bool, len(order))
	for _, p := range order {
		switch {
		case !want[p]:
			errs = append(errs, fmt.Sprintf("paths: %q is not one of the changed files", p))
		case seen[p]:
			errs = append(errs, fmt.Sprintf("paths: %q is listed more than once", p))
		}
		seen[p] = true
	}
	for _, p := range paths {
		if !seen[p] {
			errs = append(errs, fmt.Sprintf("paths: %q is missing", p))
		}
	}
	return errs
}
