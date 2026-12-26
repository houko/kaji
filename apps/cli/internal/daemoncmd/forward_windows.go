//go:build windows

package daemoncmd

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
)

// forwardTo runs binary in the console of this process and exits with its code, because Windows cannot replace a running image. It returns only when binary does not start.
func forwardTo(binary string, env []string) error {
	cmd := exec.Command(binary, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = os.Stdin, os.Stdout, os.Stderr, env
	// Ctrl+C reaches both processes; the command decides what it means. A handler, unlike an ignored signal, is not passed on.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	if err := cmd.Start(); err != nil {
		signal.Stop(interrupts)
		return err
	}
	err := cmd.Wait()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		os.Exit(1)
	}
	os.Exit(cmd.ProcessState.ExitCode())
	return nil
}

// trustedOwner reports true: a home on Windows is private to its user by the permissions of the profile folder.
func trustedOwner(string) bool { return true }
