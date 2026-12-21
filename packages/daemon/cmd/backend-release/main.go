// Command backend-release signs the complete set of desktop daemon binaries before publication.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/updater/updatekey"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: backend-release vX.Y.Z directory")
		os.Exit(2)
	}
	if err := sign(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func sign(tag, dir string) error {
	if backendrelease.Version(tag) == "" {
		return errors.New("invalid backend tag")
	}
	project, err := os.ReadFile("apps/kaji/nsgo.yaml")
	if err != nil {
		return err
	}
	key, err := backendrelease.Key(project)
	if err != nil {
		return fmt.Errorf("updates.key: %w", err)
	}
	var signer updatekey.SecretKey
	for _, text := range strings.Fields(os.Getenv("NSGO_UPDATES_KEY")) {
		k, err := updatekey.ParseSecret(text)
		if err != nil {
			return errors.New("invalid NSGO_UPDATES_KEY")
		}
		if k.Public().Equal(key) {
			signer = k
		}
	}
	if !signer.Public().Equal(key) {
		return errors.New("signing key does not match the desktop verification key")
	}
	m := backendrelease.Manifest{Repository: backendrelease.Repository, Tag: tag, Protocol: protocol.ProtocolVersion, Assets: map[string]backendrelease.Asset{}}
	out := filepath.Join(dir, "releases")
	for _, target := range []struct{ os, arch, nsgo, file string }{
		{"darwin", "arm64", "macos_arm64", "Kaji.app/Contents/MacOS/kaji-cli"},
		{"linux", "amd64", "linux_x64", "kaji-cli"},
		{"windows", "amd64", "windows_x64", "kaji-cli.exe"},
	} {
		name := backendrelease.AssetName(target.os, target.arch)
		source := filepath.Join(dir, "Kaji-"+strings.TrimPrefix(tag, "v")+"-"+target.nsgo, target.file)
		f, err := os.Open(source)
		if err != nil {
			return err
		}
		h := sha256.New()
		dst, err := os.Create(filepath.Join(out, name))
		if err != nil {
			f.Close()
			return err
		}
		size, err := io.Copy(io.MultiWriter(h, dst), f)
		f.Close()
		if e := dst.Close(); e != nil {
			return e
		}
		if err != nil {
			return err
		}
		if size <= 0 || size > backendrelease.MaxSize {
			return fmt.Errorf("invalid size for %s", name)
		}
		m.Assets[name] = backendrelease.Asset{Size: size, SHA256: hex.EncodeToString(h.Sum(nil))}
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	sig, err := signer.Sign(payload)
	if err != nil {
		return err
	}
	data, err := json.Marshal(backendrelease.Envelope{Payload: payload, Signature: sig})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, backendrelease.Index), data, 0644)
}
