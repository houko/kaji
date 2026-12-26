//go:build !js && !ios && !android

package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"golang.org/x/sync/errgroup"
)

// platformTimeout is how long a build waits for a host to say what it is.
const platformTimeout = 15 * time.Second

// Fleet finds out which platforms the hosts have.
type Fleet struct {
	// Dir is where the last answer of each host is kept, for when it is off.
	Dir string
	Log func(format string, args ...any)
	// probe is sshtunnel.ProbeDaemon but for tests.
	probe func(context.Context, sshtunnel.Target) (sshtunnel.ProbeResult, error)
}

// Platforms returns the platforms of this computer and of the hosts that take builds, in the order of protocol.RolloutPlatforms. While the platform of one of them was never learned, it returns all, so that no host is left without a build.
func (f Fleet) Platforms(ctx context.Context, hosts []protocol.ConnectedHost) []string {
	path := filepath.Join(f.Dir, "platforms.json")
	known := map[string]string{}
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &known) != nil {
		known = map[string]string{}
	}
	before := maps.Clone(known)
	probe := f.probe
	if probe == nil {
		probe = sshtunnel.ProbeDaemon
	}
	need := map[string]bool{hostPlatform: true}
	var (
		mu      sync.Mutex
		g       errgroup.Group
		unknown []string
	)
	g.SetLimit(8)
	for _, node := range Nodes(hosts, NodeOptions{})[1:] {
		n, ok := node.(sshNode)
		if !ok || n.skip != "" {
			continue
		}
		g.Go(func() error {
			pctx, cancel := context.WithTimeout(ctx, platformTimeout)
			defer cancel()
			res, err := probe(pctx, n.target)
			var be *sshtunnel.BootstrapError
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				known[n.ID()] = res.Platform.String()
			case errors.As(err, &be) && be.Code == sshtunnel.ErrUnsupportedPlatform:
				// Such as Windows: it takes no builds (see undelivered).
				delete(known, n.ID())
				return nil
			}
			if platform := known[n.ID()]; platform != "" {
				need[platform] = true
			} else {
				unknown = append(unknown, n.Name())
			}
			return nil
		})
	}
	_ = g.Wait()
	if !maps.Equal(known, before) {
		if err := devrelease.WriteJSON(path, known); err != nil {
			f.Log("%v", err)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		f.Log("building for all platforms, because these hosts never said which one they have: %s", strings.Join(unknown, ", "))
		return slices.Clone(protocol.RolloutPlatforms)
	}
	return slices.DeleteFunc(slices.Clone(protocol.RolloutPlatforms), func(p string) bool { return !need[p] })
}
