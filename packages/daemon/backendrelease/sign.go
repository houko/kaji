//go:build !js && !ios && !android

package backendrelease

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
)

// KeyVariable is the environment variable with the secret keys that sign a release, separated by spaces.
const KeyVariable = "NSGO_UPDATES_KEY"

// SigningKey signs the Index of a release. It never prints the secret.
type SigningKey struct {
	secret string
	public updatekey.PublicKey
}

func (SigningKey) String() string   { return "signing key" }
func (SigningKey) GoString() string { return "signing key" }

// ParseSigningKey reads the value of KeyVariable. One of the keys has to belong to trusted, the public key that the installed daemons check releases with.
func ParseSigningKey(text, trusted string) (SigningKey, error) {
	public, err := updatekey.ParsePublic(trusted)
	if err != nil {
		return SigningKey{}, err
	}
	for secret := range strings.FieldsSeq(text) {
		key, err := updatekey.ParseSecret(secret)
		if err != nil {
			return SigningKey{}, fmt.Errorf("%s: %w", KeyVariable, err)
		}
		if key.Public().Equal(public) {
			return SigningKey{secret: text, public: public}, nil
		}
	}
	return SigningKey{}, fmt.Errorf("%s has no key that installed daemons trust, so they would refuse the release", KeyVariable)
}

// Sign writes the Index of a release to out with tool, the NSGo command: the binaries of version by platform, which speak protocolVersion. It then checks the file as a daemon does before it updates.
func Sign(ctx context.Context, tool string, key SigningKey, version string, protocolVersion int, binaries map[string]string, out string) error {
	args := []string{"sign", "updates", "-o", out, "-app", app(protocolVersion), "-version", version}
	platforms := slices.Sorted(maps.Keys(binaries))
	for _, platform := range platforms {
		target := targets[platform]
		if target == "" {
			return fmt.Errorf("a release has no command for %s", platform)
		}
		args = append(args, target+":binary="+binaries[platform])
	}
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = append(os.Environ(), KeyVariable+"="+key.secret)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("sign the release: %w: %s", err, strings.TrimSpace(string(output)))
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return err
	}
	for _, platform := range platforms {
		r, err := verifyProtocol(data, "v"+version, platform, protocolVersion, key.public)
		if err != nil {
			return fmt.Errorf("the signed release is not valid for %s: %w", platform, err)
		}
		if r.Size <= 0 {
			return errors.New("the signed release has an empty command")
		}
	}
	return nil
}
