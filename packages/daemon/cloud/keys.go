//go:build !js

package cloud

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"
)

// nodeUser is the account that kaji runs under on a node.
const nodeUser = "kaji"

const (
	identityFile   = "id_ed25519"
	hostKeyFile    = "host_ed25519"
	knownHostsFile = "known_hosts"
)

// createKeys writes the key the daemon logs in with and the key the node proves itself with. Both exist before the machine does, so the first connection is already verified and a repeated create request carries the same ones.
func createKeys(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, name := range []string{identityFile, hostKeyFile} {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		block, err := ssh.MarshalPrivateKey(key, "kaji cloud node")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), pem.EncodeToMemory(block), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// readKey returns a private key file and its public half in authorized_keys form.
func readKey(path string) (private, public string, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	signer, err := ssh.ParsePrivateKey(b)
	if err != nil {
		return "", "", err
	}
	return string(b), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), nil
}

// writeKnownHosts pins the node's host key to its address.
func writeKnownHosts(dir, address string) error {
	_, public, err := readKey(filepath.Join(dir, hostKeyFile))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, knownHostsFile), []byte(address+" "+public+"\n"), 0o600)
}

func nodeTarget(dir, address string) (sshtunnel.Target, error) {
	return sshtunnel.Target{Host: nodeUser + "@" + address, IdentityFile: filepath.Join(dir, identityFile), KnownHostsFile: filepath.Join(dir, knownHostsFile)}.Normalize()
}

type cloudUser struct {
	Name       string   `yaml:"name"`
	Shell      string   `yaml:"shell"`
	Sudo       string   `yaml:"sudo"`
	LockPasswd bool     `yaml:"lock_passwd"`
	Keys       []string `yaml:"ssh_authorized_keys"`
}

type cloudConfig struct {
	Users         []cloudUser       `yaml:"users"`
	DisableRoot   bool              `yaml:"disable_root"`
	SSHPwauth     bool              `yaml:"ssh_pwauth"`
	SSHDeleteKeys bool              `yaml:"ssh_deletekeys"`
	SSHKeys       map[string]string `yaml:"ssh_keys"`
	PackageUpdate bool              `yaml:"package_update"`
	Packages      []string          `yaml:"packages"`
	RunCmd        [][]string        `yaml:"runcmd"`
}

// userData is the cloud-init document of a node. It holds no credentials: the setup script goes over SSH, because programs on the machine can read the user data at any time.
func userData(dir string) (doc, publicKey string, err error) {
	_, identity, err := readKey(filepath.Join(dir, identityFile))
	if err != nil {
		return "", "", err
	}
	hostPrivate, hostPublic, err := readKey(filepath.Join(dir, hostKeyFile))
	if err != nil {
		return "", "", err
	}
	b, err := yaml.Marshal(cloudConfig{
		Users:       []cloudUser{{Name: nodeUser, Shell: "/bin/bash", Sudo: "ALL=(ALL) NOPASSWD:ALL", LockPasswd: true, Keys: []string{identity}}},
		DisableRoot: true, SSHDeleteKeys: true,
		SSHKeys:       map[string]string{"ed25519_private": hostPrivate, "ed25519_public": hostPublic},
		PackageUpdate: true, Packages: []string{"ca-certificates", "curl", "git"},
		// The daemon is a user service and has to go on without a login.
		RunCmd: [][]string{{"loginctl", "enable-linger", nodeUser}},
	})
	return "#cloud-config\n" + string(b), identity, err
}
