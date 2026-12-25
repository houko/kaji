// Package diffrank orders a diff's changed files by how much they explain the change: entry points and the largest hand-written changes first, then interface and schema files, tests beside the sources they cover, docs, and generated files last.
package diffrank

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"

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

// testSubjectFromBase is the base name of the source file a test covers: foo.go for foo_test.go, foo.ts for foo.test.ts or foo.spec.ts, foo.py for test_foo.py or foo_test.py, and the test's own name for a test in a tests folder.
func testSubjectFromBase(base string) string {
	ext := pathExt(base)
	stem := base[:len(base)-len(ext)]
	if s, ok := strings.CutSuffix(stem, ".test"); ok {
		return s + ext
	}
	if s, ok := strings.CutSuffix(stem, ".spec"); ok {
		return s + ext
	}
	if s, ok := strings.CutSuffix(stem, "_test"); ok {
		return s + ext
	}
	if s, ok := strings.CutPrefix(stem, "test_"); ok {
		return s + ext
	}
	return base
}

func isDocSplit(dir, base string) bool {
	ext := pathExt(base)
	if equalFoldASCII(ext, ".md") || equalFoldASCII(ext, ".mdx") || equalFoldASCII(ext, ".rst") || equalFoldASCII(ext, ".adoc") || equalFoldASCII(ext, ".txt") {
		return true
	}
	return dirHasSegment2(dir, "docs", "doc")
}

func isInterfaceSplit(dir, base string) bool {
	ext := pathExt(base)
	if equalFoldASCII(ext, ".proto") || equalFoldASCII(ext, ".graphql") || equalFoldASCII(ext, ".gql") ||
		equalFoldASCII(ext, ".thrift") || equalFoldASCII(ext, ".avsc") || equalFoldASCII(ext, ".avdl") ||
		equalFoldASCII(ext, ".fbs") || equalFoldASCII(ext, ".capnp") || equalFoldASCII(ext, ".smithy") ||
		hasSuffixFoldASCII(base, ".d.ts") {
		return true
	}
	if hasPrefixFoldASCII(base, "openapi") || hasPrefixFoldASCII(base, "swagger") || containsFoldASCII(base, "schema") {
		return true
	}
	return dirHasSegment2(dir, "migrations", "proto")
}

func isEntrySplit(dir, base string) bool {
	ext := pathExt(base)
	stem := base[:len(base)-len(ext)]
	if equalFoldASCII(stem, "main") || equalFoldASCII(stem, "index") || equalFoldASCII(stem, "app") || equalFoldASCII(stem, "server") || equalFoldASCII(stem, "cli") {
		return true
	}
	return dirHasExactSegment(dir, "cmd")
}

func tierOfSplit(generated bool, dir, base string) int {
	switch {
	case generated:
		return tierGenerated
	case hasSuffixFoldASCII(base, "_test.go") || containsFoldASCII(base, ".test.") || containsFoldASCII(base, ".spec.") || dirHasTestSegment(dir):
		return tierTest
	case isDocSplit(dir, base):
		return tierDocs
	case isInterfaceSplit(dir, base):
		return tierInterface
	case isEntrySplit(dir, base):
		return tierEntry
	}
	return tierSource
}

type rankedFile struct {
	path  string
	dir   string
	base  string
	tier  int
	lines int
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
			tier:  tier,
			lines: f.Additions + f.Deletions,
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

	// Because ranked is sorted by ascending tier:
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
		// Normalize base/dir for path.Base / path.Dir parity when paths have leading/trailing slashes.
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
	for i := sourceCount; i < testEnd; i++ {
		f := &ranked[i]
		subj := testSubjectFromBase(f.base)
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
