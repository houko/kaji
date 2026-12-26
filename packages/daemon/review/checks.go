//go:build !js

// Package review runs the review session (Amp's code review): a reviewer session separate from the one that made the changes reads them against the repository's checks, writes its findings as durable diff review notes through the add_review_note tool and ends with a verdict through finish_review; the findings then go back to the reviewed session.
package review

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// Check directories relative to the checkout root, in precedence order: Amp's, then Kaji's own.
const (
	SessionsChecksDir = ".agents/checks"
	KajiChecksDir     = ".kaji/checks"
)

// maxCheckFileBytes caps one check file read from a checkout.
const maxCheckFileBytes = 64 * 1024

// builtinCheckSource is the Source of the built-in check.
const builtinCheckSource = "builtin"

// DefaultCheck is the built-in check every review applies unless the repository replaces it by name.
func DefaultCheck() protocol.ReviewCheck {
	return protocol.ReviewCheck{
		Name:        protocol.ReviewDefaultCheck,
		Description: "Correctness, edge cases and tests",
		Severity:    protocol.ReviewSeverityWarning,
		Body:        "Look for bugs: wrong logic, unhandled errors, races, broken contracts with callers, and inputs the code does not handle (empty, missing, very large, concurrent). Check that new behaviour is covered by tests and that changed behaviour updates the tests that pin it. Report only real problems in the changed code, with the line, why it matters and how to fix it; do not report style preferences.",
		Source:      builtinCheckSource,
	}
}

// checkMeta is a check as written in a .md file's front matter or a kaji.yaml `review.checks` entry. Severity also reads Amp's severity-default; Globs takes one pattern or a list.
type checkMeta struct {
	Name            string `yaml:"name"`
	Description     string `yaml:"description"`
	Severity        string `yaml:"severity"`
	SeverityDefault string `yaml:"severity-default"`
	Globs           any    `yaml:"globs"`
	Provider        string `yaml:"provider"`
	Model           string `yaml:"model"`
	Body            string `yaml:"body"`
}

func (m checkMeta) check(source string) (protocol.ReviewCheck, error) {
	c := protocol.ReviewCheck{
		Name:        strings.TrimSpace(m.Name),
		Description: strings.TrimSpace(m.Description),
		Provider:    strings.TrimSpace(m.Provider),
		Model:       strings.TrimSpace(m.Model),
		Body:        strings.TrimSpace(m.Body),
		Source:      source,
	}
	if err := protocol.ValidateReviewCheckName(c.Name); err != nil {
		return c, err
	}
	sev := m.Severity
	if strings.TrimSpace(sev) == "" {
		sev = m.SeverityDefault
	}
	var err error
	if c.Severity, err = protocol.ParseReviewSeverity(sev); err != nil {
		return c, err
	}
	switch g := m.Globs.(type) {
	case nil:
	case string:
		c.Globs = []string{g}
	case []any:
		for _, v := range g {
			s, ok := v.(string)
			if !ok {
				return c, errors.New("globs must be strings")
			}
			c.Globs = append(c.Globs, s)
		}
	default:
		return c, errors.New("globs must be a pattern or a list of patterns")
	}
	c.Globs = slices.DeleteFunc(c.Globs, func(s string) bool { return strings.TrimSpace(s) == "" })
	for i, g := range c.Globs {
		c.Globs[i] = strings.TrimSpace(g)
		if !doublestar.ValidatePattern(c.Globs[i]) {
			return c, fmt.Errorf("invalid glob %q", g)
		}
	}
	if c.Body == "" {
		return c, errors.New("check has no criteria")
	}
	if n := utf8.RuneCountInString(c.Body); n > protocol.ReviewCheckBodyMaxChars {
		return c, fmt.Errorf("check criteria have %d characters, more than %d", n, protocol.ReviewCheckBodyMaxChars)
	}
	return c, nil
}

// RepoConfig is what a checkout's kaji.yaml `review` section sets: its checks, the reviewer profile and whether findings send themselves (nil leaves the daemon's setting).
type RepoConfig struct {
	Checks   []checkMeta            `yaml:"checks"`
	Profile  protocol.ReviewProfile `yaml:"profile"`
	AutoSend *bool                  `yaml:"auto_send"`
}

