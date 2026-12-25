//go:build unix && !js

package providers

import (
	"os"
	"syscall"
)

func replaceProcess(bin string, args []string) error {
	return syscall.Exec(bin, append([]string{bin}, args...), os.Environ())
}
