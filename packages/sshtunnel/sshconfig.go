package sshtunnel

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

// maxIncludeDepth matches OpenSSH's READCONF_MAX_DEPTH.
const maxIncludeDepth = 16

// ConfigHost is one concrete Host alias of the user's OpenSSH config (Cindy sshConfig.ts readSshConfigDetailed). HostName, User and Port are what `ssh -G` resolves for the alias, so wildcard Host blocks, Match blocks and Include apply exactly as when Kaji connects; a value equal to ssh's own default (the alias itself, the local user, port 22) is left empty.
type ConfigHost struct {
	Alias    string `json:"alias"`
	HostName string `json:"hostName,omitempty"`
	User     string `json:"user,omitempty"`
	Port     int    `json:"port,omitempty"`
}

// ConfigDiagnostic explains a part of the config that alias discovery could not evaluate (an Include inside a Host or Match block, or one nested too deep).
type ConfigDiagnostic struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Message string `json:"message"`
}

func (d ConfigDiagnostic) String() string {
	return fmt.Sprintf("%s:%d: %s", d.File, d.Line, d.Message)
}

// ConfigHosts is the result of reading an OpenSSH config tree.
type ConfigHosts struct {
	Hosts       []ConfigHost       `json:"hosts"`
	Diagnostics []ConfigDiagnostic `json:"diagnostics,omitempty"`
}

// ReadUserConfigHosts lists the Host aliases of ~/.ssh/config, following Include, resolved through ssh exactly as Kaji's connections are (user and system config); a missing config yields an empty list.
func ReadUserConfigHosts() (ConfigHosts, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return ConfigHosts{}, err
	}
	return readConfigHosts(filepath.Join(home, ".ssh", "config"), home, "")
}

// ReadConfigHosts lists the concrete Host aliases of the config at path and resolves them with `ssh -G -F path`. Relative Include paths resolve against home/.ssh, as for a user config; wildcard and negated patterns are skipped.
func ReadConfigHosts(path, home string) (ConfigHosts, error) {
	return readConfigHosts(path, home, path)
}

type sshConfigCacheKey struct {
	path       string
	home       string
	configFile string
}

type watchedStat struct {
	path    string
	exists  bool
	modTime time.Time
	size    int64
}

type sshConfigCacheEntry struct {
	pathEnv   string
	localUser string
	watched   []watchedStat
	result    ConfigHosts
}

var (
	sshConfigCacheMu sync.Mutex
	sshConfigCache   = make(map[sshConfigCacheKey]*sshConfigCacheEntry)
)

func statSnapshot(p string) watchedStat {
	fi, err := os.Stat(p)
	if err != nil {
		return watchedStat{path: p, exists: false}
	}
	return watchedStat{path: p, exists: true, modTime: fi.ModTime(), size: fi.Size()}
}

func watchedUnchanged(watched []watchedStat) bool {
	for _, w := range watched {
		cur := statSnapshot(w.path)
		if cur.exists != w.exists || cur.size != w.size || !cur.modTime.Equal(w.modTime) {
			return false
		}
	}
	return true
}

func cloneConfigHosts(c ConfigHosts) ConfigHosts {
	return ConfigHosts{
		Hosts:       slices.Clone(c.Hosts),
		Diagnostics: slices.Clone(c.Diagnostics),
	}
}

// readConfigHosts enumerates the aliases of the config at path and resolves each through `ssh -G`, passing -F configFile when it is set. ssh cannot list aliases, so the enumeration reads Host lines itself; every value comes from ssh.
func readConfigHosts(path, home, configFile string) (ConfigHosts, error) {
	pathEnv := os.Getenv("PATH")
	local := localUserName()
	key := sshConfigCacheKey{path: path, home: home, configFile: configFile}

	sshConfigCacheMu.Lock()
	cached := sshConfigCache[key]
	sshConfigCacheMu.Unlock()
	if cached != nil && cached.pathEnv == pathEnv && cached.localUser == local && watchedUnchanged(cached.watched) {
		return cloneConfigHosts(cached.result), nil
	}

	r := &configReader{home: home, seen: make(map[string]bool), known: make(map[string]bool), watchedSeen: make(map[string]bool)}
	if configFile == "" {
		r.watch("/etc/ssh/ssh_config")
	}
	r.watch(path)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return ConfigHosts{}, nil
	}
	if err := r.readFile(path, 0, true); err != nil {
		return ConfigHosts{}, err
	}
	out := ConfigHosts{Hosts: make([]ConfigHost, len(r.order)), Diagnostics: r.diags}
	ctx, cancel := context.WithTimeout(context.Background(), sshResolveTimeout)
	defer cancel()
	bin, lookErr := exec.LookPath("ssh")
	var g errgroup.Group
	g.SetLimit(sshResolveParallelism)
	for i, alias := range r.order {
		out.Hosts[i] = ConfigHost{Alias: alias}
		if lookErr != nil {
			continue
		}
		g.Go(func() error {
			if h, err := resolveConfigHost(ctx, bin, configFile, alias, local); err == nil {
				out.Hosts[i] = h
			}
			return nil
		})
	}
	_ = g.Wait()

	sshConfigCacheMu.Lock()
	if len(sshConfigCache) > 64 {
		clear(sshConfigCache)
	}
	sshConfigCache[key] = &sshConfigCacheEntry{
		pathEnv:   pathEnv,
		localUser: local,
		watched:   r.watched,
		result:    cloneConfigHosts(out),
	}
	sshConfigCacheMu.Unlock()
	return out, nil
}

