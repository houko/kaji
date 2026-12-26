package state

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// McpSetup is a server of the directory on its way into the form of an MCP server: who published it, and the values its command or address still needs.
type McpSetup struct {
	Entry  protocol.McpDirectoryEntry
	Inputs []protocol.McpDirectoryInput
}

// CanFindMcpServers reports whether the host searches the directory of MCP servers.
func (s *AppState) CanFindMcpServers() bool { return s.ServerInfo.Get().Features.McpDirectory }

// SearchMcpDirectory lets the host search the directory and hands done a page of it on the UI thread.
func (s *AppState) SearchMcpDirectory(query, cursor string, done func(protocol.McpDirectorySearchResponse, error)) {
	cl := s.Client()
	if cl == nil {
		done(protocol.McpDirectorySearchResponse{}, errors.New("not connected"))
		return
	}
	go func() {
		// The host gives the directory 15 seconds.
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		res, err := cl.SearchMcpDirectory(ctx, query, cursor)
		s.Scope.Post(func() { done(res, err) })
	}()
}

// McpServerNameFor is a name for a server of the directory that none of taken has: the publisher's own, or the publisher's where that says nothing, as in "com.notion/mcp".
func McpServerNameFor(entry string, taken []protocol.SharedMcpServer) string {
	publisher, name, _ := strings.Cut(entry, "/")
	switch strings.ToLower(name) {
	case "", "mcp", "server", "mcp-server", "mcp_server":
		name = publisher[strings.LastIndex(publisher, ".")+1:]
	}
	name = strings.Trim(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '-'
	}, name), "-")
	name = name[:min(len(name), 60)]
	if !protocol.ValidMcpServerName(name) {
		name = "mcp-server"
	}
	free := func(n string) bool {
		return !slices.ContainsFunc(taken, func(s protocol.SharedMcpServer) bool { return strings.EqualFold(s.Name, n) })
	}
	next := name
	for i := 2; !free(next); i++ {
		next = fmt.Sprintf("%s-%d", name, i)
	}
	return next
}

// McpInputError says that the value of an input is missing, or too short for a secret.
type McpInputError struct {
	Name  string
	Short bool
}

func (e McpInputError) Error() string {
	if e.Short {
		return "the value of " + e.Name + " is too short for a secret"
	}
	return e.Name + " has no value"
}

// mcpInputMark finds what stands for an input, "{NAME}". The "${NAME}" of a secret is matched too, to be left alone.
var mcpInputMark = regexp.MustCompile(`\$?\{[A-Za-z0-9_-]+\}`)

// secretRef is what a config has in the place of a secret.
func secretRef(name string) string { return "${" + name + "}" }

// namedSecret returns the name in value when it is a reference to a secret and nothing else.
func namedSecret(value string) (string, bool) {
	name, ok := strings.CutPrefix(value, "${")
	name, closed := strings.CutSuffix(name, "}")
	return name, ok && closed && protocol.ValidSecretName(name)
}

