//go:build !js

package devices

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// iosMaker starts and shuts down simulators with simctl, which opens no window: Simulator.app only shows what runs anyway.
type iosMaker struct{ *simctl }

func (m iosMaker) installed(ctx context.Context) []installed {
	out, err := m.simctl.do(ctx, "list", "-j", "devices", "available")
	if err != nil {
		return nil
	}
	return parseInstalledSims(out)
}

// parseInstalledSims reads `simctl list -j devices available`, the newest iOS first, leaving out watches and TVs as parseSimulators does.
func parseInstalledSims(out []byte) []installed {
	var listed struct {
		Devices map[string][]bootedSim `json:"devices"`
	}
	if json.Unmarshal(out, &listed) != nil {
		return nil
	}
	states := map[string]string{"Shutdown": protocol.RemoteSimulatorOff, "Booting": protocol.RemoteSimulatorStarting, "Booted": protocol.RemoteSimulatorOn, "Shutting Down": protocol.RemoteSimulatorStopping}
	var sims []installed
	for runtime, list := range listed.Devices {
		_, version, ok := strings.Cut(runtime, ".iOS-")
		if !ok {
			continue
		}
		for _, d := range list {
			if state, ok := states[d.State]; ok {
				sims = append(sims, installed{id: d.UDID, name: d.Name, system: "iOS " + strings.ReplaceAll(version, "-", "."), state: state, key: "ios:" + d.UDID})
			}
		}
	}
	slices.SortFunc(sims, func(a, b installed) int {
		if c := strings.Compare(b.system, a.system); c != 0 {
			return c
		}
		return compareConcat(a.name, a.id, b.name, b.id)
	})
	return sims
}

func (m iosMaker) start(ctx context.Context, udid string) (bool, error) {
	_, err := m.simctl.do(ctx, "boot", udid)
	if err != nil && alreadyThere(err, "Booted", "Booting") {
		return false, nil
	}
	return err == nil, err
}

func (m iosMaker) stop(ctx context.Context, udid string) error {
	_, err := m.simctl.do(ctx, "shutdown", udid)
	if err != nil && alreadyThere(err, "Shutdown", "Shutting Down") {
		return nil
	}
	return err
}

// alreadyThere reports whether simctl refused because the simulator is in one of states: "Unable to boot device in current state: Booted".
func alreadyThere(err error, states ...string) bool {
	_, state, ok := strings.Cut(err.Error(), "current state: ")
	state, _, _ = strings.Cut(state, "\n")
	return ok && slices.Contains(states, strings.TrimSpace(state))
}

// do runs simctl of the chosen Xcode.
func (c *simctl) do(ctx context.Context, args ...string) ([]byte, error) {
	developer := c.developer()
	if developer == "" {
		return nil, errors.New("this Mac has no Xcode with simulators")
	}
	return c.run(ctx, "", filepath.Join(developer, "usr", "bin", "simctl"), args...)
}
