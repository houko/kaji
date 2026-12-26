# Agent Note: Who a daemon takes for its owner, and who sees how it signs in to its hosts

Status: implemented

## Problem

A daemon answers on several paths: the socket, `/mcp/sessions`, the pages, `/hooks/activity` and the links to other daemons. Each one has to answer the same two questions the same way: is this client the owner without a credential, and may it see the credentials the daemon itself holds.

## Decision

- **Only the daemon's own computer needs no credential.** A daemon without a password takes a client for its owner when the request comes straight from the same computer (`isLocalRequest`: a loopback peer, a loopback `Host` and no forwarding header). The socket, before and after its hello, `/hooks/activity`, `/mcp/sessions` and the pages share this rule. Everyone else presents the password, a paired device's credential or an invitation. `connMeta.onThisComputer` carries the answer for a socket, and managing Tailscale asks it too.
- **The local credential counts from any address.** A command on the same computer reaches a daemon that listens on one LAN address from that address, and only the daemon's user can read the file.
- **A refused client is told to pair.** The error has the words "device credential", by which the apps already in use offer to pair again.
- **A pairing link names an address that can be dialed.** With a wildcard `listen` it holds an address of the computer, one on the LAN if there is any.
- **Sign-ins to connected hosts need `daemon.manage`.** `hostsFor` leaves the token and what the address holds of a password or a query out of every answer and event for a session without it. When such a session changes the address of a host, the saved token does not go along. Opening a routed session, the other way to act with these credentials, asks for the same permission.
- **A link between daemons can be paired.** `kaji host add` takes the invitation of a pairing link, and the link saves the credential it gets in return, because an invitation works once.
- **A network tunnel ends with the grant it was opened with**, when its device is revoked or loses `tunnel.manage`.

## Alternatives considered

- **Refuse to listen on a network without a password**: one check at the start. It breaks computers whose devices are all paired, and says nothing about a proxy in front of a loopback address.
- **A setting that keeps a network open**: no one has to pair again. Every path would have to know it, and a paired device is one scan of a QR code.
- **Trust private address ranges**: nothing changes at home. A LAN also has guests and devices that run foreign code.
- **Never send host sign-ins to clients**: the narrowest rule. The app connects to a host the user picks from the daemon's list with them, which would have to go through routed sessions first.

## Consequences

- A phone, a browser or another daemon on the network is paired once, or uses the password.
- A container without `KAJI_PASSWORD` answers clients outside it only when they are paired, because a published port does not look like the same computer. The entrypoint says so.
- Behind a proxy on the same computer the daemon needs a password, because not every proxy says that it forwards.
- A session without `daemon.manage` sees the connected hosts and their state, and cannot connect to them with the daemon's sign-in.

## Verification

`TestAdmissionByOrigin` goes through every origin with every credential, with and without a password, because the paths are easy to get right one by one and wrong together. `TestHostSignInsNeedDaemonManage` covers every answer and event that carries hosts. `TestHostLinkKeepsItsPairing` restarts a daemon, since a link that kept the used invitation works until then.
