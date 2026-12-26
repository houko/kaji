package state

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pushPlatformWebhook is the Platform of a push device that is an address and not a phone.
const pushPlatformWebhook = "webhook"

// PushState changes where the active host sends notifications while no Kaji window shows them. The list itself is AppState.PushDevices. Every done runs on the UI goroutine after the call has returned, and may be nil.
type PushState struct{ app *AppState }

// call runs do with the active host's client and tells done how it went.
func (p *PushState) call(timeout time.Duration, do func(context.Context, *client.Client) error, done func(error)) {
	s := p.app
	finish := func(err error) {
		if done != nil {
			s.Scope.Post(func() { done(err) })
		}
	}
	cl := s.Client()
	if cl == nil {
		finish(errNotConnected)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		finish(do(ctx, cl))
	}()
}

// Register adds device, or replaces the one with its token. Without preferences of its own it gets this device's. Runs on the UI goroutine.
func (p *PushState) Register(device protocol.PushDevice, done func(error)) {
	if device.Preferences == nil {
		p.app.Scope.Untrack(func() {
			prefs := p.app.NotificationPreferences()
			device.Preferences = &prefs
		})
	}
	p.call(8*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.RegisterPushDevice(ctx, device)
		if err == nil {
			p.app.RefreshTunnelsAndHub()
		}
		return err
	}, done)
}

// NewWebhookToken makes the token of a webhook. It goes with every notification, so the receiver knows that the host sent it.
func NewWebhookToken() string { return pushPlatformWebhook + "-" + uuid.NewString() }

// RegisterWebhook has the host send notifications to address, listed under name. Another try after a failure takes the same token (NewWebhookToken), since the host may have added the address before its answer was lost. The address gets the events that are switched on here now, also while this device itself is paused. Runs on the UI goroutine.
func (p *PushState) RegisterWebhook(token, name, address string, done func(error)) {
	s := p.app
	if !ValidPushAddress(address) {
		if done != nil {
			s.Scope.Post(func() { done(errors.New(locales.PhNotifyPushBad(s.Scope))) })
		}
		return
	}
	var prefs protocol.NotificationPreferences
	s.Scope.Untrack(func() { prefs = s.NotificationPreferences() })
	prefs.Enabled = true
	p.Register(protocol.PushDevice{
		Token:       token,
		Platform:    pushPlatformWebhook,
		DeviceName:  strings.TrimSpace(name),
		EndpointURL: strings.TrimSpace(address),
		Preferences: &prefs,
	}, done)
}

// Refresh reads the list again, which another client may have changed.
func (p *PushState) Refresh(done func(error)) {
	s := p.app
	p.call(8*time.Second, func(ctx context.Context, cl *client.Client) error {
		devices, err := cl.ListPushDevices(ctx)
		if err == nil {
			s.Scope.Post(func() {
				// The app may show another host by now.
				if s.Client() == cl {
					s.PushDevices.Set(devices)
				}
			})
		}
		return err
	}, done)
}

// Test sends title and body to every push device and tells done how many took it.
func (p *PushState) Test(title, body string, done func(sent int, err error)) {
	sent := 0
	p.call(10*time.Second, func(ctx context.Context, cl *client.Client) (err error) {
		sent, err = cl.TestPushNotification(ctx, title, body)
		return err
	}, func(err error) {
		if done != nil {
			done(sent, err)
		}
	})
}

// Unregister removes the device with token. The list is read again even after a failure, as the device may be gone already.
func (p *PushState) Unregister(token string, done func(error)) {
	p.call(8*time.Second, func(ctx context.Context, cl *client.Client) error {
		err := cl.UnregisterPushDevice(ctx, token)
		p.app.RefreshTunnelsAndHub()
		return err
	}, done)
}

// ValidPushAddress reports whether address, but for spaces around it, is one the host can send notifications to.
func ValidPushAddress(address string) bool {
	u, err := url.Parse(strings.TrimSpace(address))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// PushDeviceName is what a push device is called: its name, the host of its address, or the beginning of its token. Whoever has the token can pass for the host or send to the phone, so it never shows whole.
func PushDeviceName(d protocol.PushDevice) string {
	if name := strings.TrimSpace(d.DeviceName); name != "" {
		return name
	}
	if u, err := url.Parse(strings.TrimSpace(d.EndpointURL)); err == nil && u.Host != "" {
		return u.Host
	}
	r := []rune(d.Token)
	return string(r[:min(24, len(r)*2/3)]) + "…"
}
