//go:build !js

package providers

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// projectRulesLimit bounds the rules read for one directory.
const projectRulesLimit = 64 << 10

// ruleFiles are the files a directory keeps its rules for agents in; the first one found counts, since the others usually only point to it.
var ruleFiles = []string{"AGENTS.md", "CLAUDE.md"}

// projectRules returns the instructions a project keeps for coding agents, from the root of the repository down to cwd, for an agent that does not read them itself.
func projectRules(cwd string) string {
	top := repositoryRoot(cwd)
	rel, err := filepath.Rel(top, cwd)
	if err != nil {
		return ""
	}
	// A repository's own files go to the model service, so a link out of the repository is not followed.
	root, err := os.OpenRoot(top)
	if err != nil {
		return ""
	}
	defer root.Close()

	dirs := []string{"."}
	if rel != "." {
		dir := ""
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			dir = filepath.Join(dir, part)
			dirs = append(dirs, dir)
		}
	}
	var b strings.Builder
	for _, dir := range dirs {
		for _, name := range ruleFiles {
			path := filepath.Join(dir, name)
			text, cut, err := readRules(root, path)
			if err != nil || strings.TrimSpace(text) == "" {
				continue
			}
			if b.Len() == 0 {
				b.WriteString("The project's instructions for coding agents follow. Those of a deeper directory win where they differ.")
			}
			fmt.Fprintf(&b, "\n\n<instructions path=%q>\n%s\n</instructions>", filepath.ToSlash(path), strings.TrimSpace(text))
			if cut {
				fmt.Fprintf(&b, "\nOnly the first %d KB of %s are shown; read the rest of the file.", projectRulesLimit>>10, filepath.ToSlash(path))
			}
			break
		}
	}
	return b.String()
}

func readRules(root *os.Root, path string) (text string, cut bool, err error) {
	// A pipe or device would block the read.
	if info, err := root.Stat(path); err != nil {
		return "", false, err
	} else if !info.Mode().IsRegular() {
		return "", false, fmt.Errorf("%s is not a file", path)
	}
	f, err := root.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, projectRulesLimit+1))
	if err != nil {
		return "", false, err
	}
	if len(data) > projectRulesLimit {
		return strings.ToValidUTF8(string(data[:projectRulesLimit]), ""), true, nil
	}
	return string(data), false, nil
}

// repositoryRoot is the closest directory at or above cwd that holds .git, or cwd itself outside a repository.
func repositoryRoot(cwd string) string {
	for dir := cwd; ; {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return cwd
		}
		dir = parent
	}
}
