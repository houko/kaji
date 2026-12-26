//go:build !js

package git

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// generatedDiffMaxLines is the largest change, in added plus deleted lines, a generated file's diff loads with: above it the file comes without contents until the reader asks for them (DiffOptions.LoadGenerated).
const generatedDiffMaxLines = 200

// generatedHeaderLines is how many leading lines of a file's new content are searched for a generated-code marker.
const generatedHeaderLines = 5

// generatedLockfiles are dependency lockfiles package managers write, matched by base name.
var generatedLockfiles = map[string]bool{
	"go.sum":            true,
	"package-lock.json": true,
	"pnpm-lock.yaml":    true,
	"yarn.lock":         true,
	"Cargo.lock":        true,
	"Gemfile.lock":      true,
	"poetry.lock":       true,
	"uv.lock":           true,
	"composer.lock":     true,
	"Package.resolved":  true,
	"flake.lock":        true,
}

// generatedNamePatterns are base-name globs (path.Match) of files code generators write.
var generatedNamePatterns = []string{"*_gen.go", "*.pb.go", "*_pb2.py", "*.g.dart", "*.generated.*", "zz_generated*", "*.min.js", "*.min.css"}

// generatedDirs are folders whose contents are generated or vendored wherever they appear in a path, with the reason each gives.
var generatedDirs = map[string]string{
	"vendor":       protocol.GeneratedReasonVendored,
	"node_modules": protocol.GeneratedReasonVendored,
	"dist":         protocol.GeneratedReasonPattern,
}

// linguistAttrs is the verdict .gitattributes gives one path: a reason when linguist-generated or linguist-vendored is set, or excluded when either is explicitly unset or false, which keeps the path reviewable whatever its name or header says. A set attribute wins over the other one being unset, as in `vendor/** -linguist-vendored` beside `vendor/**/*.pb.go linguist-generated`.
type linguistAttrs struct {
	reason   string
	excluded bool
}

// generatedAttributes asks git which of paths .gitattributes marks linguist-generated or linguist-vendored, in one `git check-attr --stdin` call. A failure yields no verdicts, leaving the name and header rules.
func generatedAttributes(ctx context.Context, cwd string, paths []string) map[string]linguistAttrs {
	if len(paths) == 0 {
		return nil
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "git", "check-attr", "-z", "--stdin", "linguist-generated", "linguist-vendored")
	cmd.Dir = cwd
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00") + "\x00")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil
	}
	return parseCheckAttrZ(stdout.String())
}

// parseCheckAttrZ parses `git check-attr -z` output, "<path>\0<attribute>\0<value>\0" per attribute, into per-path verdicts. linguist-generated wins over linguist-vendored when both are set.
func parseCheckAttrZ(out string) map[string]linguistAttrs {
	res := map[string]linguistAttrs{}
	for pos := 0; pos < len(out); {
		i1 := strings.IndexByte(out[pos:], 0)
		if i1 < 0 {
			break
		}
		p := out[pos : pos+i1]
		pos += i1 + 1
		i2 := strings.IndexByte(out[pos:], 0)
		if i2 < 0 {
			break
		}
		attr := out[pos : pos+i2]
		pos += i2 + 1
		var value string
		if i3 := strings.IndexByte(out[pos:], 0); i3 >= 0 {
			value = out[pos : pos+i3]
			pos += i3 + 1
		} else {
			value = out[pos:]
			pos = len(out)
		}
		if value == "unspecified" {
			continue
		}
		v := res[p]
		switch value {
		case "unset", "false":
			v.excluded = true
		default:
			switch {
			case attr == "linguist-generated":
				v.reason = protocol.GeneratedReasonAttributes
			case v.reason == "":
				v.reason = protocol.GeneratedReasonVendored
			}
		}
		res[p] = v
	}
	return res
}

func isGeneratedBaseName(base string) bool {
	return strings.HasSuffix(base, "_gen.go") ||
		strings.HasSuffix(base, ".pb.go") ||
		strings.HasSuffix(base, "_pb2.py") ||
		strings.HasSuffix(base, ".g.dart") ||
		strings.HasSuffix(base, ".min.js") ||
		strings.HasSuffix(base, ".min.css") ||
		strings.HasPrefix(base, "zz_generated") ||
		strings.Contains(base, ".generated.")
}

