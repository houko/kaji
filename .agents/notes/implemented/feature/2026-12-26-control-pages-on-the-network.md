# Agent Note: The control and status pages have a port of their own for the network

Status: implemented

## Problem

The state of the [control center](2026-12-26-control-center.md) and the `/status` page are wanted on a phone, over the LAN or Tailscale. The daemon's port is on loopback by default. Opening it to a network opens all of the daemon: without a password everyone who reaches it is the owner, and with one the phone has to hold a password that can do everything.

## Decision

`control_center.listen` is the address of a second HTTP listener that serves `/control`, `/status` and their JSON, and nothing else of the daemon.

- **An address that is not loopback needs a token.** `admitPageReader` accepts a link or a paired device with `daemon.read`, whether or not the daemon has a password. It refuses the password and the local credential, because the connection can be plain HTTP. A tailnet peer needs a token too. No setting turns this off.
- **A link is a principal** of the kind `web_link` with the prefix `kji_web_`. It holds only `daemon.read`, always expires (90 days by default, at most 365) and is listed and revoked with the paired devices. `Daemon.admit` refuses the prefix before it looks at the password, so a link never opens a socket, not even on a daemon without a password. To create one takes `access.manage` and `daemon.read`.
- **The token is in the URL fragment**, which browsers do not send, so it is in no request line, proxy log or `Referer`. The page moves it to `localStorage` and removes it from the address bar and the history. A typed password goes to `sessionStorage`, and is not sent to a port that answers with `Kaji-Sign-In: link`.
- **On the daemon's own port** the rules of a client's hello apply, with one difference: a daemon without a password shows the pages without a token to its own computer only (`isLocalRequest`), not to a LAN address or through a proxy.
- **An exposed listener takes any `Host`**, so MagicDNS names work without configuration. A page that rebinds its name to this address has no token, so it reads nothing. A loopback listener can admit without a token and keeps the check of `hostnames`.
- **The pages run only their own code.** The Content-Security-Policy of `/control` names the hashes of its one style and one script. That of the [status page](2026-12-26-status-page-explains-the-fleet.md) allows files of the daemon only, which are served below `/status/` without a token because they hold no data. Everything a host reports goes in as text.
- **Failed tokens are throttled** per address, with those behind a proxy counted apart. A request without a token does not count, because that is how the page asks whether it needs one.
- **The listener follows the config** within 5 seconds, and at once when a client asks for the addresses. A failed bind is reported and tried again, because a Tailscale address can come up after the daemon and a daemon being replaced holds the port for a while.
- **The embedded Tailscale node** serves the pages while `control_center.listen` covers every address.

## Alternatives considered

- **Use the daemon's own `listen`**: no second port. It opens sockets, MCP and webhooks together with the page, and on a daemon without a password that is remote control for the whole network.
- **Accept the password on the network**: nothing to create. It can do everything and would cross a LAN in the clear every 5 seconds; a stolen link can only read, and is revoked alone.
- **Trust tailnet peers without a token**: convenient. A tailnet can be shared with other people and with machines that run untrusted code, and pairing already does not trust it.
- **A cookie for the session**: scripts cannot read it. It brings CSRF rules and sign-in state on the server, and cookies are shared by all ports of a host. The policy leaves no foreign script that could read the storage.
- **TLS on the listener**: would protect a LAN. A self-signed certificate shows a warning on every phone and teaches people to click through it. Tailscale or an HTTPS proxy, whose address `control link --url` takes, give a certificate that browsers accept.
- **Answers to sessions from the page**: useful on the way. The token would have to be able to write, and the Kaji phone app does this with a paired device.

## Consequences

- One setting and one QR code open the page on a phone, and losing that phone costs read access until the link is revoked.
- On a LAN without TLS, someone who can read the traffic gets the titles of sessions and tasks and a token to read them later. The CLI warns about it.
- `/status` on a daemon without a password that is reached by its LAN address, a tunnel or a published container port needs a link; it was open to everyone who could reach it.
- A daemon without a password whose own `listen` is on the network still gives sockets to everyone. The page changes nothing about that.

## Verification

`control_pages_test.go` in `packages/daemon/server` checks who may read, for every kind of credential, from loopback, the LAN and the tailnet, with and without a password, because a mistake in one combination is an open daemon. It also checks that the exposed port has no other route, that a link opens no socket, and that the listener follows the config. `TestCLIControlCenter` covers the commands.