type cachedRepoCfg struct {
	path string
	meta fastFileMeta
	cfg  RepoConfig
	err  error
}

type cachedCheckFile struct {
	meta  fastFileMeta
	check protocol.ReviewCheck
	err   error
}

type cachedCheckStamp struct {
	path string
	meta fastFileMeta
}

type checkDirKey struct {
	dir string
	sub string
}

type cachedCheckDir struct {
	dirPath string
	dirMeta fastFileMeta
	files   []cachedCheckStamp
	checks  []protocol.ReviewCheck
	err     error
}

type cachedLoadedChecks struct {
	dir1      *cachedCheckDir
	dir2      *cachedCheckDir
	cfgChecks []checkMeta
	out       []protocol.ReviewCheck
	err       error
}

var (
	repoConfigCacheMu sync.RWMutex
	repoConfigCache   = map[string]cachedRepoCfg{}

	checkFileCacheMu sync.RWMutex
	checkFileCache   = map[string]cachedCheckFile{}

	checkDirCacheMu sync.RWMutex
	checkDirCache   = map[checkDirKey]*cachedCheckDir{}

	loadChecksCacheMu sync.RWMutex
	loadChecksCache   = map[string]*cachedLoadedChecks{}
)

const maxReviewCacheEntries = 512

// LoadRepoConfig reads the `review` section of the checkout's kaji.yaml; a checkout without one gives an empty config.
func LoadRepoConfig(dir string) (RepoConfig, error) {
	if dir == "" {
		return RepoConfig{}, nil
	}
	repoConfigCacheMu.RLock()
	cached, ok := repoConfigCache[dir]
	repoConfigCacheMu.RUnlock()
	if ok {
		meta := fastStat(cached.path)
		if cached.meta == meta {
			return cached.cfg, cached.err
		}
		if !meta.exists {
			repoConfigCacheMu.Lock()
			if cur, exists := repoConfigCache[dir]; exists && cur.path == cached.path {
				repoConfigCache[dir] = cachedRepoCfg{path: cached.path}
			}
			repoConfigCacheMu.Unlock()
			return RepoConfig{}, nil
		}
		return loadRepoConfigSlow(dir, cached.path, meta)
	}

	p := filepath.Join(dir, "kaji.yaml")
	meta := fastStat(p)
	if !meta.exists {
		repoConfigCacheMu.Lock()
		if len(repoConfigCache) >= maxReviewCacheEntries {
			clear(repoConfigCache)
		}
		repoConfigCache[dir] = cachedRepoCfg{path: p}
		repoConfigCacheMu.Unlock()
		return RepoConfig{}, nil
	}
	return loadRepoConfigSlow(dir, p, meta)
}

func loadRepoConfigSlow(dir, p string, meta fastFileMeta) (RepoConfig, error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return RepoConfig{}, nil
	}
	if err != nil {
		return RepoConfig{}, err
	}
	var doc struct {
		Review *RepoConfig `yaml:"review"`
	}
	var cfg RepoConfig
	var parseErr error
	if err := yaml.Unmarshal(b, &doc); err != nil {
		parseErr = fmt.Errorf("failed to parse kaji.yaml review section: %w", err)
	} else if doc.Review != nil {
		cfg = *doc.Review
	}
	repoConfigCacheMu.Lock()
	if len(repoConfigCache) >= maxReviewCacheEntries {
		clear(repoConfigCache)
	}
	repoConfigCache[dir] = cachedRepoCfg{path: p, meta: meta, cfg: cfg, err: parseErr}
	repoConfigCacheMu.Unlock()
	return cfg, parseErr
}

func cloneCheckMetas(in []checkMeta) []checkMeta {
	if len(in) == 0 {
		return nil
	}
	out := make([]checkMeta, len(in))
	for i, m := range in {
		if s, ok := m.Globs.([]any); ok {
			m.Globs = slices.Clone(s)
		}
		out[i] = m
	}
	return out
}

