package sshtunnel

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// KeygenCommand makes the key pair a computer without one signs in with.
const KeygenCommand = "ssh-keygen -t ed25519"

// publicKeyNames are the public keys ssh offers by itself, the ones to prefer first.
var publicKeyNames = []string{"id_ed25519.pub", "id_ed25519_sk.pub", "id_ecdsa.pub", "id_ecdsa_sk.pub", "id_rsa.pub"}

// UserPublicKey names the public key file in ~/.ssh to install on a host, or "" when there is none. It looks at the names alone and opens no key.
func UserPublicKey() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	entries, err := os.ReadDir(filepath.Join(home, ".ssh"))
	if err != nil {
		return ""
	}
	var names []string
	for _, e := range entries {
		if n := e.Name(); strings.HasPrefix(n, "id") && strings.HasSuffix(n, ".pub") {
			names = append(names, n)
		}
	}
	for _, n := range publicKeyNames {
		if slices.Contains(names, n) {
			return n
		}
	}
	if len(names) > 0 {
		return names[0]
	}
	return ""
}

// CopyIDCommand is the command that installs publicKey, a file of ~/.ssh, on t, ready to paste into a terminal.
func CopyIDCommand(t Target, publicKey string) (string, error) {
	key, err := syntax.Quote(publicKey, syntax.LangPOSIX)
	if err != nil {
		return "", fmt.Errorf("public key %q: %w", publicKey, err)
	}
	host, err := syntax.Quote(t.Host, syntax.LangPOSIX)
	if err != nil {
		return "", fmt.Errorf("SSH host %q: %w", t.Host, err)
	}
	args := []string{"ssh-copy-id", "-i", "~/.ssh/" + key}
	if t.SSHPort != 0 {
		args = append(args, "-p", strconv.Itoa(t.SSHPort))
	}
	return strings.Join(append(args, host), " "), nil
}
