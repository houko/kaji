package state

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StudioCompanyState holds the connected host's company profile. The daemon owns it; every Studio view and the first-run wizard read this one copy, and it follows bot.studio.profile.changed from any client.
type StudioCompanyState struct {
	app *AppState
	// Profile is the host's company. It is DefaultStudioProfile until the host answers and on a host without profiles.
	Profile *core.Signal[protocol.StudioProfile]
	// Loaded reports that Profile came from the connected host.
	Loaded *core.Signal[bool]
	// Settled reports that the read for the current connection finished: it found a profile, failed, or met a host without profiles.
	Settled *core.Signal[bool]
	// limits are the host's Studio limits as last read or saved here, so a save keeps their revision, department budgets and practice switch.
	limits protocol.StudioLimits
}

func newStudioCompanyState(cx *core.Scope, app *AppState) *StudioCompanyState {
	return &StudioCompanyState{
		app:     app,
		Profile: core.NewSignalFunc(cx, protocol.DefaultStudioProfile(), equalStudioProfile),
		Loaded:  core.NewSignal(cx, false),
		Settled: core.NewSignal(cx, false),
	}
}

func equalStudioProfile(a, b protocol.StudioProfile) bool {
	if !slices.Equal(a.Leads, b.Leads) {
		return false
	}
	a.Leads, b.Leads = nil, nil
	return reflect.DeepEqual(a, b)
}

// Supported reports whether the connected host keeps a company profile.
func (c *StudioCompanyState) Supported() bool {
	return c.app.ServerInfo.Get().Features.StudioProfile
}

// CanEdit reports whether this client may change the company profile and limits, which need daemon.manage.
func (c *StudioCompanyState) CanEdit() bool {
	info := c.app.ServerInfo.Get()
	return info.Features.StudioProfile && info.Access.Allows(protocol.PermDaemonManage)
}

// SetupDue reports that the connected host has never saved a company and this client may set it up.
func (c *StudioCompanyState) SetupDue() bool {
	return c.CanEdit() && c.Loaded.Get() && c.Profile.Get().Revision == 0
}

// reset forgets the previous host's company when the app switches hosts.
func (c *StudioCompanyState) reset() {
	c.Profile.Set(protocol.DefaultStudioProfile())
	c.Loaded.Set(false)
	c.Settled.Set(false)
	c.limits = protocol.StudioLimits{}
}

// load reads the company of a freshly connected client. It runs on the connection goroutine.
func (c *StudioCompanyState) load(cl *client.Client) {
	if !cl.ServerInfo().Features.StudioProfile {
		c.app.Scope.Post(func() {
			if c.app.Client() != cl {
				return
			}
			c.Profile.Set(protocol.DefaultStudioProfile())
			c.Loaded.Set(false)
			c.Settled.Set(true)
		})
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		op, err := cl.StudioOperations(ctx)
		c.app.Scope.Post(func() {
			if c.app.Client() != cl {
				return
			}
			if err == nil {
				c.adopt(op)
			}
			c.Settled.Set(true)
		})
	}()
}

// Refresh reads the company again from the connected host.
func (c *StudioCompanyState) Refresh() {
	if cl := c.app.Client(); cl != nil {
		c.load(cl)
	}
}

// adopt takes the company and limits from a read of the connected host. A read is authoritative, so it replaces even a newer revision: the host's data may have been reset since this client last read it, and only the read can bring the client back in step.
func (c *StudioCompanyState) adopt(op protocol.StudioOperations) {
	c.limits = op.Limits
	c.Profile.Set(op.Profile)
	c.Loaded.Set(true)
}

// apply adopts a pushed or saved profile unless a newer one already arrived.
func (c *StudioCompanyState) apply(p protocol.StudioProfile) {
	if c.Loaded.GetUntracked() && p.Revision < c.Profile.GetUntracked().Revision {
		return
	}
	c.Profile.Set(p)
	c.Loaded.Set(true)
}

// handleEvent applies bot.studio.profile.changed.
func (c *StudioCompanyState) handleEvent(data json.RawMessage) {
	var p protocol.StudioProfile
	if json.Unmarshal(data, &p) != nil {
		return
	}
	c.app.Scope.Post(func() { c.apply(p) })
}

// Save writes v, whose Revision must be the one it was read at, and hands the saved profile or the daemon's refusal to done on the UI thread. A refusal reads the profile again, so a retry carries the current revision.
func (c *StudioCompanyState) Save(v protocol.StudioProfile, done func(protocol.StudioProfile, error)) {
	cl := c.app.Client()
	if cl == nil {
		done(v, errors.New(locales.DaemonNotConnected(c.app.Scope)))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		saved, err := cl.SetStudioProfile(ctx, v)
		c.app.Scope.Post(func() {
			if c.app.Client() != cl {
				done(v, errors.New(locales.DaemonNotConnected(c.app.Scope)))
				return
			}
			if err != nil {
				c.Refresh()
				done(v, err)
				return
			}
			c.apply(saved)
			done(saved, nil)
		})
	}()
}

// SaveLimits applies change to the host's Studio limits as last read here, keeping every limit change leaves alone, and hands the daemon's refusal to done on the UI thread.
func (c *StudioCompanyState) SaveLimits(change func(*protocol.StudioLimits), done func(error)) {
	cl := c.app.Client()
	if cl == nil {
		done(errors.New(locales.DaemonNotConnected(c.app.Scope)))
		return
	}
	v := c.limits
	v.Departments = maps.Clone(v.Departments)
	change(&v)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		saved, err := cl.SetStudioLimits(ctx, v)
		c.app.Scope.Post(func() {
			if c.app.Client() != cl {
				done(errors.New(locales.DaemonNotConnected(c.app.Scope)))
				return
			}
			if err != nil {
				c.Refresh()
				done(err)
				return
			}
			c.limits = saved
			done(nil)
		})
	}()
}
