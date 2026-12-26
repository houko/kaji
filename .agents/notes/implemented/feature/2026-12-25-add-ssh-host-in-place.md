# Agent Note: The add dialog stays open until the SSH host answers

Status: implemented

## Problem

The dialog closed as soon as an SSH host was saved. Whether the host could be reached, whether `ssh` could sign in and whether Kaji ran there showed up later, in the connection status or in a notice, and the fields needed to correct a mistake were gone. Adding the host again saved it twice.

## Decision

The dialog saves the host, connects, and stays open until the connection stands. `SSHSetup.Join` (`state.SSHJoin`) holds how the first connection goes, separately from `ConnStatus`, because the app keeps dialing in the background after a failure.

- **Failure**: the dialog shows the reason and what `ssh` said. When `ssh` could not sign in, it offers a command to copy that installs the public key of this computer on the host, or makes a key first when there is none. Kaji never runs it, since it asks for the login password.
- **Kaji is missing there**: the button turns into the setup, which runs in the same dialog.
- **Same address**: `AddSSHHost` uses the entry already saved for a target instead of adding a second one. A new daemon password replaces the saved one only after the daemon took it.
- **End of the wait**: it ends when the host connects, when the address changes, when the dialog closes, and when the app goes to another computer. The saved host and its connection stay in all these cases.

## Alternatives considered

- **Test the connection before saving the host**: a failed attempt would leave nothing behind. A computer that is off could then not be added, and the setup and the key both need the host first.
- **Read the state from `ConnStatus`**: it needs no second state. It belongs to the active host and changes with each retry, so the reason would flicker or be that of another host.

## Consequences

- A mistyped address is corrected in place, but the host saved for the wrong one stays in the list until it is removed.
- There is no `ssh-copy-id` on Windows, so the dialog there gives only the reason.

## Verification

`ssh_join_test.go` in `apps/kaji/internal/state` runs the app against a fake `ssh` and real daemons, `add_ssh_host_test.go` covers the dialog, and the scenario `TestKajiAddSSHHostInPlace` covers both.
