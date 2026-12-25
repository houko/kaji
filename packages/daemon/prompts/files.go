//go:build !js

package prompts

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

//go:embed builtins/*.md
var builtinFS embed.FS

// RepoPromptsDir holds a repository's prompt files, one <name>.md each, relative to the checkout root.
const RepoPromptsDir = ".kaji/prompts"

const (
	// maxPromptFileBytes caps one prompt file read from a checkout.
	maxPromptFileBytes = 64 * 1024
	// maxRepoPromptFiles caps how many prompt files a checkout contributes.
	maxRepoPromptFiles = 200
	// maxRepoCacheEntries bounds the stat-validated LoadRepo cache.
	maxRepoCacheEntries = 256
)

var (
	utf8BOMBytes  = []byte("\uFEFF")
	crlfBytes     = []byte("\r\n")
	lfBytes       = []byte("\n")
	fmOpenPrefix  = []byte("---\n")
	fmCloseMid    = []byte("\n---\n")
	fmCloseSuffix = []byte("\n---")

	builtinsOnce    sync.Once
	builtinsData    []protocol.SavedPrompt
	builtinsFields  int
	builtinsOptions int
	builtinsShadows int

	repoCacheMu sync.RWMutex
	repoCache   = make(map[string]*repoCacheEntry, 16)
)

type fileSig struct {
	exists  bool
	mode    uint32
	size    int64
	modNano int64
	ino     uint64
}

type cachedPromptFileSig struct {
	path string
	sig  fileSig
}

type repoCacheEntry struct {
	kajiYAMLPath   string
	paseoJSONPath  string
	dotKajiPath    string
	promptsDirPath string
	kajiHasPrompts bool
	kajiYAML       fileSig
	paseoJSON      fileSig
	dotKaji        fileSig
	promptsDir     fileSig
	files          []cachedPromptFileSig
	prompts        []protocol.SavedPrompt
	totalFields    int
	totalOptions   int
	totalShadows   int
	err            error
}

func (e *repoCacheEntry) valid() bool {
	if statSig(e.kajiYAMLPath) != e.kajiYAML {
		return false
	}
	if !e.kajiHasPrompts && statSig(e.paseoJSONPath) != e.paseoJSON {
		return false
	}
	if lstatSig(e.dotKajiPath) != e.dotKaji {
		return false
	}
	if e.dotKaji.exists && lstatSig(e.promptsDirPath) != e.promptsDir {
		return false
	}
	for i := range e.files {
		if lstatSig(e.files[i].path) != e.files[i].sig {
			return false
		}
	}
	return true
}

func countPromptCloneSizes(in []protocol.SavedPrompt) (fields, options, shadows int) {
	for i := range in {
		fields += len(in[i].Fields)
		for j := range in[i].Fields {
			options += len(in[i].Fields[j].Options)
		}
		shadows += len(in[i].Shadows)
	}
	return fields, options, shadows
}

func clonePrompts(in []protocol.SavedPrompt) []protocol.SavedPrompt {
	nf, no, ns := countPromptCloneSizes(in)
	return clonePromptsWithCounts(in, nf, no, ns)
}

func clonePromptsWithCounts(in []protocol.SavedPrompt, totalFields, totalOptions, totalShadows int) []protocol.SavedPrompt {
	if in == nil {
		return nil
	}
	out := make([]protocol.SavedPrompt, len(in))
	copy(out, in)
	var fieldsSlab []protocol.PromptField
	if totalFields > 0 {
		fieldsSlab = make([]protocol.PromptField, totalFields)
	}
	var optsSlab []string
	if totalOptions > 0 {
		optsSlab = make([]string, totalOptions)
	}
	var shadowsSlab []protocol.PromptScope
	if totalShadows > 0 {
		shadowsSlab = make([]protocol.PromptScope, totalShadows)
	}
	fp, op, sp := 0, 0, 0
	for i := range out {
		if n := len(out[i].Fields); n > 0 {
			fields := fieldsSlab[fp : fp+n : fp+n]
			copy(fields, out[i].Fields)
			fp += n
			for j := range fields {
				if on := len(fields[j].Options); on > 0 {
					opts := optsSlab[op : op+on : op+on]
					copy(opts, fields[j].Options)
					op += on
					fields[j].Options = opts
				}
			}
			out[i].Fields = fields
		}
		if n := len(out[i].Shadows); n > 0 {
			shadows := shadowsSlab[sp : sp+n : sp+n]
			copy(shadows, out[i].Shadows)
			sp += n
			out[i].Shadows = shadows
		}
	}
	return out
}

