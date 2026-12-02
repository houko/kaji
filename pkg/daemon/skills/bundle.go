//go:build !js

// Package skills installs the orchestration skills bundled with the daemon (kaji, kaji-handoff, kaji-advisor, ...) into the skill directories coding agent providers read, following Paseo's server/orchestration-skills: a persisted selection, add/update/delete convergence with per-file managed manifests, a backup transaction around destructive saves, and non-destructive auto-update on startup.
package skills

import (
	"bufio"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

//go:embed all:bundle
var embeddedBundle embed.FS

// BundleFS returns the embedded skill bundle rooted at the directory that holds one subdirectory per skill.
func BundleFS() fs.FS {
	sub, err := fs.Sub(embeddedBundle, "bundle")
	if err != nil {
		panic(err)
	}
	return sub
}

// skillFiles maps a skill's slash-separated relative file path to its SHA-256 hex digest.
type skillFiles map[string]string

// listBundled returns every skill directory name in the bundle, sorted. The bundle is the catalog, so a skill added in a later release is picked up by an "all" selection with no code change.
func listBundled(bundle fs.FS) []string {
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

func hashBundleSkill(bundle fs.FS, name string) (skillFiles, error) {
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
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	inFront := false
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "---" {
			if inFront {
				return ""
			}
			inFront = true
			continue
		}
		if !inFront {
			return ""
		}
		if v, ok := strings.CutPrefix(line, key+":"); ok {
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return ""
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