const (
	// sshResolveTimeout bounds resolving every alias; `ssh -G` only reads config files, but a Match exec in the config runs its command.
	sshResolveTimeout     = 15 * time.Second
	sshResolveParallelism = 8
)

// resolveConfigHost runs `ssh -G` for alias and keeps HostName, User and Port where they differ from ssh's defaults (the alias, localUser, 22).
func resolveConfigHost(ctx context.Context, bin, configFile, alias, localUser string) (ConfigHost, error) {
	args := []string{"-G"}
	if configFile != "" {
		args = append(args, "-F", configFile)
	}
	// "--" keeps an alias that starts with "-" from being read as an option.
	args = append(args, "--", alias)
	out, err := exec.CommandContext(ctx, bin, args...).Output()
	if err != nil {
		return ConfigHost{}, err
	}
	h := parseSSHG(out)
	h.Alias = alias
	if strings.EqualFold(h.HostName, alias) {
		h.HostName = ""
	}
	if h.User == localUser {
		h.User = ""
	}
	if h.Port == 22 {
		h.Port = 0
	}
	return h, nil
}

// parseSSHG reads the hostname, user and port of `ssh -G` output, one lowercase "keyword value" pair per line.
func parseSSHG(out []byte) ConfigHost {
	var h ConfigHost
	for len(out) > 0 {
		var line []byte
		if nl := bytes.IndexByte(out, '\n'); nl >= 0 {
			line = out[:nl]
			out = out[nl+1:]
		} else {
			line = out
			out = nil
		}
		line = bytes.TrimSpace(line)
		if len(line) < 6 {
			continue
		}
		switch line[0] {
		case 'h':
			if bytes.HasPrefix(line, []byte("hostname ")) {
				h.HostName = string(bytes.TrimSpace(line[9:]))
			}
		case 'u':
			if bytes.HasPrefix(line, []byte("user ")) {
				h.User = string(bytes.TrimSpace(line[5:]))
			}
		case 'p':
			if bytes.HasPrefix(line, []byte("port ")) {
				val := bytes.TrimSpace(line[5:])
				if n, ok := parsePortBytes(val); ok {
					h.Port = n
				}
			}
		}
	}
	return h
}

func parsePortBytes(b []byte) (int, bool) {
	if len(b) == 0 || len(b) > 5 {
		return 0, false
	}
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if n <= 0 || n > 65535 {
		return 0, false
	}
	return n, true
}

var (
	localUserOnce sync.Once
	localUserVal  string
)