// promptMeta is a prompt as written in a .md file's front matter or a kaji.yaml / paseo.json `prompts` entry.
type promptMeta struct {
	Name             string                 `json:"name" yaml:"name"`
	Title            string                 `json:"title" yaml:"title"`
	Description      string                 `json:"description" yaml:"description"`
	Body             string                 `json:"body" yaml:"body"`
	Fields           []protocol.PromptField `json:"fields" yaml:"fields"`
	Provider         string                 `json:"provider" yaml:"provider"`
	Model            string                 `json:"model" yaml:"model"`
	ThinkingOptionID string                 `json:"thinkingOptionId" yaml:"thinkingOptionId"`
	ModeID           string                 `json:"modeId" yaml:"modeId"`
}

func (m promptMeta) prompt(scope protocol.PromptScope, source string) protocol.SavedPrompt {
	return protocol.SavedPrompt{
		Name:        strings.TrimSpace(m.Name),
		Title:       strings.TrimSpace(m.Title),
		Description: strings.TrimSpace(m.Description),
		Body:        strings.TrimSpace(m.Body),
		Fields:      m.Fields,
		PromptRunSettings: protocol.PromptRunSettings{
			Provider:         strings.TrimSpace(m.Provider),
			Model:            strings.TrimSpace(m.Model),
			ThinkingOptionID: strings.TrimSpace(m.ThinkingOptionID),
			ModeID:           strings.TrimSpace(m.ModeID),
		},
		Scope:  scope,
		Source: source,
	}
}

// parsePromptFile reads a prompt Markdown file: optional YAML front matter between `---` lines with the prompt's title, description, fields and run settings, then the body. The name comes from the file name.
func parsePromptFile(name string, content []byte, scope protocol.PromptScope, source string) (protocol.SavedPrompt, error) {
	var meta promptMeta
	body := content
	if front, rest, ok := splitFrontMatter(content); ok {
		if err := yaml.Unmarshal(front, &meta); err != nil {
			return protocol.SavedPrompt{}, fmt.Errorf("%s: front matter: %w", source, err)
		}
		body = rest
	}
	meta.Name, meta.Body = name, string(body)
	p := meta.prompt(scope, source)
	if err := p.Validate(); err != nil {
		return protocol.SavedPrompt{}, fmt.Errorf("%s: %w", source, err)
	}
	return p, nil
}

// splitFrontMatter separates a leading block between two `---` lines from the rest; ok is false when content does not open with one. Only the delimiters are found here: the block itself is YAML for yaml.Unmarshal.
func splitFrontMatter(content []byte) (front, body []byte, ok bool) {
	content = bytes.TrimPrefix(content, utf8BOMBytes)
	if bytes.IndexByte(content, '\r') >= 0 {
		content = bytes.ReplaceAll(content, crlfBytes, lfBytes)
	}
	rest, found := bytes.CutPrefix(content, fmOpenPrefix)
	if !found {
		return nil, content, false
	}
	if bytes.HasPrefix(rest, fmOpenPrefix) {
		return nil, rest[4:], true
	}
	front, body, found = bytes.Cut(rest, fmCloseMid)
	if !found {
		if f, ok := bytes.CutSuffix(rest, fmCloseSuffix); ok {
			return f, nil, true
		}
		return nil, content, false
	}
	return front, body, true
}

func initBuiltins() {
	builtinsOnce.Do(func() {
		entries, _ := fs.ReadDir(builtinFS, "builtins")
		out := make([]protocol.SavedPrompt, 0, len(entries))
		for _, e := range entries {
			b, err := fs.ReadFile(builtinFS, path.Join("builtins", e.Name()))
			if err != nil {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".md")
			p, err := parsePromptFile(name, b, protocol.PromptScopeBuiltin, "")
			if err != nil {
				// The embedded files are checked by TestBuiltinsParse, so this only guards against a broken build.
				continue
			}
			out = append(out, p)
		}
		builtinsData = out
		builtinsFields, builtinsOptions, builtinsShadows = countPromptCloneSizes(out)
	})
}

