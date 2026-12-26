//go:build !js

package providers

import (
	"cmp"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// accountDir is the folder a profile keeps its own account in, as its configuration writes it, or "" for the agent's default one.
func accountDir(kind string, env map[string]string) string {
	if name := protocol.ProviderAccountEnv(kind); name != "" {
		return strings.TrimSpace(env[name])
	}
	return ""
}

// AccountDir is the folder of a profile with an account of its own, "" for any other provider.
func AccountDir(conf protocol.ProviderUserConf) string {
	return expandHome(accountDir(conf.Extends, conf.Env))
}

// configDir is where the agent keeps its settings, conversations and, away from macOS, its sign-in.
func configDir(kind, defaultName string, env map[string]string) (string, error) {
	if dir := accountDir(kind, env); dir != "" {
		return expandHome(dir), nil
	}
	if dir := strings.TrimSpace(os.Getenv(protocol.ProviderAccountEnv(kind))); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, defaultName), nil
}

// accountSlug turns the name of an account into what an ID and a folder can hold.
func accountSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
		if b.Len() >= 32 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// NewAccount is the profile of a further account of the agent kind: its ID, for which taken reports false, and its configuration. The folder follows the ID, so one that is there already, such as ~/.claude-work, is used as it is.
func NewAccount(kind, name string, taken func(id string) bool) (id string, conf protocol.ProviderUserConf) {
	// A name can be without a Latin letter or a digit.
	base := kind + "-" + cmp.Or(accountSlug(name), "account")
	id = base
	for n := 2; taken(id); n++ {
		id = base + "-" + strconv.Itoa(n)
	}
	return id, protocol.ProviderUserConf{
		Extends: kind,
		Label:   accountAgents[kind] + " · " + name,
		Env:     map[string]string{protocol.ProviderAccountEnv(kind): "~/." + id},
	}
}

// accountAgents are the agents that can have several accounts.
var accountAgents = map[string]string{"claude": "Claude Code", "codex": "Codex"}
