//go:build !js

package metadata

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

// StyleKey names one kind of metadata whose default style a project can replace.
type StyleKey string

const (
	StyleTitle         StyleKey = "title"
	StyleBranchName    StyleKey = "branchName"
	StyleCommitMessage StyleKey = "commitMessage"
	StylePullRequest   StyleKey = "pullRequest"
)

// maxProjectConfigBytes bounds the project config read, matching Paseo's MAX_PASEO_CONFIG_BYTES.
const maxProjectConfigBytes = 256 * 1024

const maxProjectInstructionsCache = 256

type cachedProjectInstructions struct {
	paseoPath string
	kajiPath  string
	paseoSig  projectFileSig
	kajiSig   projectFileSig
	ins       ProjectInstructions
}

var (
	projectInsMu    sync.RWMutex
	projectInsCache = make(map[string]*cachedProjectInstructions, 16)
)

// ProjectInstructions holds per-project style overrides keyed by metadata kind.
type ProjectInstructions map[StyleKey]string

type projectMetadataSection struct {
	Instructions string `json:"instructions" yaml:"instructions"`
}

type projectMetadataConfig struct {
	Title         *projectMetadataSection `json:"title" yaml:"title"`
	BranchName    *projectMetadataSection `json:"branchName" yaml:"branchName"`
	CommitMessage *projectMetadataSection `json:"commitMessage" yaml:"commitMessage"`
	PullRequest   *projectMetadataSection `json:"pullRequest" yaml:"pullRequest"`
}

func (c projectMetadataConfig) toInstructions() ProjectInstructions {
	out := ProjectInstructions{}
	set := func(k StyleKey, s *projectMetadataSection) {
		if s != nil && strings.TrimSpace(s.Instructions) != "" {
			out[k] = strings.TrimSpace(s.Instructions)
		}
	}
	set(StyleTitle, c.Title)
	set(StyleBranchName, c.BranchName)
	set(StyleCommitMessage, c.CommitMessage)
	set(StylePullRequest, c.PullRequest)
	return out
}

// ReadProjectInstructions reads metadataGeneration.<kind>.instructions from paseo.json at the repository root, falling back to the same keys in kaji.yaml. Missing or malformed files yield no overrides.
func ReadProjectInstructions(repoRoot string) ProjectInstructions {
	if repoRoot == "" {
		return nil
	}
	projectInsMu.RLock()
	cached := projectInsCache[repoRoot]
	projectInsMu.RUnlock()

	var paseoPath, kajiPath string
	if cached != nil {
		paseoPath = cached.paseoPath
		kajiPath = cached.kajiPath
	} else {
		paseoPath = filepath.Join(repoRoot, "paseo.json")
		kajiPath = filepath.Join(repoRoot, "kaji.yaml")
	}
	paseoSig := statProjectFile(paseoPath)
	kajiSig := statProjectFile(kajiPath)

	if cached != nil && cached.paseoSig == paseoSig && cached.kajiSig == kajiSig {
		if cached.ins == nil {
			return nil
		}
		return maps.Clone(cached.ins)
	}

	var result ProjectInstructions
	if paseoSig.exists && !paseoSig.isDir && paseoSig.size <= maxProjectConfigBytes {
		if b, err := os.ReadFile(paseoPath); err == nil {
			var cfg struct {
				MetadataGeneration projectMetadataConfig `json:"metadataGeneration"`
			}
			if json.Unmarshal(b, &cfg) == nil {
				if ins := cfg.MetadataGeneration.toInstructions(); len(ins) > 0 {
					result = ins
				}
			}
		}
	}
	if result == nil && kajiSig.exists && !kajiSig.isDir && kajiSig.size <= maxProjectConfigBytes {
		if b, err := os.ReadFile(kajiPath); err == nil {
			var cfg struct {
				MetadataGeneration projectMetadataConfig `yaml:"metadataGeneration"`
			}
			if yaml.Unmarshal(b, &cfg) == nil {
				if ins := cfg.MetadataGeneration.toInstructions(); len(ins) > 0 {
					result = ins
				}
			}
		}
	}

	entry := &cachedProjectInstructions{
		paseoPath: paseoPath,
		kajiPath:  kajiPath,
		paseoSig:  paseoSig,
		kajiSig:   kajiSig,
		ins:       result,
	}
	projectInsMu.Lock()
	if len(projectInsCache) >= maxProjectInstructionsCache {
		clear(projectInsCache)
	}
	projectInsCache[repoRoot] = entry
	projectInsMu.Unlock()

	if result == nil {
		return nil
	}
	return maps.Clone(result)
}

