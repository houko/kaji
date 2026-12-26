//go:build !js

package devices

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// switchTimeout ends the wait for a simulator to start or shut down. An Android emulator that starts without a snapshot on a busy computer takes minutes.
	switchTimeout = 4 * time.Minute
	// listTimeout bounds the tools that list what is installed.
	listTimeout = 20 * time.Second
)

// ErrForeignSimulator refuses to shut down a simulator that a person or another program may be using.
var ErrForeignSimulator = errors.New("this simulator was not started from here and may be in use; confirm to shut it down")

// installed is a simulator on this computer, running or not.
type installed struct {
	// id tells it from the others of its maker.
	id, name, system string
	state            string
	// key is its attached device's while it runs.
	key string
}

// maker is one maker's simulators.
type maker interface {
	installed(ctx context.Context) []installed
	// start returns once the simulator runs, and whether this call started it.
	start(ctx context.Context, id string) (bool, error)
	// stop returns once it is off.
	stop(ctx context.Context, id string) error
}

// Simulators starts and shuts down the simulators and emulators installed on this computer.
type Simulators struct {
	attached *Attached
	// makers have the prefixes of their simulators' IDs.
	makers []namedMaker

	mu sync.Mutex
	// under holds what is being started or shut down, as its state.
	under map[string]string
	// started are the ones this daemon started and that still run.
	started map[string]bool
	failed  map[string]string
}

type namedMaker struct {
	prefix string
	maker
}

func newSimulators(attached *Attached, makers ...namedMaker) *Simulators {
	return &Simulators{attached: attached, makers: makers, under: map[string]string{}, started: map[string]bool{}, failed: map[string]string{}}
}

// List returns the installed simulators, each maker's together.
func (s *Simulators) List(ctx context.Context) []protocol.RemoteSimulator {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	found := make([][]installed, len(s.makers))
	var wait sync.WaitGroup
	for i, m := range s.makers {
		wait.Go(func() { found[i] = m.installed(ctx) })
	}
	wait.Wait()
	out := []protocol.RemoteSimulator{}
	for i, m := range s.makers {
		for _, sim := range found[i] {
			one := protocol.RemoteSimulator{ID: m.prefix + sim.id, Name: sim.name, System: sim.system, State: sim.state}
			if sim.state == protocol.RemoteSimulatorOn {
				one.DisplayID = s.attached.displayOf(sim.key)
			}
			out = append(out, one)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range out {
		one := &out[i]
		if state, ok := s.under[one.ID]; ok {
			one.State = state
		} else if one.State == protocol.RemoteSimulatorOff {
			delete(s.started, one.ID)
		}
		one.Started = s.started[one.ID]
		one.Failed = s.failed[one.ID]
	}
	return out
}

// Set starts a simulator or shuts it down. It returns as soon as that is under way; List says how it goes.
func (s *Simulators) Set(ctx context.Context, req protocol.RemoteSimulatorSetRequest) error {
	var sim *protocol.RemoteSimulator
	for _, one := range s.List(ctx) {
		if one.ID == req.ID {
			sim = &one
		}
	}
	if sim == nil {
		return fmt.Errorf("this computer has no simulator %q", req.ID)
	}
	going, there := protocol.RemoteSimulatorStarting, protocol.RemoteSimulatorOn
	if !req.On {
		going, there = protocol.RemoteSimulatorStopping, protocol.RemoteSimulatorOff
	}
	switch {
	case sim.State == going || sim.State == there:
		return nil
	case sim.State == protocol.RemoteSimulatorStarting:
		return fmt.Errorf("%s is still starting", sim.Name)
	case sim.State == protocol.RemoteSimulatorStopping:
		return fmt.Errorf("%s is still shutting down", sim.Name)
	case !req.On && !sim.Started && !req.Foreign:
		return ErrForeignSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.under[req.ID]; ok {
		return nil
	}
	s.under[req.ID] = going
	delete(s.failed, req.ID)
	for _, m := range s.makers {
		if id, ok := strings.CutPrefix(req.ID, m.prefix); ok {
			go s.change(m, req.ID, id, req.On)
			break
		}
	}
	return nil
}

func (s *Simulators) change(m maker, full, id string, on bool) {
	ctx, cancel := context.WithTimeout(context.Background(), switchTimeout)
	defer cancel()
	var ours bool
	var err error
	if on {
		ours, err = m.start(ctx, id)
	} else {
		err = m.stop(ctx, id)
	}
	s.attached.forget()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.under, full)
	switch {
	case err != nil:
		s.failed[full] = err.Error()
	case ours:
		s.started[full] = true
	}
}
