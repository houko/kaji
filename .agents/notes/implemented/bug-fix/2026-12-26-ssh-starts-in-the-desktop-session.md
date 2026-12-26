# Agent Note: Over SSH, a Mac's daemon starts in the desktop session

Status: implemented

## Problem

macOS puts every process in a launchd session. One that is started over SSH is in the "Background" session, where the login keychain cannot be read (`security show-keychain-info` ends with 36) and nothing can ask the user. A daemon that Kaji set up over SSH, and every agent under it, was in there. Claude Code and others keep their login in the keychain, so they asked for a login although the user was logged in at that Mac. Only a daemon that is installed as a service was in the desktop session, and that is off by default.

## Decision

- **`kaji daemon start` runs itself again in the desktop session** when it is in the "Background" session (`service.StartInDesktopSession`). It gives launchd a job for `gui/<uid>` that calls the same command, waits for its end and takes the job away. The daemon it started keeps running, in the desktop session.
- **Nothing is installed.** The definition lies in a temporary directory for a moment and there is no `KeepAlive`, so after a restart of the Mac the daemon is gone, as before. What "as a service" means does not change.
- **The environment goes along**, as the daemon had it before, without `SSH_*` and `XPC_*`: the desktop session has its own SSH agent, which outlives the connection. The definition can hold secrets this way, so only the user can read the file, and it is deleted once launchd has read it.
- **It starts as before** when nobody is logged in at the Mac, when launchd refuses the job and on other systems.

The script of the SSH setup calls `kaji daemon start` and needs no change. It also works for someone who types the command over SSH.

## Alternatives considered

- **The daemon itself as the job**: launchd would name it and stop it at logout. Updates replace the daemon's process, and launchd would take the end of the first one for the end of the job.
- **Install the service by default**: it has the right session already. It also starts the daemon at every login, which the user did not ask for.
- **`launchctl asuser`**: it needs root.

## Consequences

- With nobody logged in at the Mac, agents still cannot read the keychain.
- A daemon that already runs keeps its session, also through `kaji daemon restart`, until it is stopped and started again.
- `kaji daemon swap`, typed over SSH, still starts the other build in the session of the shell.

## Verification

`TestDaemonStartOverSSHRunsInTheDesktopSession` runs the command and a real daemon against a stand-in for `launchctl`. On a Mac with macOS, a job given to `gui/<uid>` over SSH left a process behind that was in the "Aqua" session and read the keychain after the job was taken away.
