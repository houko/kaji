//go:build !unix && !js

package providers

import (
	"errors"
	"os"
	"os/exec"
)

// replaceProcess runs bin with this process's streams and exits with its code, where a process cannot replace itself.
func replaceProcess(bin string, args []string) error {
	cmd := exec.Command(bin, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	return err
}
