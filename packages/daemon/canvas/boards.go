//go:build !js

package canvas

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	minSize, maxSize = 200, 4000
	// saveEvery is how often a picture in progress is saved.
	saveEvery = 5 * time.Second
)

// Store keeps pictures by the agent they belong to.
type Store interface {
	SaveCanvas(agentID string, data []byte) error
	// LoadCanvas returns nil without an error for an agent that has none.
	LoadCanvas(agentID string) ([]byte, error)
}

// ErrNone means an agent has no canvas.
var ErrNone = errors.New("this agent has no canvas")

// Boards holds the canvases of a daemon, one per lead agent. A board's clock runs only while there are pointers on it.
type Boards struct {
	store Store
	mu    sync.Mutex
	open  map[string]*hosted
}

type hosted struct {
	*Board
	painters map[string]*Worker // by agent
	running  bool
}

func NewBoards(st Store) *Boards { return &Boards{store: st, open: map[string]*hosted{}} }

// Open gives agentID a canvas, or returns the one it has. An existing picture is kept unless clear is set or the size changes; 0 keeps the size.
func (b *Boards) Open(agentID string, width, height int, clear bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.get(agentID)
	if err != nil && !errors.Is(err, ErrNone) {
		return err
	}
	w0, h0 := 1280, 720
	if h != nil {
		w0, h0 = h.Size()
	}
	if width == 0 {
		width = w0
	}
	if height == 0 {
		height = h0
	}
	if min(width, height) < minSize || max(width, height) > maxSize {
		return fmt.Errorf("a canvas is %d to %d pixels wide and high", minSize, maxSize)
	}
	if h == nil {
		b.open[agentID] = &hosted{Board: NewBoard(width, height), painters: map[string]*Worker{}}
		h = b.open[agentID]
	} else if clear || width != w0 || height != h0 {
		h.Clear(width, height)
	}
	return b.save(agentID, h)
}

// Get returns the canvas of agentID, loading a saved one.
func (b *Boards) Get(agentID string) (*Board, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.get(agentID)
	if err != nil {
		return nil, err
	}
	return h.Board, nil
}

func (b *Boards) get(agentID string) (*hosted, error) {
	if h := b.open[agentID]; h != nil {
		return h, nil
	}
	data, err := b.store.LoadCanvas(agentID)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, ErrNone
	}
	var f Frame
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("the saved canvas cannot be read: %w", err)
	}
	h := &hosted{Board: restore(f), painters: map[string]*Worker{}}
	b.open[agentID] = h
	return h, nil
}

func (b *Boards) save(agentID string, h *hosted) error {
	data, err := json.Marshal(h.Whole())
	if err != nil {
		return err
	}
	return b.store.SaveCanvas(agentID, data)
}

// Painter returns the pointer of painterID on the canvas of agentID, putting it there first when needed.
func (b *Boards) Painter(agentID, painterID, name string) (*Worker, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.get(agentID)
	if err != nil {
		return nil, err
	}
	if w := h.painters[painterID]; w != nil {
		return w, nil
	}
	w, err := h.Join(painterID, name)
	if err != nil {
		return nil, err
	}
	h.painters[painterID] = w
	if !h.running {
		h.running = true
		go b.run(agentID, h)
	}
	return w, nil
}

// Leave takes a painter's pointer off the canvas once it has drawn everything.
func (b *Boards) Leave(agentID, painterID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if h := b.open[agentID]; h != nil && h.painters[painterID] != nil {
		h.painters[painterID].Leave()
		delete(h.painters, painterID)
	}
}

// Forget drops the canvas of a deleted agent from memory.
func (b *Boards) Forget(agentID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if h := b.open[agentID]; h != nil {
		for _, w := range h.painters {
			w.Leave()
		}
		delete(b.open, agentID)
	}
}

// run is the clock of a board, until the last pointer has left.
func (b *Boards) run(agentID string, h *hosted) {
	t := time.NewTicker(Tick)
	defer t.Stop()
	saved := time.Now()
	dirty := false
	for range t.C {
		if f := h.Step(Tick); !f.Empty() {
			dirty = true
		}
		_, here := h.Waiting()
		if here > 0 && (!dirty || time.Since(saved) < saveEvery) {
			continue
		}
		b.mu.Lock()
		// Nobody joins while b.mu is held.
		_, here = h.Waiting()
		if b.open[agentID] == h && (dirty || here == 0) {
			_ = b.save(agentID, h) // the next save has it all
			dirty = false
		}
		saved = time.Now()
		if here == 0 {
			h.running = false
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
	}
}
