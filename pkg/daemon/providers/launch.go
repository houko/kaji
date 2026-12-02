//go:build !js

package providers

import (
	"os"
	"os/exec"
)

// LaunchWrapper is implemented by providers that start each session's harness as their own process and can therefore run it behind a plugin launch wrap ([...wrap, command, ...args]).
type LaunchWrapper interface {
	SupportsLaunchWrap() bool
}

// SupportsLaunchWrap reports whether p can apply a launch wrap; providers without the method cannot.
func SupportsLaunchWrap(p Provider) bool {
	lw, ok := p.(LaunchWrapper)
	return ok && lw.SupportsLaunchWrap()
}

func (c *ClaudeProvider) SupportsLaunchWrap() bool   { return true }
func (c *CodexProvider) SupportsLaunchWrap() bool    { return true }
func (p *ACPProvider) SupportsLaunchWrap() bool      { return true }
func (p *PiRPCProvider) SupportsLaunchWrap() bool    { return true }
func (o *OpenCodeProvider) SupportsLaunchWrap() bool { return true }

// applyLaunch puts the turn's plugin launch environment and wrap on cmd before it starts. The wrap runs the resolved harness path as its argument, without a shell.
func applyLaunch(cmd *exec.Cmd, req TurnRequest) {
	if len(req.Env) > 0 {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		for k, v := range req.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	if len(req.Wrap) == 0 {
		return
	}
	args := make([]string, 0, len(req.Wrap)+len(cmd.Args))
	args = append(args, req.Wrap...)
	args = append(args, cmd.Path)
	args = append(args, cmd.Args[1:]...)
	cmd.Path = req.Wrap[0]
	cmd.Args = args
	cmd.Err = nil
}

// usesPluginLaunch reports whether the turn carries plugin launch state that needs a dedicated harness process.
func usesPluginLaunch(req TurnRequest) bool {
	return len(req.Env) > 0 || len(req.Wrap) > 0
}

// IDs returns registered provider IDs in registration order.
func (r *Registry) IDs() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.order...)
}
