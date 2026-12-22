//go:build !js

package cmdutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// directDialTimeout bounds the direct LAN attempt of a pairing link before falling back to the encrypted relay.
const directDialTimeout = 4 * time.Second

// daemonTarget is a resolved connection plan: dial primary, and if that fails, the optional relay fallback.
type daemonTarget struct {
	primary  client.Options
	fallback *client.Options
}

// effectiveHost returns --host, else $KAJI_HOST. Like Paseo, --home and --host (or KAJI_HOME and KAJI_HOST without an explicit flag) are mutually exclusive.
func effectiveHost(homeFlagSet, hostFlagSet bool) (string, error) {
	if hostFlagSet && strings.TrimSpace(FlagHost) == "" {
		return "", errors.New("--host requires a non-empty value")
	}
	if homeFlagSet && strings.TrimSpace(FlagHome) == "" {
		return "", errors.New("--home requires a non-empty value")
	}
	if homeFlagSet && hostFlagSet {
		return "", errors.New("choose either --home or --host, not both")
	}
	if hostFlagSet {
		return strings.TrimSpace(FlagHost), nil
	}
	if homeFlagSet {
		return "", nil
	}
	envHost := strings.TrimSpace(os.Getenv("KAJI_HOST"))
	if envHost != "" && strings.TrimSpace(os.Getenv("KAJI_HOME")) != "" {
		return "", errors.New("KAJI_HOME and KAJI_HOST are both set; choose --home or --host explicitly")
	}
	return envHost, nil
}

// isPairingLink reports whether a --host value is a pairing offer (link or raw JSON offer) rather than an address.
func isPairingLink(host string) bool {
	h := strings.TrimSpace(host)
	if strings.HasPrefix(h, "{") || strings.HasPrefix(h, "kaji://") || strings.HasPrefix(h, "paseo://") {
		return true
	}
	return strings.HasPrefix(h, "https://") && (strings.Contains(h, "offer=") || strings.Contains(h, "#offer"))
}

// hostToWSURL turns host:port or a ws(s):// URL into the daemon's WebSocket URL.
func hostToWSURL(host string) string {
	if strings.HasPrefix(host, "ws://") || strings.HasPrefix(host, "wss://") {
		return host
	}
	return "ws://" + host + "/ws"
}

// targetFromHost builds the dial plan for an explicit host value.
func targetFromHost(host, token string) (daemonTarget, error) {
	base := client.Options{ClientType: protocol.ClientCLI, AuthToken: token}
	if !isPairingLink(host) {
		base.URL = hostToWSURL(host)
		return daemonTarget{primary: base}, nil
	}
	offer, err := relay.DecodePairingURL(host)
	if err != nil {
		return daemonTarget{}, fmt.Errorf("invalid pairing link: %w", err)
	}
	if offer.TailnetURL != "" {
		return daemonTarget{}, errors.New("open this Tailscale invitation in the native Kaji app")
	}
	if base.AuthToken == "" {
		base.AuthToken = offer.AuthToken
	}
	var relayOpts *client.Options
	if offer.RelayURL != "" && offer.DaemonPublicKey != "" {
		r := base
		r.URL = offer.RelayURL
		r.RelayPublicKey = offer.DaemonPublicKey
		r.RelayServerID = offer.ServerID
		relayOpts = &r
	}
	switch {
	case offer.DirectURL != "":
		direct := base
		direct.URL = offer.DirectURL
		return daemonTarget{primary: direct, fallback: relayOpts}, nil
	case relayOpts != nil:
		return daemonTarget{primary: *relayOpts}, nil
	default:
		return daemonTarget{}, errors.New("pairing link has neither a direct URL nor a relay endpoint")
	}
}

// localWSURL discovers the local daemon from $KAJI_HOME (PID record, then config), falling back to the default port.
func localWSURL() string {
	if cfgMgr, err := config.Open(FlagHome); err == nil {
		if rec, err := cfgMgr.ReadPID(); err == nil && rec.ListenAddr != "" {
			return "ws://" + rec.ListenAddr + "/ws"
		}
		if addr := cfgMgr.Config().ListenAddr; addr != "" {
			return "ws://" + addr + "/ws"
		}
	}
	return "ws://127.0.0.1:6767/ws"
}

func resolveDaemonTarget() (daemonTarget, error) {
	host, err := effectiveHost(globalFlagChanged("home"), globalFlagChanged("host"))
	if err != nil {
		return daemonTarget{}, err
	}
	if host != "" {
		return targetFromHost(host, FlagToken)
	}
	if globalFlagChanged("app") {
		// Never fall back to the configured or default port: another company's daemon may answer there.
		inst, ok, err := control.Find(FlagHome)
		if err != nil {
			return daemonTarget{}, err
		}
		if !ok || !inst.Healthy {
			return daemonTarget{}, fmt.Errorf("the daemon of the running Kaji app is not running (home %s)", FlagHome)
		}
		return daemonTarget{primary: client.Options{URL: "ws://" + inst.ListenAddr + "/ws", ClientType: protocol.ClientCLI, AuthToken: FlagToken}}, nil
	}
	return daemonTarget{primary: client.Options{URL: localWSURL(), ClientType: protocol.ClientCLI, AuthToken: FlagToken}}, nil
}

func dialTarget(ctx context.Context, t daemonTarget, handlers client.EventHandlers) (*client.Client, error) {
	if t.fallback == nil {
		cl := client.New(t.primary, handlers)
		if err := cl.Connect(ctx); err != nil {
			return nil, err
		}
		return cl, nil
	}
	dctx, cancel := context.WithTimeout(ctx, directDialTimeout)
	cl := client.New(t.primary, handlers)
	err := cl.Connect(dctx)
	cancel()
	if err == nil {
		return cl, nil
	}
	relayCl := client.New(*t.fallback, handlers)
	if rerr := relayCl.Connect(ctx); rerr != nil {
		return nil, fmt.Errorf("direct connection failed (%v); relay connection failed: %w", err, rerr)
	}
	return relayCl, nil
}

// TerminalQR renders a pairing link as a compact QR code made of half-block characters.
func TerminalQR(link string) (string, error) {
	qr, err := qrcode.New(link, qrcode.Medium)
	if err != nil {
		return "", err
	}
	return qr.ToSmallString(false), nil
}

// RootFlagChanged lets helpers ask whether a persistent root flag was set explicitly.
var RootFlagChanged func(name string) bool

func globalFlagChanged(name string) bool {
	if RootFlagChanged == nil {
		return false
	}
	return RootFlagChanged(name)
}
