//go:build !js && !ios

package power

import (
	"context"
	"os/exec"
	"time"
)

func readConstrained() bool {
	run := func(args ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, _ := exec.CommandContext(ctx, "pmset", args...).Output()
		return string(out)
	}
	return pmsetOnBattery(run("-g", "batt")) || pmsetLowPowerMode(run("-g"))
}
