# Agent Note: The daemon completes its own PATH

Status: implemented

## Problem

A daemon that launchd, systemd or a command over SSH starts has no shell profile behind it. The service file keeps the PATH of whatever installed it, which can be as short as `/usr/bin:/bin:/usr/sbin:/sbin`. Provider CLIs in `~/.local/bin` or `/opt/homebrew/bin` were then shown as not installed, and placement passed the host over because the provider was not ready. Only the desktop app read the login shell's environment, and only for the daemon it starts itself.

The deploy service extends the PATH too, for the sign-in programs of a kubeconfig. That covered the two folders by accident and only once the service was made, after the workers of sessions had been taken up, and it left out the folders of other installers, such as `~/.opencode/bin` and `~/.bun/bin`.

## Decision

- **The daemon appends the usual folders for user-installed programs to its PATH when it starts** (`toolpath.Augment`, called by `prepareDaemonEnv`). Sessions, terminals, git and `gh` inherit the result. It takes `login.ExtendPath` of nsgo-deployer, which the deploy service uses, and adds the folders that one lacks.
- **What the PATH has stays first and in its order.** A program that was found before is never replaced by another one.
- **Folders are added whether they exist or not**, so a CLI that is installed later is found without a restart.
- **The balancer and each daemon behind it do this.** After an update the balancer can still be of a version that does not.
- The commands that run a daemon do it, not `server.Start`: tests and demos start daemons inside a process that is not theirs.

## Alternatives considered

- **Write a longer PATH into the service file**: the environment would be visible in one place. Services that are installed already would keep the short one until someone installs them again, and a daemon started over SSH has no such file.
- **Read the login shell's environment, as the desktop app does**: it also finds folders of version managers such as nvm. A profile can take seconds, wait for input or fail without a terminal, and the start of a service would depend on it.
- **Look into these folders only when a provider is searched**: the PATH stays as it was. Tools that a provider starts, such as `node`, would still be missing.

## Consequences

- Services that are installed already work after an update, without a new installation.
- Folders that only a shell profile knows, such as those of nvm, are still missing. The binary path in the provider's settings, or installing the service from a terminal, covers them.
- A program that exists only in one of these folders can now be found where it was not before.

## Verification

`toolpath_test.go` covers the folders, the order, repeated calls and a program that is installed later. `session_env_test.go` starts from the short PATH of a service. By hand, a daemon with `PATH=/usr/bin:/bin:/usr/sbin:/sbin` listed OpenCode in `~/.opencode/bin` and Pi in `~/.bun/bin` as unavailable before the change and as ready after it.