func checkMetasEqual(a, b []checkMeta) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := &a[i], &b[i]
		if x.Name != y.Name ||
			x.Description != y.Description ||
			x.Severity != y.Severity ||
			x.SeverityDefault != y.SeverityDefault ||
			x.Provider != y.Provider ||
			x.Model != y.Model ||
			x.Body != y.Body {
			return false
		}
		switch gx := x.Globs.(type) {
		case nil:
			if y.Globs != nil {
				return false
			}
		case string:
			gy, ok := y.Globs.(string)
			if !ok || gx != gy {
				return false
			}
		case []any:
			gy, ok := y.Globs.([]any)
			if !ok || len(gx) != len(gy) {
				return false
			}
			for j := range gx {
				sx, ok1 := gx[j].(string)
				sy, ok2 := gy[j].(string)
				if !ok1 || !ok2 || sx != sy {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

// LoadChecks returns the checks a checkout's reviews can apply, merged by name with the later source winning: the built-in check, .agents/checks/*.md (Amp's format), .kaji/checks/*.md, then the `review.checks` list of kaji.yaml. A check that does not parse or validate is left out and reported in the returned error, which joins every problem; the rest are still returned, sorted by name and capped at protocol.ReviewChecksMax.
func LoadChecks(dir string, cfg RepoConfig) ([]protocol.ReviewCheck, error) {
	var d1, d2 *cachedCheckDir
	var c1, c2 []protocol.ReviewCheck
	var err1, err2 error
	if dir != "" {
		// Stat/validate both check directories concurrently to overlap independent stat syscalls.
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			c2, err2, d2 = readCheckDir(dir, KajiChecksDir)
		}()
		c1, err1, d1 = readCheckDir(dir, SessionsChecksDir)
		wg.Wait()
		if d1 != nil && d2 != nil {
			loadChecksCacheMu.RLock()
			cached := loadChecksCache[dir]
			loadChecksCacheMu.RUnlock()
			if cached != nil && cached.dir1 == d1 && cached.dir2 == d2 && checkMetasEqual(cfg.Checks, cached.cfgChecks) {
				return slices.Clone(cached.out), cached.err
			}
		}
	}

	byName := make(map[string]protocol.ReviewCheck, 1+len(cfg.Checks)+len(c1)+len(c2))
	byName[protocol.ReviewDefaultCheck] = DefaultCheck()
	var errs []error
	if err1 != nil {
		errs = append(errs, err1)
	}
	for _, c := range c1 {
		byName[c.Name] = c
	}
	if err2 != nil {
		errs = append(errs, err2)
	}
	for _, c := range c2 {
		byName[c.Name] = c
	}
	for i, m := range cfg.Checks {
		c, err := m.check("kaji.yaml")
		if err != nil {
			errs = append(errs, fmt.Errorf("kaji.yaml: review.checks[%d]: %w", i, err))
			continue
		}
		byName[c.Name] = c
	}
	out := make([]protocol.ReviewCheck, 0, len(byName))
	for _, c := range byName {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b protocol.ReviewCheck) int {
		return strings.Compare(a.Name, b.Name)
	})
	if len(out) > protocol.ReviewChecksMax {
		errs = append(errs, fmt.Errorf("%d checks declared, only the first %d by name are used", len(out), protocol.ReviewChecksMax))
		out = out[:protocol.ReviewChecksMax]
	}
	joinedErr := errors.Join(errs...)
	if dir != "" && d1 != nil && d2 != nil {
		loadChecksCacheMu.Lock()
		if len(loadChecksCache) >= maxReviewCacheEntries {
			clear(loadChecksCache)
		}
		loadChecksCache[dir] = &cachedLoadedChecks{
			dir1:      d1,
			dir2:      d2,
			cfgChecks: cloneCheckMetas(cfg.Checks),
			out:       slices.Clone(out),
			err:       joinedErr,
		}
		loadChecksCacheMu.Unlock()
	}
	return out, joinedErr
}

func (c *cachedCheckDir) valid(dirMeta fastFileMeta) bool {
	if c.dirMeta != dirMeta {
		return false
	}
	for i := range c.files {
		if fastStat(c.files[i].path) != c.files[i].meta {
			return false
		}
	}
	return true
}

// readCheckDir parses the <name>.md check files of one directory of the checkout; the front matter's name, when given, replaces the file name.
func readCheckDir(dir, sub string) ([]protocol.ReviewCheck, error, *cachedCheckDir) {
	key := checkDirKey{dir: dir, sub: sub}
	checkDirCacheMu.RLock()
	cached := checkDirCache[key]
	checkDirCacheMu.RUnlock()

	var dirPath string
	if cached != nil {
		dirPath = cached.dirPath
	} else {
		dirPath = filepath.Join(dir, filepath.FromSlash(sub))
	}
	dirMeta := fastStat(dirPath)
	if cached != nil && cached.valid(dirMeta) {
		return cached.checks, cached.err, cached
	}
	if !dirMeta.exists {
		neg := &cachedCheckDir{dirPath: dirPath}
		checkDirCacheMu.Lock()
		if len(checkDirCache) >= maxReviewCacheEntries {
			clear(checkDirCache)
		}
		checkDirCache[key] = neg
		checkDirCacheMu.Unlock()
		return nil, nil, neg
	}

	entries, err := os.ReadDir(dirPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, err, nil
	}
	var out []protocol.ReviewCheck
	var errs []error
	stamps := make([]cachedCheckStamp, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			continue
		}
		source := path.Join(sub, e.Name())
		if len(out) >= protocol.ReviewChecksMax {
			errs = append(errs, fmt.Errorf("%s: more than %d check files, the rest are skipped", sub, protocol.ReviewChecksMax))
			break
		}
		fullPath := filepath.Join(dirPath, e.Name())
		meta := fastStat(fullPath)
		if !meta.exists {
			if _, serr := e.Info(); serr != nil {
				errs = append(errs, fmt.Errorf("%s: %w", source, serr))
			}
			continue
		}
		stamps = append(stamps, cachedCheckStamp{path: fullPath, meta: meta})
		if !meta.isRegular || meta.size > maxCheckFileBytes {
			errs = append(errs, fmt.Errorf("%s: not a regular file of at most %d bytes", source, maxCheckFileBytes))
			continue
		}
		checkFileCacheMu.RLock()
		cachedFile, ok := checkFileCache[fullPath]
		checkFileCacheMu.RUnlock()
		if ok && cachedFile.meta == meta {
			if cachedFile.err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", source, cachedFile.err))
				continue
			}
			out = append(out, cachedFile.check)
			continue
		}
		b, err := os.ReadFile(fullPath)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", source, err))
			continue
		}
		c, err := parseCheckFile(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())), b, source)
		checkFileCacheMu.Lock()
		if len(checkFileCache) >= maxReviewCacheEntries {
			clear(checkFileCache)
		}
		checkFileCache[fullPath] = cachedCheckFile{meta: meta, check: c, err: err}
		checkFileCacheMu.Unlock()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", source, err))
			continue
		}
		out = append(out, c)
	}
	joinedErr := errors.Join(errs...)
	var rec *cachedCheckDir
	if dirMeta.isDir {
		rec = &cachedCheckDir{
			dirPath: dirPath,
			dirMeta: dirMeta,
			files:   stamps,
			checks:  out,
			err:     joinedErr,
		}
		checkDirCacheMu.Lock()
		if len(checkDirCache) >= maxReviewCacheEntries {
			clear(checkDirCache)
		}
		checkDirCache[key] = rec
		checkDirCacheMu.Unlock()
	}
	return out, joinedErr, rec
}