func isBuiltinName(name string) bool {
	initBuiltins()
	for i := range builtinsData {
		if builtinsData[i].Name == name {
			return true
		}
	}
	return false
}

// Builtins returns the built-in prompts embedded in the daemon, sorted by name.
func Builtins() []protocol.SavedPrompt {
	initBuiltins()
	return clonePromptsWithCounts(builtinsData, builtinsFields, builtinsOptions, builtinsShadows)
}

// LoadRepo reads the prompts a checkout at dir ships: the `prompts` list of kaji.yaml (paseo.json's when kaji.yaml has none), then .kaji/prompts/<name>.md files, which replace a listed prompt of the same name. Prompts that do not parse or validate are skipped and reported in the returned error, which joins every problem; the others are still returned, sorted by name.
func LoadRepo(dir string) ([]protocol.SavedPrompt, error) {
	if dir == "" {
		return nil, nil
	}
	repoCacheMu.RLock()
	cached := repoCache[dir]
	repoCacheMu.RUnlock()
	if cached != nil && cached.valid() {
		return clonePromptsWithCounts(cached.prompts, cached.totalFields, cached.totalOptions, cached.totalShadows), cached.err
	}

	kajiYAMLPath := filepath.Join(dir, "kaji.yaml")
	paseoJSONPath := filepath.Join(dir, "paseo.json")
	dotKajiPath := filepath.Join(dir, ".kaji")
	promptsDirPath := filepath.Join(dir, filepath.FromSlash(RepoPromptsDir))

	kajiSig := statSig(kajiYAMLPath)
	paseoSig := statSig(paseoJSONPath)
	dotKajiSig := lstatSig(dotKajiPath)
	var promptsDirSig fileSig
	if dotKajiSig.exists {
		promptsDirSig = lstatSig(promptsDirPath)
	}

	byName := map[string]protocol.SavedPrompt{}
	var errs []error
	listed, source, err := readConfigPrompts(dir)
	if err != nil {
		errs = append(errs, err)
	}
	for i, m := range listed {
		p := m.prompt(protocol.PromptScopeRepo, source)
		if err := p.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("%s: prompts[%d]: %w", source, i, err))
			continue
		}
		byName[p.Name] = p
	}
	files, fileSigs, err := readPromptFiles(dir)
	if err != nil {
		errs = append(errs, err)
	}
	for _, f := range files {
		p, err := parsePromptFile(f.name, f.content, protocol.PromptScopeRepo, f.source)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		byName[p.Name] = p
	}
	out := make([]protocol.SavedPrompt, 0, len(byName))
	for _, p := range byName {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b protocol.SavedPrompt) int { return strings.Compare(a.Name, b.Name) })
	joinedErr := errors.Join(errs...)
	nf, no, ns := countPromptCloneSizes(out)

	entry := &repoCacheEntry{
		kajiYAMLPath:   kajiYAMLPath,
		paseoJSONPath:  paseoJSONPath,
		dotKajiPath:    dotKajiPath,
		promptsDirPath: promptsDirPath,
		kajiHasPrompts: source == "kaji.yaml",
		kajiYAML:       kajiSig,
		paseoJSON:      paseoSig,
		dotKaji:        dotKajiSig,
		promptsDir:     promptsDirSig,
		files:          fileSigs,
		prompts:        out,
		totalFields:    nf,
		totalOptions:   no,
		totalShadows:   ns,
		err:            joinedErr,
	}
	repoCacheMu.Lock()
	if len(repoCache) >= maxRepoCacheEntries {
		clear(repoCache)
	}
	repoCache[dir] = entry
	repoCacheMu.Unlock()

	return clonePromptsWithCounts(out, nf, no, ns), joinedErr
}

