# Agent Note: A proxy for sessions and the daemon

Status: implemented

## Problem

Behind a company proxy or a local one such as Clash, agents could reach their services only when the daemon happened to be started from a shell that names the proxy. A daemon started by the system, or on another computer, has no such shell, and nothing in Kaji could name a proxy.

## Decision

- `proxy.url` and `proxy.bypass` in config.yaml, and Settings > Daemon, name an HTTP, HTTPS or SOCKS5 proxy and the hosts reached without it. Without one, the environment the daemon was started with counts, as before.
- `packages/daemon/proxyenv` sets the usual variables (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY`, in both cases, and `NODE_USE_ENV_PROXY` for Node's own fetch) in the daemon's environment, which every agent, terminal, script and git command inherits. This machine is always reached directly.
- The daemon's own requests ask the setting each time: `http.ProxyFromEnvironment` reads the environment once per process.
- A password given with the address goes to the sealed secret store and is kept for exactly that address. config.yaml, clients, the diagnostic report and `kaji daemon config get` have the address without it, and one written into config.yaml by hand is moved out when the daemon reads the file. Output that secrets are hidden in hides it too, also the way an address spells it (`p%40ss$word` for `p@ss$word`). Every other secret is hidden in that form as well now, such as the password of a database in a connection address.
- A change applies at once to what starts afterwards. A session's worker keeps its environment, so an idle one is replaced before its next turn, and a running turn ends with the proxy it began with.

## Alternatives considered

- Following the proxy set in the operating system: the daemon also runs on servers without one, automatic configuration files need a JavaScript engine, and programs that agents run do not follow it either.
- A forwarder on this machine that adds the password, so that programs never see it: every program of every user on the machine could then use the proxy without signing in, and sessions that outlive a daemon would lose their way out.
- A field of its own for the password: an address with a password is what people are given and paste.

## Consequences

- Programs the daemon starts can read the password in their environment, as they can read the secrets of a workspace.
- Claude Code does not support SOCKS proxies, so it needs an HTTP one.
- Terminals and scripts that already run keep the environment they started with.
- The app's own requests, such as its update check, do not go through it: the setting belongs to the host.

## Verification

- `TestSet` in `packages/daemon/proxyenv` with a proxy that records what it is asked, `TestProxyPasswordStaysOnTheHost` and `TestConfigFromAnOlderClientKeepsTheProxy` in `packages/daemon/server`, `TestNextTurnRunsWithTheNewProxy` in `packages/daemon/agentworker`.
- The scenario `TestKajiAcceptSettings` enters a proxy with a password and sees the host keep it.