// parseCheckFile reads a check Markdown file: optional YAML front matter with its name, description, severity, globs, provider and model, then the criteria.
func parseCheckFile(name string, content []byte, source string) (protocol.ReviewCheck, error) {
	var meta checkMeta
	front, body, ok := frontmatter.Split(content)
	if ok {
		if err := yaml.Unmarshal(front, &meta); err != nil {
			return protocol.ReviewCheck{}, fmt.Errorf("front matter: %w", err)
		}
	}
	if strings.TrimSpace(meta.Name) == "" {
		meta.Name = name
	}
	meta.Body = string(body)
	return meta.check(source)
}

type compiledGlob struct {
	raw      string
	hasSlash bool
	kind     globKind
	affix    string // suffix for globBaseSuffix/globDirSuffix, exact literal for globExact
	prefix   string // prefix+"/" for globDirPrefix / globDirSuffix
}

type globKind uint8

const (
	globDoublestar globKind = iota
	globAny                 // "*" or "**"
	globBaseSuffix          // "*.go" (no slash, leading '*', literal remainder)
	globBasePrefix          // "Dockerfile*" (no slash, trailing '*', literal prefix)
	globExact               // no metacharacters
	globDirPrefix           // "api/**" (literal prefix followed by "/**")
	globDirSuffix           // "api/**/*.go" (literal prefix followed by "/**/*" + literal suffix)
)

