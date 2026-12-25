//go:build !js

package autoreview

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// credentialPathPatterns match paths that hold credentials or keys: dotenv files, SSH/cloud/container credential directories, token files, keychains and private key files (Cindy's sensitive-credential-paths.ts). They are matched against the slash-separated path.
var credentialPathPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:^|/)\.env(?:\.[^/]+)?$`),
	regexp.MustCompile(`(?i)(?:^|/)\.(?:ssh|aws|gnupg|kube|docker|azure)(?:/|$)`),
	regexp.MustCompile(`(?i)(?:^|/)\.(?:netrc|npmrc|pgpass|pypirc|git-credentials)$`),
	regexp.MustCompile(`(?i)/\.cargo/credentials(?:\.toml)?$`),
	regexp.MustCompile(`(?i)/\.config/(?:gh|hub|glab|op|gcloud)(?:/|$)`),
	regexp.MustCompile(`(?i)(?:^|/)(?:credentials\.json|application_default_credentials\.json)$`),
	regexp.MustCompile(`(?i)(?:^|/)(?:\.claude|\.codex)/(?:\.credentials\.json|auth\.json)$`),
	regexp.MustCompile(`(?i)/Library/Keychains(?:/|$)`),
	regexp.MustCompile(`(?i)(?:^|/)id_(?:rsa|ed25519|ecdsa|dsa)$`),
	regexp.MustCompile(`(?i)\.(?:pem|p12|pfx|key|keychain|keychain-db)$`),
	regexp.MustCompile(`^/proc/[^/]+/environ$`),
}

// protectedSystemPrefixes are system directories a write to is a high-impact, host-level change (Cindy's SYSTEM_WRITE_PATH_PATTERNS); /usr/local is deliberately left out because it is the local package prefix.
var protectedSystemPrefixes = []string{
	"/etc", "/private/etc", "/System", "/Library", "/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/lib", "/usr/libexec", "/usr/share", "/usr/include",
	"/boot", "/dev", "/proc", "/sys", "/root", "/lib", "/lib32", "/lib64", "/var/db", "/private/var/db",
}

// agentConfigDirs and agentConfigFiles hold configuration that agents, editors and shells act on by themselves: a workspace .claude/settings.local.json allow rule makes Claude Code run a tool without asking Kaji, hooks and MCP server entries run commands, and direnv runs .envrc on entering the directory. A write there would switch off the review of later actions, so it is never approved statically.
var (
	agentConfigDirs  = map[string]bool{".claude": true, ".codex": true, ".opencode": true, ".gemini": true, ".cursor": true, ".vscode": true, ".zed": true, ".husky": true}
	agentConfigFiles = map[string]bool{".mcp.json": true, "opencode.json": true, "opencode.jsonc": true, ".envrc": true}
)

// safeDevices are pseudo-devices a redirect may target without writing anything.
var safeDevices = map[string]bool{"/dev/null": true, "/dev/zero": true, "/dev/stdout": true, "/dev/stderr": true, "/dev/tty": true}

// isCredentialPath reports whether p, or the file a symlink at p resolves to, holds credentials.
func isCredentialPath(p string) bool {
	return isCredentialPathResolved(p, resolvePath(p))
}

func isCredentialPathResolved(p, real string) bool {
	if matchesCredentialPath(p) {
		return true
	}
	if real != p && matchesCredentialPath(real) {
		return true
	}
	return false
}

func matchesCredentialPath(cand string) bool {
	slashed := filepath.ToSlash(cand)
	for _, re := range credentialPathPatterns {
		if re.MatchString(slashed) {
			return true
		}
	}
	return false
}

// isProtectedSystemPath reports whether an absolute path, before or after resolving symlinks, lies in a system directory.
func isProtectedSystemPath(p string) bool {
	if safeDevices[p] {
		return false
	}
	return isProtectedSystemPathResolved(p, resolvePath(p))
}

func isProtectedSystemPathResolved(p, real string) bool {
	if safeDevices[p] {
		return false
	}
	for _, prefix := range protectedSystemPrefixes {
		if pathWithin(prefix, p) {
			return true
		}
	}
	if real != p {
		for _, prefix := range protectedSystemPrefixes {
			if pathWithin(prefix, real) {
				return true
			}
		}
	}
	return false
}

func resolveRoots(roots []string) []string {
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		if r != "" {
			out = append(out, resolvePath(r))
		}
	}
	return out
}

// isAgentConfigPath reports whether p is an agent, editor or shell hook configuration file, or lies in such a directory, below the root that contains it; both sides are resolved through symlinks, and a root that itself lies in such a directory (an agent's own worktree under .claude) does not count.
func isAgentConfigPath(p string, roots []string) bool {
	return isAgentConfigPathResolved(resolvePath(p), resolveRoots(roots))
}

func isAgentConfigPathResolved(real string, resolvedRoots []string) bool {
	for _, root := range resolvedRoots {
		if !pathWithin(root, real) {
			continue
		}
		if len(real) == len(root) {
			continue
		}
		rel := real[len(root):]
		if len(rel) > 0 && rel[0] == filepath.Separator {
			rel = rel[1:]
		}
		if rel == "" {
			continue
		}
		s := filepath.ToSlash(rel)
		for len(s) > 0 {
			var part string
			last := false
			if i := strings.IndexByte(s, '/'); i >= 0 {
				part, s = s[:i], s[i+1:]
			} else {
				part, s, last = s, "", true
			}
			lower := strings.ToLower(part)
			if last && agentConfigFiles[lower] {
				return true
			}
			if agentConfigDirs[lower] {
				return true
			}
		}
	}
	return false
}

// absPath makes p absolute against cwd, expanding a leading ~ to the home directory.
func absPath(p, cwd string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p)
}

// resolvePath resolves symlinks in the longest existing prefix of an absolute path and re-appends the rest, so a path to a file that does not exist yet still follows a symlinked directory out of the workspace.
func resolvePath(p string) string {
	p = filepath.Clean(p)
	rest := ""
	cur := p
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			if rest == "" {
				return resolved
			}
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		if rest == "" {
			rest = filepath.Base(cur)
		} else {
			rest = filepath.Join(filepath.Base(cur), rest)
		}
		cur = parent
	}
}

// insideRoots reports whether the real location of p lies inside one of roots. Both sides are resolved through symlinks, so a symlink inside the workspace that points elsewhere does not count as inside.
func insideRoots(p string, roots []string) bool {
	return insideResolvedRoots(resolvePath(p), resolveRoots(roots))
}

func insideResolvedRoots(real string, resolvedRoots []string) bool {
	for _, root := range resolvedRoots {
		if pathWithin(root, real) {
			return true
		}
	}
	return false
}

// pathWithin reports whether p is root or below it.
func pathWithin(root, p string) bool {
	if root == "" || p == "" {
		return false
	}
	if !filepath.IsAbs(root) || !filepath.IsAbs(p) {
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			root, p = strings.ToLower(root), strings.ToLower(p)
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return false
		}
		return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
	}
	root = filepath.Clean(root)
	p = filepath.Clean(p)
	if len(p) < len(root) {
		return false
	}
	if root[len(root)-1] != filepath.Separator && len(p) > len(root) && p[len(root)] != filepath.Separator {
		return false
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(p[:len(root)], root)
	}
	return p[:len(root)] == root
}

// isRoot reports whether p is exactly one of roots, after resolving symlinks.
func isRoot(p string, roots []string) bool {
	real := resolvePath(p)
	for _, r := range roots {
		if r != "" && pathWithin(resolvePath(r), real) && pathWithin(real, resolvePath(r)) {
			return true
		}
	}
	return false
}
