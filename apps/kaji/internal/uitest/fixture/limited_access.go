//go:build !js

package fixture

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StudioReaderPermissions is the grant of a device that reads the host's workspaces and Studio but may not manage the daemon: the Viewer preset, without daemon.manage.
var StudioReaderPermissions = []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceRead}

// ReturningClientStorage is the storage of a client that finished onboarding and has seen the latest release and key changes, so no first-run sheet opens unless a host asks for its company.
func ReturningClientStorage() nsgotest.Option {
	return EnglishStorage(map[string]string{
		"kaji.onboardingCompleted": `{"version":0,"value":true}`,
		"kaji.lastSeenRelease":     fmt.Sprintf(`{"version":0,"value":%q}`, changelog.Latest()),
		"kaji.keymapNoticeSeen":    `{"version":0,"value":true}`,
	})
}

// StartShellTestAppAs starts the root shell talking to d as a paired device that holds only perms. The app opens on a home daemon of its own whose company is set up, as a returning client (ReturningClientStorage), then pairs with d through Add host from the invitation link d's owner shares, as a second computer does. From then on d is the active host and every request the app sends it carries the device credential d issued for perms, so the app sees d exactly as that device would. The first-run sheets are not skipped: whatever d makes the app show for this device is on screen when this returns.
func StartShellTestAppAs(t *testing.T, d *server.Daemon, perms []protocol.DaemonPermission, extra ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	home := StartTestDaemon(t)
	SetUpCompany(t, home)
	app := StartShellTestAppOn(t, home, state.BootOptions{}, append([]nsgotest.Option{ReturningClientStorage()}, extra...)...)
	app.WaitFor("id:home-surface", 8*time.Second)
	OpenFromMore(app, "nav-more-add-host")
	PairLimitedDevice(t, app, d, "Limited device", perms)
	return app
}

// PairLimitedDevice invites a device named name holding perms to d and pairs app with it through the Add host dialog, which must be opening, pasting the invitation link as a user would. It returns the paired device once d lists it online, which is after d admitted the app's session with perms.
func PairLimitedDevice(t *testing.T, app *nsgotest.App, d *server.Daemon, name string, perms []protocol.DaemonPermission) protocol.AccessPrincipal {
	t.Helper()
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Label: name, Permissions: perms})
	if err != nil {
		t.Fatal(err)
	}
	if inv.Link == "" {
		t.Fatalf("invitation for %s has no pairing link: %+v", name, inv.Offer)
	}
	app.WaitFor("id:add-host-url", 3*time.Second)
	// A phone asks only for the link.
	if app.Exists("id:add-host-name") {
		app.Type("id:add-host-name", name)
	}
	app.Type("id:add-host-url", inv.Link)
	app.Press("id:add-host-submit")
	app.WaitForGone("id:add-host-dialog", 5*time.Second)
	owner := DialTestDaemon(t, d)
	var device protocol.AccessPrincipal
	app.WaitUntil(10*time.Second, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		devices, err := owner.ListPrincipals(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range devices {
			if p.Name == name && p.Online {
				device = p
				return true
			}
		}
		return false
	})
	if got := protocol.NormalizePermissions(device.Permissions); !slices.Equal(got, protocol.NormalizePermissions(perms)) {
		t.Fatalf("%s was admitted with %v, want %v", name, got, perms)
	}
	return device
}
