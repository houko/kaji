//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/cluster"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Repo marks the selection of a development build that a rollout installed (see devrelease.DaemonTarget.Repo). It does not update itself to releases.
const Repo = "kaji-rollout"

// repoOf returns the mark for a build of version. A release is marked like one that the daemon downloaded, so the node goes on updating itself.
func repoOf(version string) string {
	if backendrelease.Version("v"+version) != "" {
		return backendrelease.Repository
	}
	return Repo
}

// Outcome says what a rollout did to a node.
type Outcome string

const (
	// Rolled means that the build took over and stayed healthy.
	Rolled Outcome = "rolled"
	// Current means that the node already ran the build, or a newer one.
	Current Outcome = "current"
	// Skipped means that the node cannot take the build, which Detail explains.
	Skipped Outcome = "skipped"
	// Waiting means that the node is busy or out of reach. It is tried again.
	Waiting Outcome = "waiting"
	// Failed means that the build does not work on the node, which runs its previous version again.
	Failed Outcome = "failed"
)

// Result is the outcome for one node.
type Result struct {
	Outcome Outcome `json:"outcome"`
	// From is the version that ran before, and Version the one that runs now, if known.
	From    string `json:"from,omitempty"`
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// ApplyOptions names a build that is on this computer and the home whose daemon it replaces.
type ApplyOptions struct {
	Home, Binary, Version, SHA256, Commit string
	// Soak is how long the new daemon has to stay healthy before the node counts as rolled.
	Soak time.Duration
	// ReplacePinned also replaces a build that was selected by hand with `kaji daemon swap`.
	ReplacePinned bool
	// Retry offers a build again that already failed on this computer.
	Retry bool
}

// Apply offers a build to the load balancer of this computer, which rolls it in and goes back by itself when it does not come up or crashes. Apply then watches its health and goes back when it stops answering.
func Apply(ctx context.Context, o ApplyOptions) Result {
	home, err := config.ResolveHomeDir(o.Home)
	if err != nil {
		return Result{Outcome: Failed, Detail: err.Error()}
	}
	inst, ok, err := control.Find(home)
	switch {
	case err != nil:
		return Result{Outcome: Waiting, Detail: err.Error()}
	case !ok:
		return Result{Outcome: Skipped, Detail: "no daemon is running"}
	case inst.DesktopManaged:
		return Result{Outcome: Skipped, Version: inst.Version, Detail: "the desktop app manages this daemon"}
	case inst.BalancerPID == 0:
		return Result{Outcome: Skipped, Version: inst.Version, Detail: "the daemon runs without a load balancer"}
	case !inst.Healthy:
		return Result{Outcome: Waiting, Version: inst.Version, Detail: "the daemon does not answer"}
	}
	from := inst.Version
	if sum, err := devrelease.Digest(o.Binary); err != nil || sum != o.SHA256 {
		return Result{Outcome: Failed, Version: from, Detail: errors.Join(errors.New("the delivered build is damaged"), err).Error()}
	}
	if inst.BuildSHA256 == o.SHA256 {
		return Result{Outcome: Current, Version: from}
	}
	balancer, err := cluster.Find(ctx, home, inst.BalancerPID)
	if err != nil {
		return Result{Outcome: Waiting, Version: from, Detail: err.Error()}
	}
	st, err := balancer.Status(ctx)
	if err != nil {
		return Result{Outcome: Waiting, Version: from, Detail: err.Error()}
	}
	if why := gaveUp(st.Rollout, o.Version); why != "" && !o.Retry {
		return Result{Outcome: Failed, Version: from, Detail: why}
	}
	if backendrelease.Downgrade(from, o.Version) {
		return Result{Outcome: Current, Version: from, Detail: "a newer version runs"}
	}
	sel, err := devrelease.LoadDaemonSelection(home)
	if err != nil {
		return Result{Outcome: Failed, Version: from, Detail: err.Error()}
	}
	if t := sel.Current; !o.ReplacePinned && t.Binary != "" && t.Version == from && t.Repo != Repo && t.Repo != backendrelease.Repository {
		return Result{Outcome: Skipped, Version: from, Detail: "the daemon is pinned to a build selected by hand (--replace-pinned replaces it)"}
	}

	err = balancer.Replace(ctx, protocol.ClusterDeploy, devrelease.DaemonTarget{Binary: o.Binary, SHA256: o.SHA256, Revision: o.Commit, Version: o.Version, Repo: repoOf(o.Version)})
	var busy *cluster.BusyError
	if errors.As(err, &busy) {
		return Result{Outcome: Waiting, Version: from, Detail: err.Error()}
	}
	if err != nil {
		return Result{Outcome: Failed, From: from, Version: runningVersion(home), Detail: err.Error()}
	}
	if err := soak(ctx, home, balancer, o); err != nil {
		if ctx.Err() == nil {
			err = goBack(ctx, home, balancer, o, err)
		}
		return Result{Outcome: Failed, From: from, Version: runningVersion(home), Detail: err.Error()}
	}
	return Result{Outcome: Rolled, From: from, Version: o.Version}
}

// errWentBack is returned by soak when the load balancer already brought the previous version back.
var errWentBack = errors.New("the load balancer went back to the previous version")

// gaveUp says why version is known to fail behind this balancer, or "". A busy daemon is not a failure, although a balancer that does not know protocol.ClusterDeploy records it as one.
func gaveUp(r *protocol.ClusterRollout, version string) string {
	if r == nil || r.To != version || r.State != protocol.RolloutFailed || strings.HasPrefix(r.Error, "busy: ") {
		return ""
	}
	return fmt.Sprintf("%s: %s", errWentBack, r.Error)
}

// soak watches the new daemon for o.Soak. A daemon that misses a check has until the end to answer again.
func soak(ctx context.Context, home string, balancer *cluster.Client, o ApplyOptions) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for end := time.Now().Add(o.Soak); ; {
		inst, ok, err := control.Find(home)
		healthy := err == nil && ok && inst.Healthy && inst.Version == o.Version
		if st, serr := balancer.Status(ctx); serr == nil {
			if why := gaveUp(st.Rollout, o.Version); why != "" {
				return fmt.Errorf("%w: %s", errWentBack, st.Rollout.Error)
			}
		}
		if !time.Now().Before(end) {
			if healthy {
				return nil
			}
			return fmt.Errorf("%s stopped answering health checks", o.Version)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// goBack brings the version back that the build replaced, unless the balancer did it already, and returns cause with what came of it.
func goBack(ctx context.Context, home string, balancer *cluster.Client, o ApplyOptions, cause error) error {
	if errors.Is(cause, errWentBack) {
		return cause
	}
	sel, err := devrelease.LoadDaemonSelection(home)
	if err == nil && sel.Current.Binary != o.Binary {
		err = errors.New("another build was selected meanwhile")
	}
	prev := sel.Previous
	if err == nil {
		prev.Binary, _, err = devrelease.VerifyDaemonTarget(home, prev)
	}
	if err == nil {
		prev.ID = ""
		err = balancer.Replace(ctx, protocol.ClusterRollBack, prev)
	}
	if err != nil {
		return fmt.Errorf("%w; going back failed: %w", cause, err)
	}
	return fmt.Errorf("%w; went back to %s", cause, prev.Version)
}

func runningVersion(home string) string {
	if inst, ok, err := control.Find(home); err == nil && ok {
		return inst.Version
	}
	return ""
}

// install copies the build into home, where cleanup finds it later, and returns its path.
func install(home, name string, bin devrelease.PlatformBinary) (string, error) {
	store, err := devrelease.DaemonStore(home)
	if err != nil {
		return "", err
	}
	path := devrelease.Binary(store.Release(name), "kaji-cli")
	if sum, err := devrelease.Digest(path); err == nil && sum == bin.SHA256 {
		// Cleanup leaves recent builds alone.
		now := time.Now()
		return path, errors.Join(os.Chtimes(path, now, now), os.Chtimes(filepath.Dir(path), now, now))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, copyFile(path, bin.Path, store.Root)
}
