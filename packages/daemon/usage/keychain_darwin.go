//go:build darwin && !ios

package usage

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// keychainItemMissing is the exit status of security for an item that does not exist (errSecItemNotFound).
const keychainItemMissing = 44

// readMacOSKeychain returns the item's secret, "" when it cannot. blocked reports that the item may exist but the system did not hand it over, which includes a question to the user that was left unanswered.
func readMacOSKeychain(ctx context.Context, service, account string) (secret string, blocked bool) {
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	args := []string{"find-generic-password", "-s", service}
	if account != "" {
		args = append(args, "-a", account)
	}
	args = append(args, "-w")
	out, err := exec.CommandContext(tctx, "security", args...).Output()
	if err != nil {
		var exit *exec.ExitError
		return "", !errors.As(err, &exit) || exit.ExitCode() != keychainItemMissing
	}
	return strings.TrimSpace(string(out)), false
}
