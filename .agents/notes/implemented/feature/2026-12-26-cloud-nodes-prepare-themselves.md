# Agent Note: Cloud nodes get access to repositories and take work once an agent works

Status: implemented

## Problem

A node with [the tools of its image and an EveryAPI token](2026-12-26-cloud-nodes-start-from-layered-images.md) still could not push to a private repository unless somebody carried their own sign-in there. It also counted as ready when no agent worked on it, so it was online, cost money and turned all work away. And a node that several projects share had the tools of the first one only.

## Decision

- **A deploy key for each repository.** The node makes the key pair, and its public half becomes a deploy key called `kaji-node-<id>`, through the `gh` CLI of the daemon's computer. GitHub ties a deploy key to one repository, so a small SSH wrapper chooses the key by the repository in the request. `cloud_pool.github: off` turns this off.
- **Keys end with the machine.** The record names the repository before its key exists, and a node leaves the list only after its token and deploy keys are revoked. If that fails, its error says so and the daemon goes on trying. The machine is destroyed meanwhile and costs nothing.
- **Ready means that an agent works.** The node's own daemon is asked for its providers. With none of `cloud_pool.providers` ready, the node is destroyed with the reason. What else is absent, such as one of the agents or write access, is listed as `missing`. Plain Ubuntu is not checked, since whoever asks for it brings the agents.
- **The pool asks first.** It creates no machine while the daemon's computer cannot issue EveryAPI tokens.
- **A shared node learns more later.** Before work for another repository goes to a ready node, `Prepare` installs the layer of that project's language with the script of the images, and gets access to the repository.
- **A node that was stopped gets a new token.** A token works from one address only, and AWS gives a machine another one each time it starts. The old token is revoked first.

## Alternatives considered

- **Copy the user's sign-ins to the node**: no key to make. An agent on the node could read credentials that stay valid after the machine is gone.
- **A GitHub token for the node**: `gh pr create` would work there. A token cannot be limited to one repository without an app of our own, and the daemon that dispatched the work can open the pull request.
- **A fixed address for each node**: the token would survive a stop. AWS bills the address while the machine is stopped and allows five in a region.
- **One node for each language**: nothing to install later. Two projects would then need two machines where one has room for both.

## Consequences

- Agents on a node can read that node's keys. They are limited to it, and are revoked with it.
- A deploy key needs `gh` with the right to administer the repository. Without it a public repository is still cloned, and `missing` says that the node cannot push.
- A repository with private modules in others needs those in `cloud_pool.projects`, so that the node gets access to them too.
- The quota of the token starts again after each stop of the node.

## Verification

`bootstrap_test.go`, `access_test.go` and `pool_test.go` in `packages/daemon/cloud` cover the keys, their revocation, the SSH wrapper, a node without a provider, the later installation and the new token. **Not done**: no node was started at AWS and no real deploy key was made.
