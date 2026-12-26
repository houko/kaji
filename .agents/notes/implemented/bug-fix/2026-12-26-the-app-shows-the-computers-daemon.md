# Agent Note: The desktop app shows the daemon of its computer

Status: implemented

## Problem

A swarm sent to the daemon of a MacBook Pro was visible with `kaji` and from other computers, and never appeared in the desktop app that was open there. Each client looked for "the local daemon" in its own way:

- The app looked only in the Kaji home its own environment names, else `~/.kaji`. An app variant such as Kaji Studio has `KAJI_HOME` in its `Info.plist` and a daemon of its own there. It showed that one and did not mention the other. This is what happened on the MacBook Pro: the service's daemon listened on port 6767 with `~/.kaji`, and Kaji Studio showed its own on port 17687.
- The installed service (launchd or systemd) can run its daemon with any `--home`. Nothing read that. If the default home had a daemon too, for instance one the app started earlier on another port, the app went on showing that.
- A daemon that needed more than a second for `/health`, as on a computer full of building sessions, did not count as running, and the app reported a failed start.
- An app and a service that both start at login raced. The app could start a daemon before the service had one.

## Decision

`service.HostHome` in `packages/daemon/service` is the one answer to "which daemon is this computer's": the home of the installed service if its daemon runs, else `~/.kaji` if a daemon runs there, else the service's home. It reads `--home` from the service definition and the PID record in the home. It never reads the environment, so all clients of a user get the same answer.

- **Every app** attaches to that daemon in `localdaemon.Launch`, also one whose environment names a home of its own (`KAJI_HOME`, `PASEO_HOME`), and also when a daemon runs in that home. If the service's process is up without a daemon yet, it waits up to 15 seconds for it.
- **An app's own home** is a choice of the user, made in Settings > Daemon > Kaji home and saved per app (`kaji.daemon.ownHome`). It is also what the app falls back to when the computer has no daemon running. `AppState.WatchHostDaemon` compares the shown daemon with `HostHome` after each launch and every 10 seconds. While they differ, a notice in the sidebar and Settings name both homes, and one press switches. If the user did not choose this, because the computer's daemon came up later, a toast that stays says it too.
- **`kaji --app` and `kaji ui`** find an app by its environment, which names its own home. An app that shows another home's daemon writes that home and its PID to `shown-home.json` in its own home (`service.PublishShownHome`), and the CLI follows it.
- **CLI**: without `--home`, `--host` or the environment variables, commands that talk to a daemon use the same daemon.
- **Foreign daemons**: a daemon in a home that is not the app's own is always `ModeExternal`. The app must never stop, update or replace it. The app also must not install or remove the user service while that runs another home, since a user has only one.
- **Switching** clears the lists as a switch between hosts does, because both daemons are the host `local`. The daemon that the app leaves keeps running with its sessions.
- **Busy daemons**: a daemon whose process exists gets 10 seconds to answer before the app looks further.

## Alternatives considered

- **Keep an app with `KAJI_HOME` on its home and offer the switch**: a first version did this, to keep Kaji Studio rehearsals away from real sessions. The user who opens Kaji Studio then still misses the sessions until they read a notice, which is the reported bug.
- **Always attach, without a way back**: there would be nothing to explain or to switch. The sessions that Kaji Studio already has in its own home would be out of reach.
- **Merge the lists of both daemons in the app**: nothing would be missing. Two daemons would still schedule, update and place work separately on one computer, and every action would need to know its daemon.
- **Trust whatever answers on port 6767**: it needs no discovery. The port says nothing about whose daemon answers, the service can listen elsewhere, and without the home the app has no credential for a daemon with a password.
- **Let each daemon register itself in a file outside its home**: it would also find daemons without a service. Daemons already installed would stay invisible until their update, and the service definition already holds the fact.

## Consequences

- The app, the CLI and other computers see the same sessions, swarms and canvas pointers of a computer without any configuration.
- On a computer with a service in one home and a daemon in `~/.kaji`, a bare `kaji ls` now shows the service's sessions. Commands that manage a home, such as `kaji daemon stop`, still act on the default home unless `--home` names another one.
- A daemon started by hand with `--home` elsewhere is not the computer's daemon. The app finds it only on the default port, as before.
- `KAJI_HOME` alone no longer isolates a desktop app from the computer's daemon. A development app that must stay apart is started with `KAJI_DAEMON_URL` or another `HOME`, as `kaji lab` does, or is set to its own home in Settings.
- Kaji and Kaji Studio normally share a daemon now, so `--app` with both open names one home, and commands that need one of the two apps ask for more, as they did for apps that share a home.
- On Windows there is no user service, so `~/.kaji` is the only candidate.
- A changed format of the service definition has to be readable by `definedHome`, which `TestDefinedHomeReadsWhatInstallWrote` checks against `RenderPlist` and `RenderUnit`.
- A daemon that an earlier Kaji Studio started in its own home is neither stopped nor used by the new one. That costs an idle process and never ends a session unasked.

## Verification

`TestHostHome` covers which home wins. The tests in `apps/kaji/internal/localdaemon/host_desktop_test.go` cover attaching with and without a home of the app's own, choosing that home, the wait at login, a slow daemon and the credential. `TestKajiServiceDaemonFound`, `TestKajiDaemonHomeSwitch` and `TestKajiDaemonComesUpLater` run the app against real daemons. The first two start a swarm from another client, whose workers and pointers have to appear in the app.
