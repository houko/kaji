package state

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/shell"
	"mvdan.cc/sh/v3/syntax"
)

// McpDraft is an MCP server as its form shows it: one line with the command or URL, and one line for each environment variable (NAME=value) or header (Name: value).
type McpDraft struct {
	Target string
	Values string
}

// IsURL reports whether the draft is a server reached at a URL, whose values are headers.
func (d McpDraft) IsURL() bool {
	t := strings.ToLower(strings.TrimSpace(d.Target))
	return strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://")
}

// McpDraftOf is the form's text for a saved server.
func McpDraftOf(c protocol.McpServerConfig) McpDraft {
	values, sep := c.Env, "="
	if c.URL != "" {
		values, sep = c.Headers, ": "
	}
	var lines []string
	for _, k := range slices.Sorted(maps.Keys(values)) {
		lines = append(lines, k+sep+values[k])
	}
	return McpDraft{Target: McpTarget(c), Values: strings.Join(lines, "\n")}
}

// plainMcpWord matches a word that the shell rules leave as it is. "${NAME}" names a secret, "{NAME}" an input of a server of the directory, and both stay readable.
var plainMcpWord = regexp.MustCompile(`^([A-Za-z0-9_./:=@,+%-]|\$?\{[A-Za-z0-9_-]+\})+$`)

// McpTarget is the command line or URL of a server.
func McpTarget(c protocol.McpServerConfig) string {
	if c.URL != "" {
		return c.URL
	}
	if c.Command == "" {
		return ""
	}
	words := make([]string, 0, len(c.Args)+1)
	for _, w := range append([]string{c.Command}, c.Args...) {
		if plainMcpWord.MatchString(w) {
			words = append(words, w)
			continue
		}
		q, err := syntax.Quote(w, syntax.LangPOSIX)
		if err != nil {
			q = w
		}
		words = append(words, q)
	}
	return strings.Join(words, " ")
}

// ErrMcpValues says that a line of a draft's values is not a name and a value.
var ErrMcpValues = errors.New("invalid value line")

// Config parses the draft over prev, the server it edits, whose remaining settings it keeps.
func (d McpDraft) Config(prev protocol.McpServerConfig) (protocol.McpServerConfig, error) {
	c, err := d.parse(prev)
	if err != nil {
		return c, err
	}
	return protocol.NormalizeMcpServer(c)
}

func (d McpDraft) parse(prev protocol.McpServerConfig) (protocol.McpServerConfig, error) {
	out := protocol.McpServerConfig{AlwaysLoad: prev.AlwaysLoad}
	sep := "="
	if d.IsURL() {
		sep = ":"
		out.URL = strings.TrimSpace(d.Target)
		if prev.URL != "" {
			out.Type = prev.Type
		}
	} else {
		words, err := shell.Fields(d.Target, func(name string) string {
			if name == "IFS" {
				// Unset, so words split on the default blanks.
				return ""
			}
			return "${" + name + "}"
		})
		if err != nil {
			return out, err
		}
		if len(words) > 0 {
			out.Command, out.Args = words[0], words[1:]
		}
	}
	values := map[string]string{}
	for line := range strings.Lines(d.Values) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, sep)
		if name = strings.TrimSpace(name); !ok || name == "" {
			return out, ErrMcpValues
		}
		values[name] = strings.TrimSpace(value)
	}
	if len(values) > 0 {
		if out.URL != "" {
			out.Headers = values
		} else {
			out.Env = values
		}
	}
	return out, nil
}

// ListMcpServers hands the shared MCP servers of one scope to done on the UI thread.
func (s *AppState) ListMcpServers(scope protocol.SecretScope, scopeID string, done func([]protocol.SharedMcpServer)) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		list, err := cl.ListMcpServers(ctx, scope, scopeID)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			done(list)
		})
	}()
}

// SaveMcpServer adds a shared MCP server or replaces the one of its scope and name, and calls done on success.
func (s *AppState) SaveMcpServer(srv protocol.SharedMcpServer, done func()) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.SaveMcpServer(ctx, srv)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			done()
		})
	}()
}

// DeleteMcpServer removes a shared MCP server and calls done on success.
func (s *AppState) DeleteMcpServer(srv protocol.SharedMcpServer, done func()) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.DeleteMcpServer(ctx, srv.Scope, srv.ScopeID, srv.Name)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			done()
		})
	}()
}

// McpOutcome is what a test of a server or a sign-in to it came to, in the app's language.
type McpOutcome struct {
	OK   bool
	Text string
	// NeedsSignIn means the server works once somebody signed in to it.
	NeedsSignIn bool
	Tools       []protocol.McpTool
}

func (s *AppState) mcpOutcome(res protocol.McpServerTestResponse, err error) McpOutcome {
	switch {
	case err != nil:
		return McpOutcome{Text: err.Error()}
	case res.NeedsSignIn:
		return McpOutcome{Text: locales.McpNeedsSignIn(s.Scope), NeedsSignIn: true}
	case res.Error != "":
		return McpOutcome{Text: res.Error}
	}
	return McpOutcome{OK: true, Text: locales.McpWorks(s.Scope, len(res.Tools)), Tools: res.ToolList()}
}

// SignInMcpServer opens the sign-in page of a server in the browser and hands done the outcome. The returned function gives up the wait for the user, after which done is not called.
func (s *AppState) SignInMcpServer(srv protocol.SharedMcpServer, done func(McpOutcome)) (giveUp func()) {
	cl := s.Client()
	if cl == nil {
		return func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	go func() {
		defer cancel()
		res, err := cl.SignInMcpServer(ctx, srv, func(page string) {
			s.Scope.Post(func() { s.Scope.OpenURL(page, nil) })
		})
		if errors.Is(err, context.Canceled) {
			return
		}
		s.Scope.Post(func() {
			out := s.mcpOutcome(res, err)
			// A sign-in that failed can be tried again.
			out.NeedsSignIn = !out.OK
			done(out)
		})
	}()
	return cancel
}

// SignOutMcpServer drops the host's sign-in to a server and calls done on success.
func (s *AppState) SignOutMcpServer(srv protocol.SharedMcpServer, done func()) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.SignOutMcpServer(ctx, srv)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			done()
		})
	}()
}

// TestMcpServer lets the host start or reach a server and hands done the outcome.
func (s *AppState) TestMcpServer(srv protocol.SharedMcpServer, done func(McpOutcome)) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		// The host gives a server a minute, which may include its download.
		ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
		defer cancel()
		res, err := cl.TestMcpServer(ctx, srv)
		s.Scope.Post(func() { done(s.mcpOutcome(res, err)) })
	}()
}
