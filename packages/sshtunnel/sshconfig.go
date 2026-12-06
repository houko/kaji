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
	"sort"
	"strconv"
	"strings"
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

// readConfigHosts enumerates the aliases of the config at path and resolves each through `ssh -G`, passing -F configFile when it is set. ssh cannot list aliases, so the enumeration reads Host lines itself; every value comes from ssh.
func readConfigHosts(path, home, configFile string) (ConfigHosts, error) {
	r := &configReader{home: home, seen: make(map[string]bool), known: make(map[string]bool)}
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
	local := localUserName()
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
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		key, value, ok := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch key {
		case "hostname":
			h.HostName = value
		case "user":
			h.User = value
		case "port":
			if n, err := strconv.Atoi(value); err == nil && n > 0 && n <= 65535 {
				h.Port = n
			}
		}
	}
	return h
}

// localUserName is the account ssh falls back to when no User applies; Windows names carry a DOMAIN\ prefix that ssh drops.
func localUserName() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	name := u.Username
	if i := strings.LastIndex(name, `\`); i >= 0 {
		name = name[i+1:]
	}
	return name
}

type configReader struct {
	home  string
	seen  map[string]bool
	order []string
	known map[string]bool
	diags []ConfigDiagnostic
	// unconditional is true at top level, inside `Host *` and inside `Match all`, where an Include applies to every host.
	unconditional bool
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
				matches, err := filepath.Glob(r.expandInclude(pattern))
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
	if s == "" || strings.HasPrefix(s, "#") {
		return "", nil
	}
	end := strings.IndexAny(s, " \t=")
	if end < 0 {
		return strings.ToLower(s), nil
	}
	keyword := strings.ToLower(s[:end])
	rest := strings.TrimLeft(s[end:], " \t")
	rest = strings.TrimPrefix(rest, "=")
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
