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

// Kind is what a changed file is to a reviewer.
type Kind int

// The kinds, in the order a summary of a change lists them.
const (
	KindCode Kind = iota
	KindTests
	KindGenerated
	KindDocuments
)

// KindOf sorts the changed file at p by its path, by the rules Heuristic orders with. generated says that the daemon marked it as generated.
func KindOf(p string, generated bool) Kind {
	dir, base := splitDirBase(p)
	switch tierOfSplit(generated, dir, base) {
	case tierGenerated:
		return KindGenerated
	case tierTest:
		return KindTests
	case tierDocs:
		return KindDocuments
	}
	return KindCode
}

type rankedFile struct {
	path    string
	dir     string
	base    string
	lines   int32
	origIdx int32
}

// Heuristic orders files by tier; within a tier the larger change comes first, then the path. Each test follows the source file it covers when that file changed too.
func Heuristic(files []protocol.CheckoutDiffRankFile) []string {
	n := len(files)
	if n == 0 {
		return []string{}
	}
	const numTiers = tierGenerated + 1
	var tiersBuf [256]uint8
	var tiers []uint8
	if n <= len(tiersBuf) {
		tiers = tiersBuf[:n]
	} else {
		tiers = make([]uint8, n)
	}
	var tierCounts [numTiers]int
	for i, f := range files {
		dir, base := splitDirBase(f.Path)
		t := uint8(tierOfSplit(f.Generated, dir, base))
		tiers[i] = t
		tierCounts[t]++
	}
	var tierStart [numTiers]int
	var tierWrite [numTiers]int
	off := 0
	for t := range numTiers {
		tierStart[t] = off
		tierWrite[t] = off
		off += tierCounts[t]
	}

	ranked := make([]rankedFile, n)
	for i, f := range files {
		t := tiers[i]
		dir, base := splitDirBase(f.Path)
		pos := tierWrite[t]
		tierWrite[t] = pos + 1
		ranked[pos] = rankedFile{
			path:    f.Path,
			dir:     dir,
			base:    base,
			lines:   int32(f.Additions + f.Deletions),
			origIdx: int32(i),
		}
	}
	// Sort each tier bucket independently using total order (lines desc, path asc, origIdx asc).
	cmpBucket := func(a, b rankedFile) int {
		if a.lines != b.lines {
			return cmp.Compare(b.lines, a.lines)
		}
		if a.path != b.path {
			return cmp.Compare(a.path, b.path)
		}
		return cmp.Compare(a.origIdx, b.origIdx)
	}
	for t := range numTiers {
		if tierCounts[t] > 1 {
			s := tierStart[t]
			slices.SortFunc(ranked[s:s+tierCounts[t]], cmpBucket)
		}
	}

	sourceCount := tierCounts[tierEntry] + tierCounts[tierSource] + tierCounts[tierInterface]
	testCount := tierCounts[tierTest]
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
	// A single map byBase + compact int32 linked list eliminates the second 32-byte-key dirBase map.
	links := make([]int32, 4*sourceCount+testCount)
	baseTail := links[:sourceCount]
	sameBaseNext := links[sourceCount : 2*sourceCount]
	head := links[2*sourceCount : 3*sourceCount]
	tail := links[3*sourceCount : 4*sourceCount]
	next := links[4*sourceCount:]

	byBase := make(map[string]int32, sourceCount)
	for i := range sourceCount {
		f := &ranked[i]
		b := f.base
		if b == "" {
			b = path.Base(f.path)
			f.base = b
			f.dir = path.Dir(f.path)
		}
		if first, exists := byBase[b]; !exists {
			byBase[b] = int32(i)
			baseTail[i] = int32(i)
		} else {
			prevTail := baseTail[first]
			sameBaseNext[prevTail] = int32(i + 1)
			baseTail[first] = int32(i)
		}
	}

	paired := make([]bool, testCount)
	testEnd := sourceCount + testCount
	anyPaired := false
	var subjBuf [128]byte
	for i := sourceCount; i < testEnd; i++ {
		f := &ranked[i]
		subj := testSubjectBuf(f.base, &subjBuf)
		first, ok := byBase[subj]
		if !ok {
			continue
		}
		srcIdx := int(first)
		if ranked[srcIdx].dir != f.dir {
			for cur := sameBaseNext[srcIdx]; cur != 0; cur = sameBaseNext[cur-1] {
				cand := int(cur - 1)
				if ranked[cand].dir == f.dir {
					srcIdx = cand
					break
				}
			}
		}
		anyPaired = true
		ti := i - sourceCount
		paired[ti] = true
		if head[srcIdx] == 0 {
			head[srcIdx] = int32(i + 1)
			tail[srcIdx] = int32(i + 1)
		} else {
			next[int(tail[srcIdx])-1-sourceCount] = int32(i + 1)
			tail[srcIdx] = int32(i + 1)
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
	for i := range sourceCount {
		out = append(out, ranked[i].path)
		for cur := head[i]; cur != 0; cur = next[int(cur)-1-sourceCount] {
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
