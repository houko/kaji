package gitview

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
)

// opSubmodule is the Git write adding, updating, syncing or removing a submodule.
const opSubmodule = "submodule"

// SubmoduleState reports the working state of a Git submodule.
type SubmoduleState int

const (
	SubmoduleClean SubmoduleState = iota
	SubmoduleModified
	SubmoduleUninitialized
	SubmoduleConflict
)

// Submodule describes one submodule configured in a repository.
type Submodule struct {
	Path     string
	Commit   string
	URL      string
	Describe string
	State    SubmoduleState
}

// Submodules lists the repository's submodules with their status and URL
// from .gitmodules. Repositories without submodules return nil, nil.
func (g Git) Submodules(path string) ([]Submodule, error) {
	top, err := g.Top(path)
	if err != nil {
		return nil, err
	}
	if _, err := g.stat(g.join(top, ".gitmodules")); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	urls := g.submoduleURLs(top)
	out, err := g.output(readTimeout, top, "--no-optional-locks", "submodule", "status")
	if err != nil {
		return nil, err
	}
	return parseSubmoduleStatus(string(out), urls), nil
}

// submoduleURLs maps each submodule path in top/.gitmodules to its URL.
func (g Git) submoduleURLs(top string) map[string]string {
	gm := g.join(top, ".gitmodules")
	if _, err := g.stat(gm); err != nil {
		return nil
	}
	out, err := g.Run(top, "config", "--file", gm, "--get-regexp", `^submodule\..*\.(path|url)$`)
	if err != nil || out == "" {
		return nil
	}
	return parseGitmodulesConfig(out)
}

// parseGitmodulesConfig parses `git config --file .gitmodules --get-regexp`
// output into a map from submodule path to URL.
func parseGitmodulesConfig(out string) map[string]string {
	paths := map[string]string{}
	urls := map[string]string{}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\r\n")
		key, val, ok := strings.Cut(line, " ")
		if !ok || !strings.HasPrefix(key, "submodule.") {
			continue
		}
		rest := strings.TrimPrefix(key, "submodule.")
		dot := strings.LastIndex(rest, ".")
		if dot <= 0 {
			continue
		}
		name, field := rest[:dot], rest[dot+1:]
		switch field {
		case "path":
			paths[name] = val
		case "url":
			urls[name] = val
		}
	}
	byPath := map[string]string{}
	for name, p := range paths {
		if u, ok := urls[name]; ok {
			byPath[p] = u
		}
	}
	return byPath
}

// parseSubmoduleStatus parses the output of `git submodule status`,
// attaching URLs from urls keyed by submodule path.
func parseSubmoduleStatus(out string, urls map[string]string) []Submodule {
	var list []Submodule
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\r\n")
		if len(line) < 2 {
			continue
		}
		var state SubmoduleState
		switch line[0] {
		case '-':
			state = SubmoduleUninitialized
		case '+':
			state = SubmoduleModified
		case 'U':
			state = SubmoduleConflict
		case ' ':
			state = SubmoduleClean
		default:
			continue
		}
		rest := strings.TrimSpace(line[1:])
		commit, tail, ok := strings.Cut(rest, " ")
		if !ok || commit == "" || tail == "" {
			continue
		}
		relPath, desc := tail, ""
		if idx := strings.LastIndex(tail, " ("); idx > 0 && strings.HasSuffix(tail, ")") {
			relPath = tail[:idx]
			desc = strings.TrimSuffix(tail[idx+2:], ")")
		}
		list = append(list, Submodule{
			Path:     relPath,
			Commit:   commit,
			URL:      urls[relPath],
			Describe: desc,
			State:    state,
		})
	}
	slices.SortFunc(list, func(a, b Submodule) int { return strings.Compare(a.Path, b.Path) })
	return list
}

// SubmoduleInit initializes one submodule (or all when relPath is empty).
func (g Git) SubmoduleInit(path, relPath string) error {
	args := []string{"submodule", "init"}
	if relPath != "" {
		args = append(args, "--", relPath)
	}
	_, err := g.runFor(networkTimeout, path, args...)
	return err
}

// SubmoduleUpdate runs `git submodule update --init --recursive` for
// relPath, or all submodules when relPath is empty.
func (g Git) SubmoduleUpdate(path, relPath string) error {
	args := []string{"submodule", "update", "--init", "--recursive"}
	if relPath != "" {
		args = append(args, "--", relPath)
	}
	return g.network(path, args...)
}

// SubmoduleSync synchronizes submodule URLs from .gitmodules for relPath,
// or all submodules when relPath is empty.
func (g Git) SubmoduleSync(path, relPath string) error {
	args := []string{"submodule", "sync"}
	if relPath != "" {
		args = append(args, "--", relPath)
	}
	_, err := g.Run(path, args...)
	return err
}

// SubmoduleAdd clones and registers url as a submodule at relPath (or Git's
// default directory name when relPath is empty).
func (g Git) SubmoduleAdd(path, url, relPath string) error {
	args := []string{"submodule", "add", "--", url}
	if strings.TrimSpace(relPath) != "" {
		args = append(args, strings.TrimSpace(relPath))
	}
	return g.network(path, args...)
}

// SubmoduleRemove deinitializes and removes the submodule at relPath.
func (g Git) SubmoduleRemove(path, relPath string) error {
	if _, err := g.Run(path, "submodule", "deinit", "-f", "--", relPath); err != nil {
		return err
	}
	_, err := g.Run(path, "rm", "-f", "--", relPath)
	return err
}