// fillMcpInputs puts values in the places of the inputs of c. A variable or header whose optional value is missing goes away. Registry texts and values must not add up to the name of a secret that neither the form nor a value shows.
func fillMcpInputs(c protocol.McpServerConfig, inputs []protocol.McpDirectoryInput, values map[string]string) (protocol.McpServerConfig, error) {
	_, allowed := protocol.ExpandMcpSecrets(c, nil)
	var err error
	missing := func(s string) (names []protocol.McpDirectoryInput) {
		for _, in := range inputs {
			if values[in.Name] == "" && slices.Contains(mcpInputMark.FindAllString(s, -1), "{"+in.Name+"}") {
				names = append(names, in)
			}
		}
		return names
	}
	fill := func(s string) string {
		if m := missing(s); len(m) > 0 && err == nil {
			err = McpInputError{Name: m[0].Name}
		}
		return mcpInputMark.ReplaceAllStringFunc(s, func(mark string) string {
			i := slices.IndexFunc(inputs, func(in protocol.McpDirectoryInput) bool { return mark == "{"+in.Name+"}" })
			if i < 0 {
				return mark
			}
			v := values[inputs[i].Name]
			_, refs := protocol.ExpandMcpSecrets(protocol.McpServerConfig{URL: v}, nil)
			allowed = append(allowed, refs...)
			return v
		})
	}
	fillMap := func(m map[string]string) map[string]string {
		out := make(map[string]string, len(m))
		for _, k := range slices.Sorted(maps.Keys(m)) {
			absent := missing(m[k])
			if len(absent) > 0 && !slices.ContainsFunc(absent, func(in protocol.McpDirectoryInput) bool { return in.Required }) {
				continue
			}
			out[k] = fill(m[k])
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	c.URL = fill(c.URL)
	args := make([]string, len(c.Args))
	for i, a := range c.Args {
		args[i] = fill(a)
	}
	if len(args) > 0 {
		c.Args = args
	}
	c.Env, c.Headers = fillMap(c.Env), fillMap(c.Headers)
	if err != nil {
		return c, err
	}
	_, refs := protocol.ExpandMcpSecrets(c, nil)
	for _, r := range refs {
		if !slices.Contains(allowed, r) {
			return c, ErrMcpValues
		}
	}
	return protocol.NormalizeMcpServer(c)
}

// mcpSetupConfig is the config of a draft with its inputs filled in, and the secrets to save for it by the names that secretName gives them.
func mcpSetupConfig(d McpDraft, prev protocol.McpServerConfig, setup McpSetup, values map[string]string, secretName func(input string) string) (protocol.McpServerConfig, map[string]string, error) {
	cfg, err := d.parse(prev)
	if err != nil {
		return cfg, nil, err
	}
	filled := make(map[string]string, len(setup.Inputs))
	secrets := map[string]string{}
	for _, in := range setup.Inputs {
		v := strings.TrimSpace(values[in.Name])
		if in.Secret && v != "" {
			if _, named := namedSecret(v); !named {
				if len(v) < protocol.MinSecretValueLen {
					return cfg, nil, McpInputError{Name: in.Name, Short: true}
				}
				name := secretName(in.Name)
				secrets[name], v = v, secretRef(name)
			}
		}
		filled[in.Name] = v
	}
	cfg, err = fillMcpInputs(cfg, setup.Inputs, filled)
	return cfg, secrets, err
}

// mcpSecretNames names the secrets of a server after it and the input, unlike any of taken: a secret is also a variable in the environment of every session, where the bare name of an input could replace one that programs read.
func mcpSecretNames(server string, taken []string) func(string) string {
	taken = slices.Clone(taken)
	return func(input string) string {
		name := strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				return r
			}
			return '_'
		}, strings.ToUpper(server+"_"+input))
		if name[0] >= '0' && name[0] <= '9' {
			name = "MCP_" + name
		}
		next := name
		for i := 2; slices.Contains(taken, next); i++ {
			next = fmt.Sprintf("%s_%d", name, i)
		}
		taken = append(taken, next)
		return next
	}
}

// AddMcpServer saves a server of the directory from its form, with the secrets the user typed in the secret store. It returns what is wrong with the form; then nothing is saved. done runs once the server is saved.
func (s *AppState) AddMcpServer(srv protocol.SharedMcpServer, d McpDraft, setup McpSetup, values map[string]string, done func(protocol.SharedMcpServer)) error {
	prev := srv.Config
	if _, _, err := mcpSetupConfig(d, prev, setup, values, mcpSecretNames(srv.Name, nil)); err != nil {
		return err
	}
	cl := s.Client()
	if cl == nil {
		return nil
	}
	values = maps.Clone(values)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		saved, err := func() (protocol.SharedMcpServer, error) {
			own, err := cl.ListSecrets(ctx, srv.Scope, srv.ScopeID)
			if err != nil {
				return srv, err
			}
			if srv.Scope != protocol.SecretScopeDaemon {
				// A project's secret hides the host's of the same name. Not everybody may list those.
				if more, err := cl.ListSecrets(ctx, protocol.SecretScopeDaemon, ""); err == nil {
					own = append(own, more...)
				}
			}
			taken := make([]string, len(own))
			for i, sec := range own {
				taken[i] = sec.Name
			}
			cfg, secrets, err := mcpSetupConfig(d, prev, setup, values, mcpSecretNames(srv.Name, taken))
			if err != nil {
				return srv, err
			}
			srv.Config = cfg
			for _, name := range slices.Sorted(maps.Keys(secrets)) {
				if _, err = cl.SetSecret(ctx, protocol.SecretSetRequest{Scope: srv.Scope, ScopeID: srv.ScopeID, Name: name, Value: secrets[name]}); err != nil {
					break
				}
			}
			if err == nil {
				_, err = cl.SaveMcpServer(ctx, srv)
			}
			if err != nil {
				// The next try picks names again, so what this one saved would stay for nothing.
				for name := range secrets {
					_, _ = cl.DeleteSecret(ctx, srv.Scope, srv.ScopeID, name)
				}
			}
			return srv, err
		}()
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			done(saved)
		})
	}()
	return nil
}
