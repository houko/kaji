//go:build darwin && !ios

package usage

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

func readMacOSKeychain(ctx context.Context, service, account string) string {
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	args := []string{"find-generic-password", "-s", service}
	if account != "" {
		args = append(args, "-a", account)
	}
	args = append(args, "-w")
	out, err := exec.CommandContext(tctx, "security", args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
