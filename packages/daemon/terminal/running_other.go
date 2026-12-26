//go:build !unix && !js

package terminal

import (
	"context"
	"strings"

	"github.com/shirou/gopsutil/v4/process"
)

// inForeground reports whether child is a program the shell started. Windows does not tell which one has the terminal, and gives the shell a console host of its own.
func inForeground(ctx context.Context, _, child *process.Process) bool {
	name := strings.ToLower(programName(ctx, child))
	return name != "" && name != "conhost" && name != "openconsole"
}
