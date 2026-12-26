# Agent Note: On Linux, Kaji asks logind itself to keep the computer awake

Status: implemented

## Problem

The daemon kept a Linux computer awake with the helper `systemd-inhibit --what=idle:sleep`, and took the lock for held as soon as the helper had started. logind lets only somebody who sits at the computer block sleep. A daemon that was started over SSH or as a service on a server gets "Access denied", the helper ends, and only then did the daemon know. Every request, and every retry, showed "Keeping the computer awake" and the bell of the sidebar for a moment, and the reply to `kaji daemon awake on` said the same. The computer was never kept awake there, not even from the idle suspend, which logind lets everybody block.

Two scenarios of the app depended on what the machine that ran them allowed, and on how fast the helper ended.

## Decision

- **The daemon calls logind's `Inhibit` over D-Bus** (`github.com/godbus/dbus/v5`, which already keeps the screen on while it is watched). The answer is there before the status changes, so "active" always means that the system granted the lock. The lock is an open file, which also goes away when the daemon crashes. No helper process is left.
- **Refused `idle:sleep` falls back to `idle`.** Only a lock on sleep stops the desktops that suspend an idle computer by themselves, so it is tried first. Without a desktop only logind suspends an idle computer, and `idle` stops that.
- **A lock that a desktop can get past is `partial`** in `KeepAwakeStatus`. That is `idle` alone, and also `idle:sleep` before systemd 257, whose logind lets a user suspend the computer against that user's own locks. The setting and the command line then say that a desktop can still put the computer to sleep, and the sidebar says that it is kept awake only partly.
- **The daemon goes on asking while its lock is partial**, with the same growing pauses of up to 5 minutes as after a refusal, and replaces the lock with the one it gets. A daemon that starts at boot gets only `idle`, and logind may grant more once its user has logged in at the computer.
- **When both are refused, or there is no logind**, the setting and the command line say so in plain words, followed by the answer of the system. The daemon tries again with the same growing pauses as before.
- **`server.Options.SleepAssertion` replaces the system's lock in tests**, so the scenarios show the granted and the refused lock on every machine.

## Alternatives considered

- **Let the helper report**: `systemd-inhibit` runs its command only once it has the lock, so a command that prints a line would tell. That keeps two processes and a second program to depend on.
- **Only `idle`**: it matches `caffeinate -i` on macOS, but does not stop a desktop. KDE's PowerDevil takes a logind lock on idle as one on the screen only, and GNOME goes by the inhibitors of its own session and then asks logind to suspend, which only a lock on sleep refuses.
- **Look for a desktop and call `idle` a full lock without one**: a login screen counts too, and either can start later. The sentence with "unless a desktop" is true on every computer.
- **Ask the desktop itself** (`org.gnome.SessionManager`, `org.freedesktop.PowerManagement`) for a lock on the session bus: this would close the gap for desktops, but needs one to be tried on. It is left for later.

## Consequences

- With `idle` alone, somebody who may suspend the computer still can, and so can a desktop that runs there.
- On a desktop with a systemd older than 257 the status stays partial although `idle:sleep` is granted, also under KDE, which respects that lock.
- The daemon waits up to 2 seconds for logind while it takes the lock. A bus that hangs gives an error after that.
- A container without a system bus gets the error, as before without `systemd-inhibit`.

## Verification

`TestInhibitSleep` covers which locks are asked for, which of them are partial and what a refusal says; `TestHolderReplacesAPartialAssertion` that the daemon goes on asking; `TestKajiKeepAwakePartial` and `TestKajiKeepAwakeRefused` what the app shows. On GitHub's Ubuntu 24.04 and 26.04 runners, whose user logind refuses `idle:sleep`, a daemon with `kaji daemon awake on` is listed by `systemd-inhibit --list` with `idle`, with `idle:sleep` some seconds after a polkit rule allows it, and no longer after `off`. No desktop was tried: what GNOME, KDE and logind do with the locks is read from their sources.
