//go:build !js

// Package devices finds the phones, tablets and emulators attached to this computer and operates their screens for the remote desktop.
package devices

import (
	"runtime"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// listFor is how long a list is taken as current: every input of a session asks for it.
const listFor = 3 * time.Second

// device is an attached device.
type device interface {
	remotedesktop.DeviceScreen
	// key tells the device from every other, also after it was detached and attached again.
	key() string
	name() string
	// size is the screen in pixels as it was turned when last seen.
	size() (w, h int)
}

// Attached are the devices attached to this computer.
type Attached struct {
	list func() []device

	mu       sync.RWMutex
	ids      map[string]int
	byID     map[int]device
	shown    []protocol.RemoteDisplay
	shownDev []device
	listed   time.Time
}

// New returns the Android devices and emulators adb knows and, on a Mac, the booted iOS simulators, which kaji, the command line program, operates.
func New(kaji string) *Attached {
	android := newADB()
	if runtime.GOOS != "darwin" {
		return newAttached(android.devices)
	}
	ios := newSimctl(kaji)
	return newAttached(func() []device {
		sims := make(chan []device, 1)
		go func() { sims <- ios.devices() }()
		return append(android.devices(), <-sims...)
	})
}

func newAttached(list func() []device) *Attached {
	return &Attached{list: list, ids: map[string]int{}, byID: map[int]device{}}
}

// Displays lists the attached devices.
func (a *Attached) Displays() []protocol.RemoteDisplay {
	a.mu.RLock()
	if !a.listed.IsZero() && time.Since(a.listed) <= listFor {
		out := make([]protocol.RemoteDisplay, len(a.shown))
		for i, d := range a.shown {
			d.Width, d.Height = a.shownDev[i].size()
			out[i] = d
		}
		a.mu.RUnlock()
		return out
	}
	a.mu.RUnlock()

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listed.IsZero() || time.Since(a.listed) > listFor {
		clear(a.byID)
		a.shown = a.shown[:0]
		a.shownDev = a.shownDev[:0]
		for _, d := range a.list() {
			id, ok := a.ids[d.key()]
			if !ok {
				id = protocol.FirstDeviceDisplayID + len(a.ids)
				a.ids[d.key()] = id
			}
			a.byID[id] = d
			a.shown = append(a.shown, protocol.RemoteDisplay{ID: id, Scale: 1, Name: d.name()})
			a.shownDev = append(a.shownDev, d)
		}
		a.listed = time.Now()
	}
	out := make([]protocol.RemoteDisplay, len(a.shown))
	for i, d := range a.shown {
		d.Width, d.Height = a.shownDev[i].size()
		out[i] = d
	}
	return out
}

// Screen returns a device of the last list.
func (a *Attached) Screen(id int) remotedesktop.DeviceScreen {
	a.mu.RLock()
	d, ok := a.byID[id]
	a.mu.RUnlock()
	if ok {
		return d
	}
	return nil
}