func hasGlobMeta(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '*', '?', '[', '{', '\\':
			return true
		}
	}
	return false
}

func compileGlob(g string) compiledGlob {
	cg := compiledGlob{raw: g, hasSlash: strings.IndexByte(g, '/') >= 0}
	if g == "**" || g == "*" {
		cg.kind = globAny
		return cg
	}
	if !cg.hasSlash {
		if len(g) > 1 && g[0] == '*' && !hasGlobMeta(g[1:]) {
			cg.kind = globBaseSuffix
			cg.affix = g[1:]
			return cg
		}
		if len(g) > 1 && g[len(g)-1] == '*' && !hasGlobMeta(g[:len(g)-1]) {
			cg.kind = globBasePrefix
			cg.affix = g[:len(g)-1]
			return cg
		}
		if !hasGlobMeta(g) {
			cg.kind = globExact
			cg.affix = g
			return cg
		}
		return cg
	}
	if prefix, ok := strings.CutSuffix(g, "/**"); ok && prefix != "" && !hasGlobMeta(prefix) {
		cg.kind = globDirPrefix
		cg.prefix = g[:len(prefix)+1]
		return cg
	}
	if prefix, rest, ok := strings.Cut(g, "/**/*"); ok && prefix != "" && rest != "" && !hasGlobMeta(prefix) && !hasGlobMeta(rest) && strings.IndexByte(rest, '/') < 0 {
		cg.kind = globDirSuffix
		cg.prefix = g[:len(prefix)+1]
		cg.affix = rest
		return cg
	}
	if !hasGlobMeta(g) {
		cg.kind = globExact
		cg.affix = g
		return cg
	}
	return cg
}

