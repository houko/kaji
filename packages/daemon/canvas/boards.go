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

// Store keeps pictures by the session they belong to.
type Store interface {
	SaveCanvas(sessionID string, data []byte) error
	// LoadCanvas returns nil without an error for a session that has none.
	LoadCanvas(sessionID string) ([]byte, error)
}

// ErrNone means a session has no canvas.
var ErrNone = errors.New("this session has no canvas")

// Boards holds the canvases of a daemon, one per lead session. A board's clock runs only while a pointer on it has something to do.
type Boards struct {
	store Store
	mu    sync.Mutex
	open  map[string]*hosted
	// here holds the sessions that have a pointer somewhere, so that asking does not wait while a picture is saved.
	here sync.Map
}

type hosted struct {
	*Board
	painters map[string]*Worker // by session
	running  bool
}

func NewBoards(st Store) *Boards { return &Boards{store: st, open: map[string]*hosted{}} }

// Open gives sessionID a canvas, or returns the one it has. An existing picture is kept unless clear is set or the size changes; 0 keeps the size.
func (b *Boards) Open(sessionID string, width, height int, clear bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.get(sessionID)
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
		b.open[sessionID] = &hosted{Board: NewBoard(width, height), painters: map[string]*Worker{}}
		h = b.open[sessionID]
	} else if clear || width != w0 || height != h0 {
		h.Clear(width, height)
	}
	return b.save(sessionID, h)
}

// Get returns the canvas of sessionID, loading a saved one.
func (b *Boards) Get(sessionID string) (*Board, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.get(sessionID)
	if err != nil {
		return nil, err
	}
	return h.Board, nil
}

func (b *Boards) get(sessionID string) (*hosted, error) {
	if h := b.open[sessionID]; h != nil {
		return h, nil
	}
	data, err := b.store.LoadCanvas(sessionID)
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
	b.open[sessionID] = h
	return h, nil
}

func (b *Boards) save(sessionID string, h *hosted) error {
	data, err := json.Marshal(h.Whole())
	if err != nil {
		return err
	}
	return b.store.SaveCanvas(sessionID, data)
}

// Has reports whether painterID has a pointer that is not leaving.
func (b *Boards) Has(painterID string) bool {
	_, ok := b.here.Load(painterID)
	return ok
}

// Painter returns the pointer of painterID on the canvas of sessionID, putting it there first when needed.
func (b *Boards) Painter(sessionID, painterID, name string) (*Worker, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.get(sessionID)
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
	b.here.Store(painterID, true)
	if !h.running {
		h.running = true
		go b.run(sessionID, h)
	}
	return w, nil
}

// Leave takes a painter's pointer off the canvas once it has drawn everything.
func (b *Boards) Leave(sessionID, painterID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if h := b.open[sessionID]; h != nil && h.painters[painterID] != nil {
		h.painters[painterID].Leave()
		delete(h.painters, painterID)
		b.here.Delete(painterID)
	}
}

// Drop takes the pointer of a painter that was stopped, failed or deleted off whatever canvas it is on, without what it still had to draw. That may be minutes of strokes. A pointer that is leaving already goes at once too.
func (b *Boards) Drop(painterID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, h := range b.open {
		h.drop(painterID)
		delete(h.painters, painterID)
	}
	b.here.Delete(painterID)
}

// Forget drops the canvas of a deleted session from memory.
func (b *Boards) Forget(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if h := b.open[sessionID]; h != nil {
		for id, w := range h.painters {
			w.Leave()
			b.here.Delete(id)
		}
		delete(b.open, sessionID)
	}
}

// run is the clock of a board, until the last pointer has left. It stands still while no pointer has anything to do, so a painter that thinks costs nothing.
func (b *Boards) run(sessionID string, h *hosted) {
	t := time.NewTicker(Tick)
	defer t.Stop()
	saved := time.Now()
	dirty := false
	for {
		<-t.C
		if f := h.Step(Tick); !f.Empty() {
			dirty = true
		}
		if busy, _ := h.busy(); busy && (!dirty || time.Since(saved) < saveEvery) {
			continue
		}
		b.mu.Lock()
		if b.open[sessionID] != h {
			dirty = false // its session was deleted
		} else if dirty {
			dirty = b.save(sessionID, h) != nil
		}
		saved = time.Now()
		// Nobody joins while b.mu is held.
		busy, here := h.busy()
		if !busy && here == 0 {
			h.running = false
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
		if busy {
			continue
		}
		t.Stop()
		var retry <-chan time.Time
		if dirty {
			retry = time.After(saveEvery) // the picture could not be saved
		}
		select {
		case <-h.wake:
		case <-retry:
		}
		t.Reset(Tick)
	}
}
