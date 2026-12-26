# Agent Note: Adding a host once makes it known to the whole fleet

Status: implemented

## Problem

A connected host was a record of the one daemon it was added on. With six computers, one of them listed the five others and the five listed nobody, so `kaji host ls`, `kaji cluster load`, the status page and placement gave another answer on each computer. A full mesh took one `kaji host add` for each ordered pair, 30 in that fleet, and again for each computer that joined or left.

## Decision

Two linked daemons exchange what they know about the fleet, in both directions over the one link, whichever side opened it (`hub.Fleet`, `hub.fleet.sync.request`). A user adds a host on any daemon, and every daemon ends with the same list.

- **What decides membership** is two times for each `serverId` in the table `fleet_members`: when a user last added the daemon and when a user last removed it. Each daemon keeps the highest it hears of, so all agree in whatever order the messages arrive. An action of the user always outdates what is there, also when another clock runs ahead.
- **A removal is for the fleet.** `kaji host rm` removes the host everywhere, and its row stays, or a daemon that was offline would bring it back. The removed daemon forgets the hosts it was told about, keeps those its user added, and has no say in the fleet until somebody adds it again.
- **When**: 0.3 seconds after a link comes up or the fleet changes, to those that have not heard the current state, and every two minutes to all.
- **How to reach the daemon that opened the link** is not visible from the other side, since SSH ends on the loopback interface. It lists its Tailscale addresses and the one its packets leave from, each over SSH if it accepts SSH. A WebSocket address is not among them, because from the network it needs a credential (see [who a daemon takes for its owner](../architecture/2026-12-26-who-a-daemon-takes-for-its-owner.md)). The other side tries them and keeps the first at which that `serverId` answers. The same search repairs a learned host whose address stopped working.
- **An SSH alias is resolved** with `ssh -G` before it is shared, because it only means something in the config it is from. Loopback addresses are never shared.
- **No credential is ever shared.** A host with a password, an AnyTLS address or a key file of its own stays on the daemon it was added on. An `ssh://` address gives nothing away: whoever learns it still needs a key that the host accepts.
- **Cloud nodes stay out** in both directions. One daemon pays for them and holds their keys, and what runs on them should not reach the user's other computers.
- **`FromFleet` marks a learned host.** What the user adds or readdresses is the user's own: it replaces a learned record of the same daemon, and no search changes its address.
- **`private_hosts: true`** in `config.yaml` keeps a daemon out of all this. Clients can neither see nor set it, so a connected daemon cannot turn it off.

## Alternatives considered

- **`kaji host add` registers the new host on every other one**: no protocol between daemons. It misses hosts that are offline at that moment, does nothing for fleets that exist, and has to be repeated for removals.
- **Show the hosts of connected daemons without linking to them**: one list with no new links. A daemon could show those hosts but not place work on them, move sessions there or read their load without a second hop, which routes refuse on purpose.
- **One leader that holds the list**: no merging. The fleet then depends on one computer being awake, and laptops are not.
- **Find daemons on the tailnet**: no first link needed. Not every host is on Tailscale, and being on a network is not the user's consent to connect.
- **Share passwords too**: hosts with a password would mesh as well. Each computer would then hold the passwords of all, and a stolen one opens every host instead of those it was given.

## Consequences

- A fleet that exists meshes by itself once the daemons are updated. Daemons without `FleetSync` are skipped and join when they are updated.
- Every daemon keeps a link to every other one, so a fleet of six has 30 links, five on each computer, where it had five.
- A daemon that one daemon trusts can make the others try to connect to addresses it names, and automatic placement may use such a host. Someone who links computers they do not trust alike sets `private_hosts`.
- Where the keys for SSH are missing, a host is listed as offline with the error of SSH. Kaji does not hand out keys.
- A name given on one daemon goes along when a host is first learned. Renaming it or turning it off later stays local.

## Verification

`packages/daemon/server/fleet_sync_test.go` runs up to five daemons: joining through any member, removal and return, a daemon that was away during a removal, records from before this version, credentials and private daemons, wrong first addresses, and a host the user adds over a learned one.