// generatedByPath classifies a path by its name alone: a known lockfile, a generated-file name pattern, or a vendored or build output folder. It returns "" for a path none of them match.
func generatedByPath(p string) string {
	end := len(p)
	for end > 0 && (p[end-1] == '/' || p[end-1] == '\\') {
		end--
	}
	if end == 0 {
		return ""
	}
	lastSep := -1
	for i := end - 1; i >= 0; i-- {
		if p[i] == '/' || p[i] == '\\' {
			lastSep = i
			break
		}
	}
	base := p[lastSep+1 : end]
	if generatedLockfiles[base] {
		return protocol.GeneratedReasonLockfile
	}
	if isGeneratedBaseName(base) {
		return protocol.GeneratedReasonPattern
	}
	// Match path.Dir(p) semantics: when p had trailing slashes, p[:len(p)-1] includes base as a dir segment;
	// otherwise only segments strictly before lastSep are directory segments.
	var dir string
	if end < len(p) {
		dir = p[:end]
	} else if lastSep > 0 {
		dir = p[:lastSep]
	}
	for start := 0; start < len(dir); {
		segEnd := start
		for segEnd < len(dir) && dir[segEnd] != '/' && dir[segEnd] != '\\' {
			segEnd++
		}
		seg := dir[start:segEnd]
		switch len(seg) {
		case 4:
			if seg == "dist" {
				return protocol.GeneratedReasonPattern
			}
		case 6:
			if seg == "vendor" {
				return protocol.GeneratedReasonVendored
			}
		case 12:
			if seg == "node_modules" {
				return protocol.GeneratedReasonVendored
			}
		}
		start = segEnd + 1
	}
	return ""
}

// hasGeneratedHeader reports a generated-code marker in the first lines of content: Go's "Code generated ... DO NOT EDIT." convention, or "@generated" as Facebook's and many other generators write it.
func hasGeneratedHeader(content string) bool {
	for i := 0; i < generatedHeaderLines && content != ""; i++ {
		line, rest, _ := strings.Cut(content, "\n")
		content = rest
		if strings.Contains(line, "@generated") || (strings.Contains(line, "Code generated") && strings.Contains(line, "DO NOT EDIT")) {
			return true
		}
	}
	return false
}

// generatedIndex holds the path verdicts of one diff, computed before its contents load so large generated files can skip them.
type generatedIndex struct {
	attrs map[string]linguistAttrs
	// load keeps the contents of large generated files, for a diff that asked for them.
	load bool
}

type statBoolEntry struct {
	meta fastFileMeta
	val  bool
}

var (
	attrFileCacheMu sync.RWMutex
	attrFileCache   = make(map[string]statBoolEntry, 16)
	cfgAttrCacheMu  sync.RWMutex
	cfgAttrCache    = make(map[string]statBoolEntry, 16)
)

// fileHasActiveAttrLines reports whether path exists and contains at least one non-empty, non-comment line.
func fileHasActiveAttrLines(p string) bool {
	meta := fastStat(p)
	if !meta.exists || meta.size == 0 {
		return false
	}
	if meta.size > 64*1024 {
		return true
	}
	attrFileCacheMu.RLock()
	cached, hit := attrFileCache[p]
	attrFileCacheMu.RUnlock()
	if hit && cached.meta == meta {
		return cached.val
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return true
	}
	hasActive := false
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			b = nil
		}
		line = bytes.TrimSpace(line)
		if len(line) > 0 && line[0] != '#' {
			hasActive = true
			break
		}
	}
	attrFileCacheMu.Lock()
	if len(attrFileCache) >= 128 {
		clear(attrFileCache)
	}
	attrFileCache[p] = statBoolEntry{meta: meta, val: hasActive}
	attrFileCacheMu.Unlock()
	return hasActive
}

