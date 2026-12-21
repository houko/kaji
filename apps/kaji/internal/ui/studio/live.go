package studio

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type liveAssets struct {
	files fs.FS
	plans [protocol.StudioFloors][protocol.MaxStudioHires]*officeLayout
	art   map[string][]byte
}

var activeAssets atomic.Pointer[liveAssets]

// A revision is a fully built directory. The publisher atomically replaces CURRENT only after completing it.
func readLiveAssets(root, rev string) (*liveAssets, error) {
	if len(rev) != 36 || strings.Trim(rev, "0123456789abcdef-") != "" {
		return nil, fmt.Errorf("invalid Studio revision")
	}
	dir := filepath.Join(root, rev)
	set := &liveAssets{files: os.DirFS(filepath.Join(dir, "studio")), art: make(map[string][]byte)}
	for i, name := range []string{"office", "research", "engineering", "creative", "publishing"} {
		plan, err := readStorey(set.files, name, i > 0)
		if err != nil {
			return nil, err
		}
		if plan.Version != layout.Version || len(plan.Rooms) != len(layout.Rooms) || len(plan.Graph.Nodes) == 0 {
			return nil, fmt.Errorf("incompatible %s floor", name)
		}
		for _, r := range layout.Rooms {
			door, ok := plan.Graph.Doors[r.ID]
			if _, found := plan.room(r.ID); !found || !ok || door < 0 || door >= len(plan.Graph.Nodes) {
				return nil, fmt.Errorf("invalid room %s", r.ID)
			}
		}
		for _, edge := range plan.Graph.Edges {
			for _, n := range edge {
				if n < 0 || n >= len(plan.Graph.Nodes) {
					return nil, fmt.Errorf("invalid %s corridor", name)
				}
			}
		}
		for j := range set.plans[i] {
			set.plans[i][j] = plan.furnish(j + 1)
		}
	}
	art := os.DirFS(filepath.Join(dir, "motion", "art"))
	entries, err := fs.ReadDir(art, ".")
	if err != nil {
		return nil, err
	}
	for _, f := range entries {
		ext := filepath.Ext(f.Name())
		if ext != ".png" && ext != ".jpg" {
			continue
		}
		data, err := fs.ReadFile(art, f.Name())
		if err != nil {
			return nil, err
		}
		set.art[strings.TrimSuffix(f.Name(), ext)] = data
	}
	// Reject unreadable GLBs or incompatible room models before notifying a running GPU view.
	if _, err := prepareFrom(set.files, true, staffCapacity{}, set.plans[0][0], protocol.StudioKindGame); err != nil {
		return nil, err
	}
	return set, nil
}

func watchLiveAssets(cx *core.Scope) *core.Signal[string] {
	signal := core.NewSignal(cx, "")
	root := os.Getenv("KAJI_LIVE_ASSETS")
	if root == "" {
		return signal
	}
	done := make(chan struct{})
	cx.Cleanup(func() { close(done) })
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		last := ""
		for {
			if data, err := os.ReadFile(filepath.Join(root, "CURRENT")); err == nil {
				rev := strings.TrimSpace(string(data))
				if rev != "" && rev != last {
					last = rev
					next, err := readLiveAssets(root, rev)
					if err != nil {
						fmt.Printf("Studio live assets: %v\n", err)
					} else {
						cx.Post(func() {
							if cx.Disposed() {
								return
							}
							activeAssets.Store(next)
							motion.SetLiveArt(next.art)
							signal.Set(rev)
						})
					}
				}
			}
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	}()
	return signal
}
