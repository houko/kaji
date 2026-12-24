//go:build (!darwin && !js) || ios

package usage

import "context"

func readMacOSKeychain(_ context.Context, _, _ string) (secret string, blocked bool) {
	return "", false
}