func containsBytesASCIIFold(b []byte, lower string) bool {
	n := len(lower)
	if len(b) < n {
		return false
	}
	first := lower[0]
	limit := len(b) - n
	for i := 0; i <= limit; i++ {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			cj := b[i+j]
			if cj >= 'A' && cj <= 'Z' {
				cj += 'a' - 'A'
			}
			if cj != lower[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// configMentionsAttributesFile reports whether git config file p exists and mentions attributesfile.
func configMentionsAttributesFile(p string) bool {
	meta := fastStat(p)
	if !meta.exists || meta.size == 0 {
		return false
	}
	if meta.size > 256*1024 {
		return true
	}
	cfgAttrCacheMu.RLock()
	cached, hit := cfgAttrCache[p]
	cfgAttrCacheMu.RUnlock()
	if hit && cached.meta == meta {
		return cached.val
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return true
	}
	mentions := containsBytesASCIIFold(b, "attributesfile")
	cfgAttrCacheMu.Lock()
	if len(cfgAttrCache) >= 128 {
		clear(cfgAttrCache)
	}
	cfgAttrCache[p] = statBoolEntry{meta: meta, val: mentions}
	cfgAttrCacheMu.Unlock()
	return mentions
}

// mayHaveGitAttributes checks whether any .gitattributes, info/attributes, or global/system
// git attributes file could possibly apply to paths, avoiding `git check-attr` when none exist.
func mayHaveGitAttributes(layout repoLayout, paths []string) bool {
	if layout.topLevel == "" || layout.commonDir == "" {
		return true
	}
	if fileHasActiveAttrLines(filepath.Join(layout.commonDir, "info", "attributes")) {
		return true
	}
	if configMentionsAttributesFile(filepath.Join(layout.commonDir, "config")) {
		return true
	}
	if sysCfg := os.Getenv("GIT_CONFIG_SYSTEM"); sysCfg == "" {
		if fastStat("/etc/gitattributes").exists || configMentionsAttributesFile("/etc/gitconfig") {
			return true
		}
	} else if sysCfg != os.DevNull {
		if configMentionsAttributesFile(sysCfg) {
			return true
		}
	}
	if globCfg := os.Getenv("GIT_CONFIG_GLOBAL"); globCfg == "" {
		if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
			if fastStat(filepath.Join(xdg, "git", "attributes")).exists || configMentionsAttributesFile(filepath.Join(xdg, "git", "config")) {
				return true
			}
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if fastStat(filepath.Join(home, ".config", "git", "attributes")).exists ||
				configMentionsAttributesFile(filepath.Join(home, ".gitconfig")) ||
				configMentionsAttributesFile(filepath.Join(home, ".config", "git", "config")) {
				return true
			}
		}
	} else if globCfg != os.DevNull {
		if configMentionsAttributesFile(globCfg) {
			return true
		}
	}
	if fastStat(filepath.Join(layout.topLevel, ".gitattributes")).exists {
		return true
	}
	checked := make(map[string]struct{}, 8)
	checked["."] = struct{}{}
	checked[""] = struct{}{}
	for _, p := range paths {
		dir := path.Dir(strings.ReplaceAll(p, "\\", "/"))
		for dir != "." && dir != "" && dir != "/" {
			if _, seen := checked[dir]; seen {
				break
			}
			checked[dir] = struct{}{}
			if fastStat(filepath.Join(layout.topLevel, filepath.FromSlash(dir), ".gitattributes")).exists {
				return true
			}
			dir = path.Dir(dir)
		}
	}
	return false
}

// newGeneratedIndex reads .gitattributes for every changed path of a diff in one git call.
func newGeneratedIndex(ctx context.Context, cwd string, files []protocol.CheckoutDiffFile, load bool) *generatedIndex {
	return newGeneratedIndexWithLayout(ctx, cwd, repoLayout{}, files, load)
}

func newGeneratedIndexWithLayout(ctx context.Context, cwd string, layout repoLayout, files []protocol.CheckoutDiffFile, load bool) *generatedIndex {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	return newGeneratedIndexFromPathsWithLayout(ctx, cwd, layout, paths, load)
}

func newGeneratedIndexFromPaths(ctx context.Context, cwd string, paths []string, load bool) *generatedIndex {
	return newGeneratedIndexFromPathsWithLayout(ctx, cwd, repoLayout{}, paths, load)
}

func newGeneratedIndexFromPathsWithLayout(ctx context.Context, cwd string, layout repoLayout, paths []string, load bool) *generatedIndex {
	if !mayHaveGitAttributes(layout, paths) {
		return &generatedIndex{load: load}
	}
	return &generatedIndex{attrs: generatedAttributes(ctx, cwd, paths), load: load}
}

// markByPath flags f as generated by its attributes, else by its name unless .gitattributes explicitly keeps it reviewable.
func (g *generatedIndex) markByPath(f *protocol.CheckoutDiffFile) {
	a := g.attrs[f.Path]
	reason := a.reason
	if reason == "" && !a.excluded {
		reason = generatedByPath(f.Path)
	}
	if reason != "" {
		f.Generated, f.GeneratedReason = true, reason
	}
}

// defers reports that a generated file is too large a change to load its contents with the diff.
func (g *generatedIndex) defers(f *protocol.CheckoutDiffFile) bool {
	return f.Generated && !g.load && f.Additions+f.Deletions > generatedDiffMaxLines
}

// markByHeader flags f as generated by a marker in content, its whole new content where that was read, and drops the contents again, giving their bytes back to the budget, when the change is too large to show by default.
func (g *generatedIndex) markByHeader(f *protocol.CheckoutDiffFile, content string, budget *diffBudget) {
	if f.Generated || g.attrs[f.Path].excluded || !hasGeneratedHeader(content) {
		return
	}
	f.Generated, f.GeneratedReason = true, protocol.GeneratedReasonHeader
	if g.defers(f) {
		budget.give(len(f.Patch) + len(f.OldContent) + len(f.NewContent))
		f.Patch, f.OldContent, f.NewContent = "", "", ""
		f.Deferred, f.TooLarge = true, false
	}
}
