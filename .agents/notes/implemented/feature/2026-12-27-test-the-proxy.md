# Agent Note: Test the proxy

Status: implemented

## Problem

A proxy could be entered in Settings > Daemon, but nothing said whether it works. A typo or a wrong password showed only as an agent that failed later, with an error of its own.

## Decision

- `proxy.test.request` asks one host through the configured proxy and answers with the time it took or the reason it failed. Settings > Daemon has a Test button for it below the proxy, and `kaji daemon proxy-test` does the same.
- The host asked is one the user talks to anyway: `api.anthropic.com` with Claude Code installed and enabled, else `chatgpt.com` with Codex, else `api.github.com`. The first two tell a client the address and country it came from, so the result has them without asking a service made for that. GitHub does not, and then the result has only the time.
- The request carries no account and no key, and goes through the proxy even when the host is one that is reached directly otherwise.
- The password is used and never returned: the result names the proxy without it, and errors pass the redactor.
- The app shows a result only for the address it was made with, so one for an earlier address does not stand beside a new one.

## Alternatives considered

- A service that returns the address of a caller, as such tests often use: a new third party would learn when and from where somebody uses Kaji.
- Testing an address before it is saved: its password would have to travel and be handled in a second place.

## Consequences

- A proxy that lets through only some hosts can pass here and still refuse another service.
- The time includes connecting and signing in to the proxy, so it is longer than that of a later request.

## Verification

- `TestTest` in `packages/daemon/proxyenv` goes through a proxy with a password to a TLS server, with a wrong password and without a proxy. `TestProxyTest` in `packages/daemon/server` checks the reply of the daemon. The scenario `TestKajiAcceptSettings` presses Test with a proxy that turns everybody away.
- Not tried: a real proxy on the internet.
