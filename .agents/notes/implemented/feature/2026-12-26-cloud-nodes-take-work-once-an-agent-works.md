# Agent Note: Cloud nodes take work once an agent works there

Status: implemented

## Problem

A node [starts with the tools and an EveryAPI token](2026-12-26-cloud-nodes-start-from-layered-images.md), and still turned work away or failed it: it could not read a private repository or push to any, nobody noticed when no agent worked on it, and what it lacked was shown for a minute until the next check of its activity cleared the text.

## Decision

- **Ready means that an agent works.** The node's own daemon is asked for its providers. With none of those in `cloud_pool.providers` ready, the node is destroyed with the reason, since it would only cost money. Providers that it was not given the means for are not asked for: none on plain `ubuntu`, and none of EveryAPI when its quota is 0.
- **A provider through EveryAPI is unavailable while the CLI has no account**, on every computer. Before, it was ready as soon as the CLI was installed.
- **Deploy keys for GitHub.** The node makes one key pair for each of its repositories, whose public half the daemon adds with the `gh` CLI of its computer. GitHub ties a deploy key to one repository, so a small SSH wrapper chooses the key by the repository in the request. The private key never leaves the node.
- **Keys end with the machine.** The record names a repository before its key is added, and the node leaves the list only after the keys are removed. A key that cannot be removed keeps neither the machine nor its cost.
- **`missing` keeps what a ready node lacks**, apart from `detail`, which changes with what it does.
- **A node learns more later.** Before work for another repository goes to a ready node, `Prepare` installs the image layer of its language and gets access to it.
- **`--exclusive` keeps placement off a node**, for heavy or untrusted work. Placement also sees no node before it is ready.
- **`cloud_pool` holds what every node gets**: `providers`, `projects` that each node clones, `github`, and `setup_file`.

## Alternatives considered

- **Keep a node without a working agent and say so**: somebody could repair it. Nobody looks at a node that nothing runs on, and it is paid for until it is idle for long enough.
- **Copy the user's GitHub sign-in to the node**: nothing to create. An agent on the node could reach every repository of the account, also after the machine is gone.
- **A GitHub token for the node**: `gh pr create` would work there. A token cannot be limited to one repository without an app of our own, and the daemon that dispatched the work can open the pull request.

## Consequences

- Agents on a node can read that node's keys. They reach its repositories only and are removed with it.
- Deploy keys need `gh` signed in on the daemon's computer with the right to administer the repository. Without it a public repository is still cloned, and `missing` says that the node cannot push.
- A repository with private modules in others needs those in `cloud_pool.projects`.
- When no EveryAPI token can be made, a node that is meant for EveryAPI only is destroyed. `cloud_pool.providers: []` turns the check off.

## Verification

`bootstrap_test.go` and `deploy_keys_test.go` in `packages/daemon/cloud` cover the keys and their removal, the SSH wrapper, a node without a provider, what is not asked for, an exclusive node and work for a second repository. Nothing was run at a real cloud.
