package git

import (
	"context"
	"sync"
)

// sharedReads lets callers that ask for the same thing at the same time wait for one read. The read goes on while anybody waits for it and is stopped after that, so a git that hangs neither stays behind nor holds up those who ask later. A singleflight.Group cannot tell when its last caller has left.
type sharedReads struct {
	mu   sync.Mutex
	runs map[string]*sharedRead
}

type sharedRead struct {
	done    chan struct{}
	stop    context.CancelFunc
	waiting int
	val     any
	err     error
}

// do returns what read returns for key, or ctx's error once ctx is over. The value is shared: a caller must not change it.
func (g *sharedReads) do(ctx context.Context, key string, read func(context.Context) (any, error)) (any, error) {
	g.mu.Lock()
	r := g.runs[key]
	if r == nil {
		runCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
		r = &sharedRead{done: make(chan struct{}), stop: stop}
		if g.runs == nil {
			g.runs = make(map[string]*sharedRead)
		}
		g.runs[key] = r
		go func() {
			r.val, r.err = read(runCtx)
			g.mu.Lock()
			g.forget(key, r)
			g.mu.Unlock()
			stop()
			close(r.done)
		}()
	}
	r.waiting++
	g.mu.Unlock()

	select {
	case <-r.done:
		return r.val, r.err
	case <-ctx.Done():
		g.mu.Lock()
		if r.waiting--; r.waiting == 0 {
			g.forget(key, r)
			r.stop()
		}
		g.mu.Unlock()
		return nil, ctx.Err()
	}
}

// forget makes the next caller of key start a read of its own. g.mu is held.
func (g *sharedReads) forget(key string, r *sharedRead) {
	if g.runs[key] == r {
		delete(g.runs, key)
	}
}