// localUserName is the account ssh falls back to when no User applies; Windows names carry a DOMAIN\ prefix that ssh drops.
func localUserName() string {
	localUserOnce.Do(func() {
		u, err := user.Current()
		if err != nil {
			return
		}
		name := u.Username
		if i := strings.LastIndex(name, `\`); i >= 0 {
			name = name[i+1:]
		}
		localUserVal = name
	})
	return localUserVal
}

type configReader struct {
	home        string
	seen        map[string]bool
	order       []string
	known       map[string]bool
	diags       []ConfigDiagnostic
	watchedSeen map[string]bool
	watched     []watchedStat
	// unconditional is true at top level, inside `Host *` and inside `Match all`, where an Include applies to every host.
	unconditional bool
}

func (r *configReader) watch(p string) {
	if r.watchedSeen[p] {
		return
	}
	r.watchedSeen[p] = true
	r.watched = append(r.watched, statSnapshot(p))
}

func (r *configReader) diag(file string, line int, format string, args ...any) {
	r.diags = append(r.diags, ConfigDiagnostic{File: r.display(file), Line: line, Message: fmt.Sprintf(format, args...)})
}

// display shortens paths under home to ~/..., keeping the account name out of the UI.
func (r *configReader) display(p string) string {
	if r.home != "" && strings.HasPrefix(p, r.home+string(os.PathSeparator)) {
		return "~" + p[len(r.home):]
	}
	return p
}

func (r *configReader) readFile(path string, depth int, top bool) error {
	r.watch(path)
	data, err := os.ReadFile(path)
	if err != nil {
		if top {
			return err
		}
		return nil
	}
	if r.seen[path] {
		return nil
	}
	r.seen[path] = true
	if top {
		r.unconditional = true
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	line := 0
	for sc.Scan() {
		line++
		keyword, args := splitConfigLine(sc.Text())
		if keyword == "" {
			continue
		}
		switch keyword {
		case "host":
			r.unconditional = false
			for _, p := range args {
				if p == "*" {
					r.unconditional = true
				}
				if strings.ContainsAny(p, "*?!") || r.known[p] {
					continue
				}
				r.known[p] = true
				r.order = append(r.order, p)
			}
		case "match":
			r.unconditional = strings.EqualFold(strings.Join(args, " "), "all")
		case "include":
			if !r.unconditional {
				r.diag(path, line, "Include inside a Host or Match block was not expanded")
				continue
			}
			if depth+1 > maxIncludeDepth {
				r.diag(path, line, "Include nesting exceeds %d levels", maxIncludeDepth)
				continue
			}
			for _, pattern := range args {
				expanded := r.expandInclude(pattern)
				r.watch(filepath.Dir(expanded))
				matches, err := filepath.Glob(expanded)
				if err != nil {
					r.diag(path, line, "Include pattern %q is invalid", pattern)
					continue
				}
				sort.Strings(matches)
				for _, m := range matches {
					// An included file starts at the including block's scope, as OpenSSH processes it inline.
					unconditional := r.unconditional
					_ = r.readFile(m, depth+1, false)
					r.unconditional = unconditional
				}
			}
		}
	}
	return sc.Err()
}

// expandInclude resolves ~ and ${VAR} and makes relative paths relative to ~/.ssh, as OpenSSH does for user configs.
func (r *configReader) expandInclude(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		p = filepath.Join(r.home, strings.TrimPrefix(p, "~"))
	}
	p = os.Expand(p, func(name string) string {
		if name == "HOME" && r.home != "" {
			return r.home
		}
		return os.Getenv(name)
	})
	if !filepath.IsAbs(p) {
		p = filepath.Join(r.home, ".ssh", p)
	}
	return p
}

// splitConfigLine returns the lowercased keyword and its arguments; `keyword=value`, double quotes and # comments follow ssh_config(5).
func splitConfigLine(s string) (string, []string) {
	s = strings.TrimSpace(s)
	if s == "" || s[0] == '#' {
		return "", nil
	}
	end := strings.IndexAny(s, " \t=")
	if end < 0 {
		return strings.ToLower(s), nil
	}
	keyword := strings.ToLower(s[:end])
	rest := strings.TrimLeft(s[end:], " \t")
	if len(rest) > 0 && rest[0] == '=' {
		rest = rest[1:]
	}
	// Fast path when rest has no quotes: slice arguments directly from rest with zero Builder allocations.
	if strings.IndexByte(rest, '"') < 0 {
		var args []string
		for i := 0; i < len(rest); {
			for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
				i++
			}
			if i >= len(rest) || rest[i] == '#' {
				break
			}
			start := i
			for i < len(rest) && rest[i] != ' ' && rest[i] != '\t' {
				i++
			}
			args = append(args, rest[start:i])
		}
		return keyword, args
	}
	var args []string
	var cur strings.Builder
	inQuote, have := false, false
	for _, c := range rest {
		switch {
		case c == '"':
			inQuote = !inQuote
			have = true
		case !inQuote && (c == ' ' || c == '\t'):
			if have {
				args = append(args, cur.String())
				cur.Reset()
				have = false
			}
		case !inQuote && c == '#' && !have:
			return keyword, args
		default:
			cur.WriteRune(c)
			have = true
		}
	}
	if have {
		args = append(args, cur.String())
	}
	return keyword, args
}