// StyleSection is the default guidance for one kind of metadata. A project override replaces it wholesale so the two never conflict.
type StyleSection struct {
	Key     StyleKey
	Label   string
	Default string
}

// PromptOptions assembles a metadata prompt. Contract carries what to produce and the correctness rules, which are never overridable; After and Trailing follow the style blocks.
type PromptOptions struct {
	Contract         string
	Styles           []StyleSection
	After            string
	Trailing         string
	HostInstructions string
	Project          ProjectInstructions
	// Template is the repository's pull request template, which the generated body fills in.
	Template string
}

const (
	hostInstructionsDefaultLabel  = "Additional instructions"
	hostInstructionsOverrideLabel = "Additional host instructions (follow these too, unless the style above says otherwise)"
	prTemplatePrefix              = "Pull request template of this repository. Write the body in its structure: keep its headings and checklists, fill in each section from the changes, and drop HTML comments that only explain how to fill it in.\n<pull-request-template>\n"
	prTemplateSuffix              = "\n</pull-request-template>"
)

// BuildMetadataPrompt renders the contract, the style sections (project overrides replacing defaults), host-wide instructions, the repository's pull request template, and the trailing material.
func BuildMetadataPrompt(o PromptOptions) string {
	return buildMetadataPrompt(o, len(o.Trailing), func(b *strings.Builder) {
		b.WriteString(o.Trailing)
	})
}

func buildMetadataPrompt(o PromptOptions, trailingLen int, writeTrailing func(*strings.Builder)) string {
	total := len(o.Contract) + 2 + len(o.After)
	hasProjectOverride := false
	for i := range o.Styles {
		s := &o.Styles[i]
		body := s.Default
		if len(o.Project) > 0 {
			if override := strings.TrimSpace(o.Project[s.Key]); override != "" {
				body = override
				hasProjectOverride = true
			}
		}
		total += 2 + len(body)
		if s.Label != "" {
			total += len(s.Label) + 2
		}
	}
	host := strings.TrimSpace(o.HostInstructions)
	var hostLabel string
	if host != "" {
		hostLabel = hostInstructionsDefaultLabel
		if hasProjectOverride {
			hostLabel = hostInstructionsOverrideLabel
		}
		total += 2 + len(hostLabel) + 2 + len(host)
	}
	tmpl := strings.TrimSpace(o.Template)
	if tmpl != "" {
		total += 2 + len(prTemplatePrefix) + len(tmpl) + len(prTemplateSuffix)
	}
	if trailingLen > 0 {
		total += 2 + trailingLen
	}

	var b strings.Builder
	b.Grow(total)
	b.WriteString(o.Contract)
	for i := range o.Styles {
		s := &o.Styles[i]
		body := s.Default
		if len(o.Project) > 0 {
			if override := strings.TrimSpace(o.Project[s.Key]); override != "" {
				body = override
			}
		}
		b.WriteString("\n\n")
		if s.Label != "" {
			b.WriteString(s.Label)
			b.WriteString(":\n")
		}
		b.WriteString(body)
	}
	if host != "" {
		b.WriteString("\n\n")
		b.WriteString(hostLabel)
		b.WriteString(":\n")
		b.WriteString(host)
	}
	if tmpl != "" {
		b.WriteString("\n\n")
		b.WriteString(prTemplatePrefix)
		b.WriteString(tmpl)
		b.WriteString(prTemplateSuffix)
	}
	b.WriteString("\n\n")
	b.WriteString(o.After)
	if trailingLen > 0 {
		b.WriteString("\n\n")
		writeTrailing(&b)
	}
	return b.String()
}
