package state

import (
	"maps"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// nodesRefresh is how often the daemons are asked while something shows them.
const nodesRefresh = time.Second

// nodesPause is how long nothing may watch before the charts start over. A shorter one, as while a page opens, leaves no gap to see.
const nodesPause = 5 * time.Second

// nodesWatch is the one timer of everything that shows the daemons.
type nodesWatch struct {
	// watchers counts what is on screen now.
	watchers int
	stop     func() bool
	// left is when the last watcher went.
	left time.Time
}

// Watch keeps the status of every daemon fresh while shown reports true (tracked) and the app is not in the background: it asks at once and then every nodesRefresh. All watchers share one timer, which stops with the last of them. Like an Effect, a watcher ends with the page that calls it.
func (n *NodesState) Watch(cx *core.Scope, shown func() bool) {
	on := false
	set := func(v bool) {
		if v == on {
			return
		}
		on = v
		if v {
			n.addWatcher()
		} else {
			n.removeWatcher()
		}
	}
	cx.Effect(func() {
		// Both are read every time, so neither change goes unseen.
		visible := cx.Env().Lifecycle() != core.LifecycleBackground
		show := shown() && visible
		cx.Untrack(func() { set(show) })
	})
	cx.Cleanup(func() { set(false) })
}

func (n *NodesState) addWatcher() {
	if n.watch.watchers++; n.watch.watchers == 1 {
		n.resumeHistory()
		n.watchTick()
	}
}

func (n *NodesState) removeWatcher() {
	if n.watch.watchers--; n.watch.watchers == 0 && n.watch.stop != nil {
		n.watch.stop()
		n.watch.stop = nil
		n.watch.left = time.Now()
	}
}

// resumeHistory drops the readings of the charts after a pause longer than nodesPause, which would otherwise join a minute long past to the new one.
func (n *NodesState) resumeHistory() {
	if n.watch.left.IsZero() || time.Since(n.watch.left) <= nodesPause {
		return
	}
	next := maps.Clone(n.readings.GetUntracked())
	for id, r := range next {
		r.cpu, r.memory, r.load = nil, nil, nil
		next[id] = r
	}
	n.readings.Set(next)
}

func (n *NodesState) watchTick() {
	n.Refresh()
	// The timer belongs to the app and not to the watcher that happens to start it, as another one may outlive that.
	n.app.Scope.Run(func() { n.watch.stop = n.app.Scope.AfterFunc(nodesRefresh, n.watchTick) })
}

// Node is the daemon with id, false when the app does not know it (tracked).
func (n *NodesState) Node(id string) (Node, bool) {
	for _, node := range n.List() {
		if node.ID == id {
			return node, true
		}
	}
	return Node{}, false
}
