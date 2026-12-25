//go:build !js

package metadata

import (
	"encoding/json"
	"io/fs"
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

type projectFileSig struct {
	exists  bool
	mode    fs.FileMode
	size    int64
	modNano int64
}

func statProjectFile(path string) projectFileSig {
	info, err := os.Stat(path)
	if err != nil {
		return projectFileSig{}
	}
	return projectFileSig{exists: true, mode: info.Mode(), size: info.Size(), modNano: info.ModTime().UnixNano()}
}

type cachedProjectInstructions struct {
	paseoSig projectFileSig
	kajiSig  projectFileSig
	ins      ProjectInstructions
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
	paseoPath := filepath.Join(repoRoot, "paseo.json")
	kajiPath := filepath.Join(repoRoot, "kaji.yaml")
	paseoSig := statProjectFile(paseoPath)
	kajiSig := statProjectFile(kajiPath)

	projectInsMu.RLock()
	cached := projectInsCache[repoRoot]
	projectInsMu.RUnlock()
	if cached != nil && cached.paseoSig == paseoSig && cached.kajiSig == kajiSig {
		if cached.ins == nil {
			return nil
		}
		return maps.Clone(cached.ins)
	}

	var result ProjectInstructions
	if paseoSig.exists && !paseoSig.mode.IsDir() && paseoSig.size <= maxProjectConfigBytes {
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
	if result == nil && kajiSig.exists && !kajiSig.mode.IsDir() && kajiSig.size <= maxProjectConfigBytes {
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
		paseoSig: paseoSig,
		kajiSig:  kajiSig,
		ins:      result,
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

// BuildMetadataPrompt renders the contract, the style sections (project overrides replacing defaults), host-wide instructions, the repository's pull request template, and the trailing material.
func BuildMetadataPrompt(o PromptOptions) string {
	blocks := []string{o.Contract}
	hasProjectOverride := false
	for _, s := range o.Styles {
		body := s.Default
		if override := strings.TrimSpace(o.Project[s.Key]); override != "" {
			body = override
			hasProjectOverride = true
		}
		if s.Label != "" {
			body = s.Label + ":\n" + body
		}
		blocks = append(blocks, body)
	}
	if host := strings.TrimSpace(o.HostInstructions); host != "" {
		label := "Additional instructions"
		if hasProjectOverride {
			label = "Additional host instructions (follow these too, unless the style above says otherwise)"
		}
		blocks = append(blocks, label+":\n"+host)
	}
	if tmpl := strings.TrimSpace(o.Template); tmpl != "" {
		blocks = append(blocks, "Pull request template of this repository. Write the body in its structure: keep its headings and checklists, fill in each section from the changes, and drop HTML comments that only explain how to fill it in.\n<pull-request-template>\n"+tmpl+"\n</pull-request-template>")
	}
	blocks = append(blocks, o.After)
	out := strings.Join(blocks, "\n\n")
	if o.Trailing != "" {
		out += "\n\n" + o.Trailing
	}
	return out
}
