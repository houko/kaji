//go:build !js

package autoreview

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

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

func hasFoldSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

func isCredentialExt(s string) bool {
	return hasFoldSuffix(s, ".pem") ||
		hasFoldSuffix(s, ".p12") ||
		hasFoldSuffix(s, ".pfx") ||
		hasFoldSuffix(s, ".key") ||
		hasFoldSuffix(s, ".keychain") ||
		hasFoldSuffix(s, ".keychain-db")
}

// matchesCredentialPath checks the same credential, key and secret path rules as Cindy's
// sensitive-credential-paths.ts in a single zero-allocation scan over slash-separated segments.
func matchesCredentialPath(cand string) bool {
	if cand == "" {
		return false
	}
	s := cand
	if filepath.Separator != '/' {
		s = filepath.ToSlash(cand)
	}
	// Rule 10: \.(?:pem|p12|pfx|key|keychain|keychain-db)$ (case-insensitive)
	if isCredentialExt(s) {
		return true
	}
	// Rule 11: ^/proc/[^/]+/environ$ (exact case-sensitive)
	if len(s) > len("/proc//environ")-1 && strings.HasPrefix(s, "/proc/") && strings.HasSuffix(s, "/environ") {
		mid := s[len("/proc/") : len(s)-len("/environ")]
		if len(mid) > 0 && strings.IndexByte(mid, '/') < 0 {
			return true
		}
	}

	var prev string
	prevHadSlash := false
	segStart := 0
	for {
		slash := strings.IndexByte(s[segStart:], '/')
		last := slash < 0
		var seg string
		if last {
			seg = s[segStart:]
		} else {
			seg = s[segStart : segStart+slash]
		}
		hadSlash := segStart > 0
		if seg != "" {
			c0 := seg[0]
			switch c0 {
			case '.':
				// Rule 2: (?:^|/)\.(?:ssh|aws|gnupg|kube|docker|azure)(?:/|$)
				if strings.EqualFold(seg, ".ssh") ||
					strings.EqualFold(seg, ".aws") ||
					strings.EqualFold(seg, ".gnupg") ||
					strings.EqualFold(seg, ".kube") ||
					strings.EqualFold(seg, ".docker") ||
					strings.EqualFold(seg, ".azure") {
					return true
				}
				if last {
					// Rule 1: (?:^|/)\.env(?:\.[^/]+)?$
					if strings.EqualFold(seg, ".env") || (len(seg) > 5 && strings.EqualFold(seg[:5], ".env.")) {
						return true
					}
					// Rule 3: (?:^|/)\.(?:netrc|npmrc|pgpass|pypirc|git-credentials)$
					if strings.EqualFold(seg, ".netrc") ||
						strings.EqualFold(seg, ".npmrc") ||
						strings.EqualFold(seg, ".pgpass") ||
						strings.EqualFold(seg, ".pypirc") ||
						strings.EqualFold(seg, ".git-credentials") {
						return true
					}
					// Rule 7: (?:^|/)(?:\.claude|\.codex)/\.credentials\.json$
					if strings.EqualFold(seg, ".credentials.json") && (strings.EqualFold(prev, ".claude") || strings.EqualFold(prev, ".codex")) {
						return true
					}
				}
			case 'c', 'C':
				if last {
					// Rule 6: (?:^|/)credentials\.json$
					if strings.EqualFold(seg, "credentials.json") {
						return true
					}
					// Rule 4: /\.cargo/credentials(?:\.toml)?$
					if prevHadSlash && strings.EqualFold(prev, ".cargo") && (strings.EqualFold(seg, "credentials") || strings.EqualFold(seg, "credentials.toml")) {
						return true
					}
				}
			case 'a', 'A':
				if last {
					// Rule 6: (?:^|/)application_default_credentials\.json$
					if strings.EqualFold(seg, "application_default_credentials.json") {
						return true
					}
					// Rule 7: (?:^|/)(?:\.claude|\.codex)/auth\.json$
					if strings.EqualFold(seg, "auth.json") && (strings.EqualFold(prev, ".claude") || strings.EqualFold(prev, ".codex")) {
						return true
					}
				}
			case 'i', 'I':
				if last {
					// Rule 9: (?:^|/)id_(?:rsa|ed25519|ecdsa|dsa)$
					if strings.EqualFold(seg, "id_rsa") ||
						strings.EqualFold(seg, "id_ed25519") ||
						strings.EqualFold(seg, "id_ecdsa") ||
						strings.EqualFold(seg, "id_dsa") {
						return true
					}
				}
			case 'k', 'K':
				// Rule 8: /Library/Keychains(?:/|$)
				if prevHadSlash && strings.EqualFold(prev, "Library") && strings.EqualFold(seg, "Keychains") {
					return true
				}
			case 'g', 'G', 'h', 'H', 'o', 'O':
				// Rule 5: /\.config/(?:gh|hub|glab|op|gcloud)(?:/|$)
				if prevHadSlash && strings.EqualFold(prev, ".config") &&
					(strings.EqualFold(seg, "gh") ||
						strings.EqualFold(seg, "hub") ||
						strings.EqualFold(seg, "glab") ||
						strings.EqualFold(seg, "op") ||
						strings.EqualFold(seg, "gcloud")) {
					return true
				}
			}
		}
		if last {
			break
		}
		prev = seg
		prevHadSlash = hadSlash
		segStart += slash + 1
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
	cleanP := cleanPathFast(p)
	if matchesProtectedPrefix(cleanP) {
		return true
	}
	if real != p {
		cleanReal := cleanPathFast(real)
		if matchesProtectedPrefix(cleanReal) {
			return true
		}
	}
	return false
}

func matchesProtectedPrefix(cleanP string) bool {
	if len(cleanP) < 2 || cleanP[0] != '/' {
		for _, prefix := range protectedSystemPrefixes {
			if pathWithin(prefix, cleanP) {
				return true
			}
		}
		return false
	}
	c1 := cleanP[1]
	if c1 >= 'A' && c1 <= 'Z' {
		c1 += 'a' - 'A'
	}
	for _, prefix := range protectedSystemPrefixes {
		pc1 := prefix[1]
		if pc1 >= 'A' && pc1 <= 'Z' {
			pc1 += 'a' - 'A'
		}
		if pc1 != c1 {
			continue
		}
		if pathWithinCleanAbs(prefix, cleanP) {
			return true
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
		s := rel
		if filepath.Separator != '/' {
			s = filepath.ToSlash(rel)
		}
		for len(s) > 0 {
			var part string
			last := false
			if i := strings.IndexByte(s, '/'); i >= 0 {
				part, s = s[:i], s[i+1:]
			} else {
				part, s, last = s, "", true
			}
			if len(part) == 0 {
				continue
			}
			c0 := part[0]
			if c0 != '.' && c0 != 'o' && c0 != 'O' {
				continue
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

// cleanPathFast returns filepath.Clean(p) without allocating when p is already a clean absolute Unix path.
func cleanPathFast(p string) string {
	if filepath.Separator == '/' && len(p) > 0 && p[0] == '/' {
		if len(p) == 1 {
			return p
		}
		if p[len(p)-1] != '/' {
			clean := true
			for i := 1; i < len(p); i++ {
				if p[i] == '/' && p[i-1] == '/' {
					clean = false
					break
				}
				if p[i] == '.' && p[i-1] == '/' {
					if i+1 == len(p) || p[i+1] == '/' || (p[i+1] == '.' && (i+2 == len(p) || p[i+2] == '/')) {
						clean = false
						break
					}
				}
			}
			if clean {
				return p
			}
		}
	}
	return filepath.Clean(p)
}

// resolvePath resolves symlinks in the longest existing prefix of an absolute path and re-appends the rest, so a path to a file that does not exist yet still follows a symlinked directory out of the workspace.
func resolvePath(p string) string {
	p = cleanPathFast(p)
	return resolvePathPlatform(p)
}

func resolvePathFallback(p string) string {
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
	return pathWithinCleanAbs(cleanPathFast(root), cleanPathFast(p))
}

func pathWithinCleanAbs(root, p string) bool {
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