// readConfigPrompts reads the top-level `prompts` list of kaji.yaml, or of paseo.json when kaji.yaml does not declare one, as worktree.Load reads the `worktree` section.
func readConfigPrompts(dir string) ([]promptMeta, string, error) {
	if b, err := os.ReadFile(filepath.Join(dir, "kaji.yaml")); err == nil {
		var doc struct {
			Prompts []promptMeta `yaml:"prompts"`
		}
		if err := yaml.Unmarshal(b, &doc); err != nil {
			return nil, "kaji.yaml", fmt.Errorf("failed to parse kaji.yaml prompts: %w", err)
		}
		if doc.Prompts != nil {
			return doc.Prompts, "kaji.yaml", nil
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "paseo.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "paseo.json", err
	}
	var doc struct {
		Prompts []promptMeta `json:"prompts"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, "paseo.json", fmt.Errorf("failed to parse paseo.json prompts: %w", err)
	}
	return doc.Prompts, "paseo.json", nil
}

type promptFile struct {
	name, source string
	content      []byte
}

// readPromptFiles reads the regular <name>.md files of .kaji/prompts, skipping symlinks (the directory itself included) and files over maxPromptFileBytes, so a checkout cannot point the daemon at files outside it.
func readPromptFiles(dir string) ([]promptFile, []cachedPromptFileSig, error) {
	for _, d := range []string{".kaji", RepoPromptsDir} {
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(d)))
		if err != nil || !info.IsDir() {
			return nil, nil, nil
		}
	}
	root := filepath.Join(dir, filepath.FromSlash(RepoPromptsDir))
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil, err
	}
	var out []promptFile
	var sigs []cachedPromptFileSig
	var errs []error
	for _, e := range entries {
		if len(out) >= maxRepoPromptFiles {
			break
		}
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		fullPath := filepath.Join(root, e.Name())
		source := RepoPromptsDir + "/" + e.Name()
		sigs = append(sigs, cachedPromptFileSig{path: fullPath, sig: lstatSig(fullPath)})
		f, err := os.Open(fullPath)
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(f, maxPromptFileBytes+1))
		f.Close()
		if err != nil {
			continue
		}
		if len(b) > maxPromptFileBytes {
			errs = append(errs, fmt.Errorf("%s is larger than %d bytes", source, maxPromptFileBytes))
			continue
		}
		out = append(out, promptFile{name: strings.TrimSuffix(e.Name(), ".md"), source: source, content: b})
	}
	return out, sigs, errors.Join(errs...)
}

// fileFrontMatter is the front matter FormatFile writes: the prompt's metadata without its name, which is the file name, or its body, which follows.
type fileFrontMatter struct {
	Title            string                 `yaml:"title,omitempty"`
	Description      string                 `yaml:"description,omitempty"`
	Fields           []protocol.PromptField `yaml:"fields,omitempty"`
	Provider         string                 `yaml:"provider,omitempty"`
	Model            string                 `yaml:"model,omitempty"`
	ThinkingOptionID string                 `yaml:"thinkingOptionId,omitempty"`
	ModeID           string                 `yaml:"modeId,omitempty"`
}

// FormatFile writes p as a prompt Markdown file: its metadata as YAML front matter, then its body. ParseFile reads it back.
func FormatFile(p protocol.SavedPrompt) ([]byte, error) {
	fm := fileFrontMatter{Title: p.Title, Description: p.Description, Fields: p.Fields, Provider: p.Provider, Model: p.Model, ThinkingOptionID: p.ThinkingOptionID, ModeID: p.ModeID}
	var b bytes.Buffer
	if fm.Title != "" || fm.Description != "" || len(fm.Fields) > 0 || !p.PromptRunSettings.IsZero() {
		front, err := yaml.Marshal(fm)
		if err != nil {
			return nil, err
		}
		b.WriteString("---\n")
		b.Write(front)
		b.WriteString("---\n")
	}
	b.WriteString(strings.TrimSpace(p.Body))
	b.WriteString("\n")
	return b.Bytes(), nil
}

// ParseFile reads a prompt Markdown file written by FormatFile, or by hand in the same format, as the daemon-scope prompt name.
func ParseFile(name string, content []byte) (protocol.SavedPrompt, error) {
	return parsePromptFile(name, content, protocol.PromptScopeDaemon, "")
}
