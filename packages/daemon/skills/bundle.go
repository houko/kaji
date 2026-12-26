//go:build !js

// Package skills installs the orchestration skills bundled with the daemon (kaji, kaji-handoff, kaji-advisor, ...) into the skill directories coding agent providers read, following Paseo's server/orchestration-skills: a persisted selection, add/update/delete convergence with per-file managed manifests, a backup transaction around destructive saves, and non-destructive auto-update on startup.
package skills

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
	"github.com/yldm-ai/kaji/packages/protocol"
)

//go:embed all:bundle
var embeddedBundle embed.FS

// embeddedBundleFS marks the immutable compile-time embedded bundle so its directory listing,
// frontmatter catalog, and per-file SHA-256 digests can be computed once and reused safely.
type embeddedBundleFS struct {
	fs.FS
}

var (
	embeddedSubOnce sync.Once
	embeddedSubFS   fs.FS

	embeddedDataOnce sync.Once
	embeddedData     struct {
		names     []string
		catalog   []protocol.BundledSkill
		hashes    map[string]skillFiles
		hashSlice []skillFiles
	}
)

// BundleFS returns the embedded skill bundle rooted at the directory that holds one subdirectory per skill.
func BundleFS() fs.FS {
	embeddedSubOnce.Do(func() {
		sub, err := fs.Sub(embeddedBundle, "bundle")
		if err != nil {
			panic(err)
		}
		embeddedSubFS = embeddedBundleFS{FS: sub}
	})
	return embeddedSubFS
}

func loadEmbeddedBundleData(bundle embeddedBundleFS) {
	embeddedDataOnce.Do(func() {
		names := listBundledUncached(bundle.FS)
		cat := make([]protocol.BundledSkill, 0, len(names))
		hashes := make(map[string]skillFiles, len(names))
		hashSlice := make([]skillFiles, len(names))
		for i, name := range names {
			cat = append(cat, protocol.BundledSkill{
				Name:        name,
				Description: frontMatterValue(bundle.FS, path.Join(name, "SKILL.md"), "description"),
			})
			if h, err := hashBundleSkillUncached(bundle.FS, name); err == nil {
				hashes[name] = h
				hashSlice[i] = h
			}
		}
		embeddedData.names = names
		embeddedData.catalog = cat
		embeddedData.hashes = hashes
		embeddedData.hashSlice = hashSlice
	})
}

// skillFiles maps a skill's slash-separated relative file path to its SHA-256 hex digest.
type skillFiles map[string]string

// listBundled returns every skill directory name in the bundle, sorted. The bundle is the catalog, so a skill added in a later release is picked up by an "all" selection with no code change.
func listBundled(bundle fs.FS) []string {
	if eb, ok := bundle.(embeddedBundleFS); ok {
		loadEmbeddedBundleData(eb)
		return append([]string(nil), embeddedData.names...)
	}
	return listBundledUncached(bundle)
}

func listBundledUncached(bundle fs.FS) []string {
	entries, err := fs.ReadDir(bundle, ".")
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

func embeddedBundleHashes(bundle fs.FS) ([]skillFiles, bool) {
	if eb, ok := bundle.(embeddedBundleFS); ok {
		loadEmbeddedBundleData(eb)
		return embeddedData.hashSlice, true
	}
	return nil, false
}

func hashBundleSkill(bundle fs.FS, name string) (skillFiles, error) {
	if eb, ok := bundle.(embeddedBundleFS); ok {
		loadEmbeddedBundleData(eb)
		if h, ok := embeddedData.hashes[name]; ok {
			return h, nil
		}
	}
	return hashBundleSkillUncached(bundle, name)
}

func hashBundleSkillUncached(bundle fs.FS, name string) (skillFiles, error) {
	files := skillFiles{}
	err := fs.WalkDir(bundle, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := fs.ReadFile(bundle, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, name+"/")
		files[rel] = sha256Hex(b)
		return nil
	})
	return files, err
}

// catalog reads each bundled skill's description from its SKILL.md front matter.
func catalog(bundle fs.FS) []protocol.BundledSkill {
	if eb, ok := bundle.(embeddedBundleFS); ok {
		loadEmbeddedBundleData(eb)
		return append([]protocol.BundledSkill(nil), embeddedData.catalog...)
	}
	names := listBundled(bundle)
	out := make([]protocol.BundledSkill, 0, len(names))
	for _, name := range names {
		out = append(out, protocol.BundledSkill{Name: name, Description: frontMatterValue(bundle, path.Join(name, "SKILL.md"), "description")})
	}
	return out
}

func frontMatterValue(bundle fs.FS, file, key string) string {
	b, err := fs.ReadFile(bundle, file)
	if err != nil {
		return ""
	}
	fields, _, _ := frontmatter.Fields(b)
	return fields[key]
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
