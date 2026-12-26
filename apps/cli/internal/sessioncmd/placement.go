//go:build !js

package sessioncmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// placementFlags are the flags that narrow down the hosts --on auto chooses from.
type placementFlags struct{ selector, tolerations []string }

func (p *placementFlags) bind(f *pflag.FlagSet) {
	f.StringArrayVar(&p.selector, "node-selector", nil, "With --on auto: only a host with this label, as key=value; every host has os and arch (repeatable or a comma list)")
	f.StringArrayVar(&p.tolerations, "toleration", nil, "With --on auto: also a host with this taint, as key or key=value, or * for any (repeatable or a comma list)")
}

// rules reads the flags. auto is whether the daemon chooses the host.
func (p *placementFlags) rules(auto bool) (r protocol.HostRules, err error) {
	if len(p.selector)+len(p.tolerations) == 0 {
		return r, nil
	}
	if !auto {
		return r, errors.New("--node-selector and --toleration need --on auto; a host you choose yourself takes the work whatever its labels and taints")
	}
	if r.NodeSelector, err = protocol.ParseHostLabels(strings.Join(p.selector, ",")); err != nil {
		return r, fmt.Errorf("--node-selector: %w", err)
	}
	for item := range strings.SplitSeq(strings.Join(p.tolerations, ","), ",") {
		if item = strings.TrimSpace(item); item != "" {
			r.Tolerations = append(r.Tolerations, item)
		}
	}
	if err := r.Validate(); err != nil {
		return r, fmt.Errorf("--toleration: %w", err)
	}
	return r, nil
}

// placementRequest asks the daemon for a host that the rules allow. An older daemon would place the work without looking at them.
func placementRequest(cl *client.Client, provider string, rules protocol.HostRules) (*protocol.PlacementRequest, error) {
	info := cl.ServerInfo()
	if !info.Features.Placement {
		return nil, fmt.Errorf("the daemon %s is too old for --on auto; update it first", info.Version)
	}
	if !info.Features.HostRules && len(rules.NodeSelector)+len(rules.Tolerations) > 0 {
		return nil, fmt.Errorf("the daemon %s is too old for --node-selector and --toleration; update it first", info.Version)
	}
	return &protocol.PlacementRequest{Provider: provider, HostRules: rules}, nil
}