func fastBase(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (cg compiledGlob) match(file, base string) bool {
	switch cg.kind {
	case globAny:
		return true
	case globBaseSuffix:
		// cg.affix contains no '/', so HasSuffix(file, affix) == HasSuffix(base, affix).
		return strings.HasSuffix(file, cg.affix)
	case globBasePrefix:
		return strings.HasPrefix(base, cg.affix)
	case globExact:
		if cg.hasSlash {
			return file == cg.affix
		}
		return file == cg.affix || base == cg.affix
	case globDirPrefix:
		return strings.HasPrefix(file, cg.prefix) || file == cg.prefix[:len(cg.prefix)-1]
	case globDirSuffix:
		// cg.affix contains no '/', so HasSuffix(file, affix) == HasSuffix(base, affix).
		return strings.HasPrefix(file, cg.prefix) && strings.HasSuffix(file, cg.affix)
	default:
		if !cg.hasSlash {
			ok, _ := doublestar.Match(cg.raw, base)
			return ok
		}
		ok, _ := doublestar.Match(cg.raw, file)
		return ok
	}
}

// smallStringSet is a zero-allocation inline string set for small cardinalities
// (e.g. unique file extensions or directories in a diff) backed by a 64-byte open-addressed
// index table for O(1) add/has, spilling to a map only when exceeding its inline capacity.
type smallStringSet struct {
	inline [24]string
	ht     [64]uint8 // 0 = empty, k = index k-1 in inline
	n      int
	more   map[string]struct{}
}

func smallStrHash(v string) uint32 {
	n := len(v)
	h := uint32(n) * 0x9e3779b1
	if n > 0 {
		h ^= uint32(v[0]) * 0x85ebca6b
		h ^= uint32(v[n-1]) * 0xc2b2ae35
		h ^= uint32(v[n>>1]) * 0x27d4eb2f
	}
	return h ^ (h >> 16)
}

func (s *smallStringSet) add(v string) {
	if s.more != nil {
		s.more[v] = struct{}{}
		return
	}
	slot := smallStrHash(v) & 63
	for {
		idx := s.ht[slot]
		if idx == 0 {
			break
		}
		if s.inline[idx-1] == v {
			return
		}
		slot = (slot + 1) & 63
	}
	if s.n < len(s.inline) {
		s.inline[s.n] = v
		s.n++
		s.ht[slot] = uint8(s.n)
		return
	}
	s.more = make(map[string]struct{}, 48)
	for i := 0; i < s.n; i++ {
		s.more[s.inline[i]] = struct{}{}
	}
	s.more[v] = struct{}{}
}

func (s *smallStringSet) has(v string) bool {
	if s.more != nil {
		_, ok := s.more[v]
		return ok
	}
	if s.n == 0 {
		return false
	}
	slot := smallStrHash(v) & 63
	for {
		idx := s.ht[slot]
		if idx == 0 {
			return false
		}
		if s.inline[idx-1] == v {
			return true
		}
		slot = (slot + 1) & 63
	}
}

// hasDirPrefix reports whether any directory in s equals prefixDir (prefix without trailing '/')
// or starts with prefix (which must end with '/').
func (s *smallStringSet) hasDirPrefix(prefix string) bool {
	prefixDir := prefix[:len(prefix)-1]
	if s.more != nil {
		if _, ok := s.more[prefixDir]; ok {
			return true
		}
		for d := range s.more {
			if strings.HasPrefix(d, prefix) {
				return true
			}
		}
		return false
	}
	for i := 0; i < s.n; i++ {
		d := s.inline[i]
		if d == prefixDir || strings.HasPrefix(d, prefix) {
			return true
		}
	}
	return false
}

// selectFilesIndex summarizes a diff's file list in one O(F) pass so Select can decide or reject
// most glob patterns (extensions, top-level dirs, unique parent dirs, basename prefixes) without rescanning files.
type selectFilesIndex struct {
	files         []string
	exts          smallStringSet
	topDirs       smallStringSet
	parentDirs    smallStringSet
	baseFirstMask [2]uint64
	hasNonASCII   bool
}

func buildSelectFilesIndex(files []string) selectFilesIndex {
	idx := selectFilesIndex{files: files}
	for _, f := range files {
		slash := strings.IndexByte(f, '/')
		var base string
		if slash >= 0 {
			idx.topDirs.add(f[:slash])
			lastSlash := strings.LastIndexByte(f, '/')
			idx.parentDirs.add(f[:lastSlash])
			base = f[lastSlash+1:]
		} else {
			if f != "" {
				idx.topDirs.add(f)
			}
			base = f
		}
		if len(base) > 0 {
			c := base[0]
			if c < 128 {
				idx.baseFirstMask[c>>6] |= 1 << (c & 63)
			} else {
				idx.hasNonASCII = true
			}
		}
		if dot := strings.LastIndexByte(base, '.'); dot >= 0 {
			idx.exts.add(base[dot:])
		}
	}
	return idx
}

func (idx *selectFilesIndex) hasBaseFirst(c byte) bool {
	if c >= 128 {
		return idx.hasNonASCII
	}
	return idx.baseFirstMask[c>>6]&(1<<(c&63)) != 0
}

func firstPathSeg(p string) string {
	if i := strings.IndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return p
}

func (idx *selectFilesIndex) applies(c protocol.ReviewCheck) bool {
	if len(c.Globs) == 0 {
		return true
	}
	if len(idx.files) == 0 {
		return false
	}
	var stackBuf [8]compiledGlob
	globs := stackBuf[:0]
	if len(c.Globs) > len(stackBuf) {
		globs = make([]compiledGlob, 0, len(c.Globs))
	}
	needBase := false
	for _, g := range c.Globs {
		cg := compileGlob(g)
		switch cg.kind {
		case globAny:
			return true
		case globBaseSuffix:
			if len(cg.affix) > 0 && cg.affix[0] == '.' && strings.IndexByte(cg.affix[1:], '.') < 0 {
				if idx.exts.has(cg.affix) {
					return true
				}
				continue
			}
			if dot := strings.LastIndexByte(cg.affix, '.'); dot >= 0 && !idx.exts.has(cg.affix[dot:]) {
				continue
			}
		case globBasePrefix:
			if len(cg.affix) > 0 && !idx.hasBaseFirst(cg.affix[0]) {
				continue
			}
			needBase = true
		case globDirPrefix:
			prefixDir := cg.prefix[:len(cg.prefix)-1]
			top := firstPathSeg(prefixDir)
			if !idx.topDirs.has(top) {
				continue
			}
			if len(top) == len(prefixDir) {
				// Single-segment dir prefix ("api/**"): topDirs having "api" is necessary and sufficient.
				return true
			}
			if idx.parentDirs.hasDirPrefix(cg.prefix) {
				return true
			}
			// Could still match an exact file path equal to prefixDir whose parent dir is parentOf(prefixDir).
			if ls := strings.LastIndexByte(prefixDir, '/'); ls >= 0 && !idx.parentDirs.has(prefixDir[:ls]) {
				continue
			}
		case globDirSuffix:
			if !idx.topDirs.has(firstPathSeg(cg.prefix)) {
				continue
			}
			if dot := strings.LastIndexByte(cg.affix, '.'); dot >= 0 && !idx.exts.has(cg.affix[dot:]) {
				continue
			}
			if !idx.parentDirs.hasDirPrefix(cg.prefix) {
				continue
			}
		case globExact:
			if cg.hasSlash {
				if !idx.topDirs.has(firstPathSeg(cg.affix)) {
					continue
				}
				if ls := strings.LastIndexByte(cg.affix, '/'); ls >= 0 && !idx.parentDirs.has(cg.affix[:ls]) {
					continue
				}
			} else {
				if len(cg.affix) > 0 && !idx.hasBaseFirst(cg.affix[0]) {
					continue
				}
				needBase = true
			}
		default:
			if !cg.hasSlash {
				needBase = true
			}
		}
		globs = append(globs, cg)
	}
	if len(globs) == 0 {
		return false
	}
	if !needBase {
		for _, f := range idx.files {
			for _, cg := range globs {
				if cg.match(f, "") {
					return true
				}
			}
		}
		return false
	}
	for _, f := range idx.files {
		base := fastBase(f)
		for _, cg := range globs {
			if cg.match(f, base) {
				return true
			}
		}
	}
	return false
}

// Applies reports whether c covers any of the changed files: a check without globs covers every file, and a pattern without a slash also matches a file's base name, so "*.go" covers Go files in every directory.
func Applies(c protocol.ReviewCheck, files []string) bool {
	if len(c.Globs) == 0 {
		return true
	}
	if len(files) == 0 {
		return false
	}
	var stackBuf [8]compiledGlob
	globs := stackBuf[:0]
	if len(c.Globs) > len(stackBuf) {
		globs = make([]compiledGlob, 0, len(c.Globs))
	}
	needBase := false
	for _, g := range c.Globs {
		cg := compileGlob(g)
		if cg.kind == globAny {
			return true
		}
		if cg.kind == globBasePrefix || (cg.kind == globExact && !cg.hasSlash) || (cg.kind == globDoublestar && !cg.hasSlash) {
			needBase = true
		}
		globs = append(globs, cg)
	}
	if !needBase {
		for _, f := range files {
			for _, cg := range globs {
				if cg.match(f, "") {
					return true
				}
			}
		}
		return false
	}
	for _, f := range files {
		base := fastBase(f)
		for _, cg := range globs {
			if cg.match(f, base) {
				return true
			}
		}
	}
	return false
}

// Select picks the checks of a review: the named ones (an unknown name is an error), or without names every check that applies to the changed files.
func Select(all []protocol.ReviewCheck, names []string, files []string) ([]protocol.ReviewCheck, error) {
	if len(names) == 0 {
		if len(all) == 0 {
			return nil, nil
		}
		out := make([]protocol.ReviewCheck, 0, min(len(all), 8))
		if len(all) > 1 && len(files) > 0 {
			idx := buildSelectFilesIndex(files)
			for _, c := range all {
				if idx.applies(c) {
					out = append(out, c)
				}
			}
			if len(out) == 0 {
				return nil, nil
			}
			return out, nil
		}
		for _, c := range all {
			if Applies(c, files) {
				out = append(out, c)
			}
		}
		if len(out) == 0 {
			return nil, nil
		}
		return out, nil
	}
	var out []protocol.ReviewCheck
	for _, n := range names {
		trimmed := strings.TrimSpace(n)
		i := slices.IndexFunc(all, func(c protocol.ReviewCheck) bool { return c.Name == trimmed })
		if i < 0 {
			return nil, fmt.Errorf("no review check named %q", n)
		}
		if !slices.ContainsFunc(out, func(c protocol.ReviewCheck) bool { return c.Name == all[i].Name }) {
			out = append(out, all[i])
		}
	}
	return out, nil
}
