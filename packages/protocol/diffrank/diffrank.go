// Package diffrank orders a diff's changed files by how much they explain the change: entry points and the largest hand-written changes first, then interface and schema files, tests beside the sources they cover, docs, and generated files last.
package diffrank

import (
	"fmt"
	"path"
	"slices"
	"sort"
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

// entryNames are base names, extension dropped, of files a program or package starts from.
var entryNames = map[string]bool{"main": true, "index": true, "app": true, "server": true, "cli": true}

// interfaceExts are extensions of interface, protocol and schema definitions.
var interfaceExts = map[string]bool{".proto": true, ".graphql": true, ".gql": true, ".thrift": true, ".avsc": true, ".avdl": true, ".fbs": true, ".capnp": true, ".smithy": true}

// docExts are extensions of prose documentation.
var docExts = map[string]bool{".md": true, ".mdx": true, ".rst": true, ".adoc": true, ".txt": true}

// IsTestPath reports whether a changed file is a test: *_test.go, *.test.* and *.spec.*, and anything under a test, tests or __tests__ folder (t3code useHideTestFiles).
func IsTestPath(p string) bool {
	p = strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	base := path.Base(p)
	if strings.HasSuffix(base, "_test.go") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") {
		return true
	}
	for _, seg := range strings.Split(path.Dir(p), "/") {
		switch seg {
		case "test", "tests", "__tests__":
			return true
		}
	}
	return false
}

// testSubject is the base name of the source file a test covers: foo.go for foo_test.go, foo.ts for foo.test.ts or foo.spec.ts, foo.py for test_foo.py or foo_test.py, and the test's own name for a test in a tests folder.
func testSubject(p string) string {
	base := path.Base(strings.ReplaceAll(p, "\\", "/"))
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for _, marker := range []string{".test", ".spec", "_test"} {
		if s, ok := strings.CutSuffix(stem, marker); ok {
			return s + ext
		}
	}
	if s, ok := strings.CutPrefix(stem, "test_"); ok {
		return s + ext
	}
	return base
}

func isDoc(p string) bool {
	lower := strings.ToLower(p)
	if docExts[path.Ext(lower)] {
		return true
	}
	for _, seg := range strings.Split(path.Dir(lower), "/") {
		if seg == "docs" || seg == "doc" {
			return true
		}
	}
	return false
}

func isInterface(p string) bool {
	lower := strings.ToLower(p)
	base := path.Base(lower)
	if interfaceExts[path.Ext(base)] || strings.HasSuffix(base, ".d.ts") {
		return true
	}
	if strings.HasPrefix(base, "openapi") || strings.HasPrefix(base, "swagger") || strings.Contains(base, "schema") {
		return true
	}
	for _, seg := range strings.Split(path.Dir(lower), "/") {
		if seg == "migrations" || seg == "proto" {
			return true
		}
	}
	return false
}

func isEntry(p string) bool {
	p = strings.ReplaceAll(p, "\\", "/")
	base := path.Base(p)
	if entryNames[strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))] {
		return true
	}
	return slices.Contains(strings.Split(path.Dir(p), "/"), "cmd")
}

func tierOf(f protocol.CheckoutDiffRankFile) int {
	switch {
	case f.Generated:
		return tierGenerated
	case IsTestPath(f.Path):
		return tierTest
	case isDoc(f.Path):
		return tierDocs
	case isInterface(f.Path):
		return tierInterface
	case isEntry(f.Path):
		return tierEntry
	}
	return tierSource
}

// Heuristic orders files by tier; within a tier the larger change comes first, then the path. Each test follows the source file it covers when that file changed too.
func Heuristic(files []protocol.CheckoutDiffRankFile) []string {
	sorted := slices.Clone(files)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if ta, tb := tierOf(a), tierOf(b); ta != tb {
			return ta < tb
		}
		if la, lb := a.Additions+a.Deletions, b.Additions+b.Deletions; la != lb {
			return la > lb
		}
		return a.Path < b.Path
	})

	// Pair each test with a changed source of the same name, preferring one in the same folder.
	sources := map[string][]string{}
	for _, f := range sorted {
		if t := tierOf(f); t == tierEntry || t == tierSource || t == tierInterface {
			base := path.Base(f.Path)
			sources[base] = append(sources[base], f.Path)
		}
	}
	testsOf := map[string][]string{}
	paired := map[string]bool{}
	for _, f := range sorted {
		if tierOf(f) != tierTest {
			continue
		}
		candidates := sources[testSubject(f.Path)]
		if len(candidates) == 0 {
			continue
		}
		src := candidates[0]
		for _, c := range candidates {
			if path.Dir(c) == path.Dir(f.Path) {
				src = c
				break
			}
		}
		testsOf[src] = append(testsOf[src], f.Path)
		paired[f.Path] = true
	}

	out := make([]string, 0, len(sorted))
	for _, f := range sorted {
		if paired[f.Path] {
			continue
		}
		out = append(out, f.Path)
		out = append(out, testsOf[f.Path]...)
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
