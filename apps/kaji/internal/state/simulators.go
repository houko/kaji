package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// simulatorCheck is how often a simulator that starts or shuts down is looked at.
const simulatorCheck = 2 * time.Second

// SimulatorsState is the simulators and emulators installed on the active host, which its remote desktop starts, shows and shuts down.
type SimulatorsState struct {
	rd   *RemoteDesktopState
	List *core.Signal[[]protocol.RemoteSimulator]

	client *client.Client
	// asked are what was last asked of simulators that are not there yet, by ID: whether to run.
	asked map[string]bool
	// show is the one to show once it runs.
	show string
	next func() bool
}

func newSimulatorsState(cx *core.Scope, rd *RemoteDesktopState) *SimulatorsState {
	return &SimulatorsState{rd: rd, List: core.NewSignalFunc(cx, []protocol.RemoteSimulator(nil), nil), asked: map[string]bool{}}
}

// Load reads the list from the active host.
func (s *SimulatorsState) Load() {
	s.call(func(ctx context.Context, cl *client.Client) ([]protocol.RemoteSimulator, error) {
		return cl.RemoteSimulators(ctx)
	}, func(error) {})
}

// Open shows a simulator, starting it first if it does not run.
func (s *SimulatorsState) Open(sim protocol.RemoteSimulator) {
	s.show = sim.ID
	if sim.State == protocol.RemoteSimulatorOn {
		s.apply(s.List.GetUntracked())
		return
	}
	s.set(protocol.RemoteSimulatorSetRequest{ID: sim.ID, On: true})
}

// ShutDown shuts a simulator down. foreign is the user's word that one Kaji did not start is meant too.
func (s *SimulatorsState) ShutDown(sim protocol.RemoteSimulator, foreign bool) {
	if s.show == sim.ID {
		s.show = ""
	}
	if sim.DisplayID != 0 && sim.DisplayID == s.rd.DisplayID.GetUntracked() {
		// Its picture is about to end.
		s.rd.ShowDisplay(0)
	}
	s.set(protocol.RemoteSimulatorSetRequest{ID: sim.ID, Foreign: foreign})
}

func (s *SimulatorsState) set(req protocol.RemoteSimulatorSetRequest) {
	s.asked[req.ID] = req.On
	s.call(func(ctx context.Context, cl *client.Client) ([]protocol.RemoteSimulator, error) {
		return cl.SetRemoteSimulator(ctx, req)
	}, func(err error) {
		delete(s.asked, req.ID)
		if s.show == req.ID {
			s.show = ""
		}
		s.rd.app.NotifyError(err.Error())
	})
}

func (s *SimulatorsState) call(ask func(context.Context, *client.Client) ([]protocol.RemoteSimulator, error), failed func(error)) {
	cl := s.rd.app.Client()
	if cl != s.client {
		s.client, s.show = cl, ""
		clear(s.asked)
		s.List.Set(nil)
	}
	if cl == nil || !cl.ServerInfo().Features.RemoteSimulators {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		list, err := ask(ctx, cl)
		s.rd.app.Scope.Post(func() {
			switch {
			case s.client != cl:
			case err != nil:
				failed(err)
			default:
				s.apply(list)
			}
		})
	}()
}

// apply takes a list from the host: it says what went wrong, shows what was asked for and looks again while something is under way.
func (s *SimulatorsState) apply(list []protocol.RemoteSimulator) {
	s.List.Set(list)
	busy := false
	for _, sim := range list {
		if sim.State == protocol.RemoteSimulatorStarting || sim.State == protocol.RemoteSimulatorStopping {
			busy = true
			continue
		}
		on := sim.State == protocol.RemoteSimulatorOn
		if want, ok := s.asked[sim.ID]; ok {
			delete(s.asked, sim.ID)
			if want != on && sim.Failed != "" {
				s.rd.app.NotifyError(sim.Name + ": " + sim.Failed)
			}
			// The picker lists the displays of the status.
			s.rd.RefreshStatus()
		}
		if s.show != sim.ID {
			continue
		}
		switch {
		case !on:
			s.show = ""
		case sim.DisplayID == 0:
			// It runs but has no picture yet.
			busy = true
		default:
			s.show = ""
			if s.rd.Open.GetUntracked() {
				s.rd.ShowDisplay(sim.DisplayID)
			}
		}
	}
	if s.next != nil {
		s.next()
		s.next = nil
	}
	if busy && s.rd.Open.GetUntracked() {
		s.next = s.rd.app.Scope.AfterFunc(simulatorCheck, s.Load)
	}
}
