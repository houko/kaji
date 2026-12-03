package sshtunnel

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// maxIncludeDepth matches OpenSSH's READCONF_MAX_DEPTH.
const maxIncludeDepth = 16

// ConfigHost is one concrete Host alias of the user's OpenSSH config (Cindy sshConfig.ts readSshConfigDetailed). HostName, User and Port are the first values ssh would apply from the alias's own blocks; Match blocks and wildcard Host blocks are not evaluated.
type ConfigHost struct {
	Alias    string `json:"alias"`
	HostName string `json:"hostName,omitempty"`
	User     string `json:"user,omitempty"`
	Port     int    `json:"port,omitempty"`
}

// ConfigDiagnostic explains a part of the config that discovery could not evaluate (Match blocks, conditional or unreadable Include).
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

// ReadUserConfigHosts lists the Host aliases of ~/.ssh/config, following Include; a missing config yields an empty list.
func ReadUserConfigHosts() (ConfigHosts, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return ConfigHosts{}, err
	}
	return ReadConfigHosts(filepath.Join(home, ".ssh", "config"), home)
}

// ReadConfigHosts lists the concrete Host aliases of the config at path. Relative Include paths resolve against home/.ssh, as for a user config; wildcard and negated patterns are skipped.
func ReadConfigHosts(path, home string) (ConfigHosts, error) {
	r := &configReader{home: home, seen: make(map[string]bool), hosts: make(map[string]*ConfigHost)}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return ConfigHosts{}, nil
	}
	if err := r.readFile(path, 0, true); err != nil {
		return ConfigHosts{}, err
	}
	out := ConfigHosts{Diagnostics: r.diags}
	for _, alias := range r.order {
		out.Hosts = append(out.Hosts, *r.hosts[alias])
	}
	return out, nil
}

type configReader struct {
	home  string
	seen  map[string]bool
	order []string
	hosts map[string]*ConfigHost
	diags []ConfigDiagnostic
	// active are the aliases the current Host block applies to; nil inside Match or a wildcard-only block.
	active []string
	// unconditional is true at top level and inside `Host *`, where an Include applies to every host.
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
			r.active = nil
			r.unconditional = false
			for _, p := range args {
				if p == "*" {
					r.unconditional = true
				}
				if strings.ContainsAny(p, "*?!") {
					continue
				}
				if _, ok := r.hosts[p]; !ok {
					r.hosts[p] = &ConfigHost{Alias: p}
					r.order = append(r.order, p)
				}
				r.active = append(r.active, p)
			}
		case "match":
			r.active = nil
			r.unconditional = strings.EqualFold(strings.Join(args, " "), "all")
			if !r.unconditional {
				r.diag(path, line, "Match blocks are not evaluated; hosts they configure may connect differently")
			}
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
					active, unconditional := r.active, r.unconditional
					_ = r.readFile(m, depth+1, false)
					r.active, r.unconditional = active, unconditional
				}
			}
		case "hostname", "user", "port":
			if len(args) == 0 {
				continue
			}
			for _, alias := range r.active {
				h := r.hosts[alias]
				switch keyword {
				case "hostname":
					if h.HostName == "" {
						h.HostName = args[0]
					}
				case "user":
					if h.User == "" {
						h.User = args[0]
					}
				case "port":
					if h.Port == 0 {
						if n, err := strconv.Atoi(args[0]); err == nil && n > 0 && n <= 65535 {
							h.Port = n
						}
					}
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
