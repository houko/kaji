//go:build !js

package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeSimulators has a tablet that somebody else started. A phone that starts is seen starting once.
type fakeSimulators struct {
	mu   sync.Mutex
	list []protocol.RemoteSimulator
}

func (f *fakeSimulators) List(context.Context) []protocol.RemoteSimulator {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]protocol.RemoteSimulator{}, f.list...)
	for i := range f.list {
		switch f.list[i].State {
		case protocol.RemoteSimulatorStarting:
			f.list[i].State, f.list[i].Started = protocol.RemoteSimulatorOn, true
		case protocol.RemoteSimulatorStopping:
			f.list[i].State, f.list[i].Started = protocol.RemoteSimulatorOff, false
		}
	}
	return out
}

func (f *fakeSimulators) Set(_ context.Context, req protocol.RemoteSimulatorSetRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.list {
		if f.list[i].ID != req.ID {
			continue
		}
		if !req.On && !f.list[i].Started && !req.Foreign {
			return errors.New("foreign")
		}
		f.list[i].State = protocol.RemoteSimulatorStopping
		if req.On {
			f.list[i].State = protocol.RemoteSimulatorStarting
		}
		return nil
	}
	return errors.New("none")
}

func TestSimulatorCommands(t *testing.T) {
	sims := &fakeSimulators{list: []protocol.RemoteSimulator{
		{ID: "ios:P", Name: "iPhone 18", System: "iOS 27.0", State: protocol.RemoteSimulatorOff},
		{ID: "ios:T", Name: "iPad", System: "iOS 27.0", State: protocol.RemoteSimulatorOn},
	}}
	d := startCLIDaemonWith(t, server.Options{RemoteSimulators: sims})
	run := func(args ...string) (string, error) {
		cmdutil.FlagFormat, cmdutil.FlagJSONOut = cmdutil.FormatTable, false
		return runCLI(t, append([]string{"--host", d.Addr(), "simulator"}, args...)...)
	}
	if _, err := run("ls"); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Fatalf("with remote desktop off: %v", err)
	}
	cfg, err := d.cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := d.cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if out, err := run("ls"); err != nil || !strings.Contains(out, "ios:P") || !strings.Contains(out, "iOS 27.0") {
		t.Fatalf("ls = %q, %v", out, err)
	}
	if out, err := run("start", "iphone 18"); err != nil || out != "iPhone 18 is on\n" {
		t.Fatalf("start = %q, %v", out, err)
	}
	if out, err := run("stop", "ios:P"); err != nil || out != "iPhone 18 is off\n" {
		t.Fatalf("stop = %q, %v", out, err)
	}
	if _, err := run("stop", "iPad"); err == nil || !strings.Contains(err.Error(), "--foreign") {
		t.Fatalf("stop of somebody else's: %v", err)
	}
	if out, err := run("stop", "iPad", "--foreign"); err != nil || out != "iPad is off\n" {
		t.Fatalf("stop --foreign = %q, %v", out, err)
	}
	if _, err := run("start", "Pixel"); err == nil {
		t.Fatal("started one that is not there")
	}
}
