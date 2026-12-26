# Agent Note: Cloud nodes prepare themselves, from layered images

Status: implemented

## Problem

A fresh node had Git and nothing else. Somebody had to write a setup script that installed agent CLIs, signed them in and gave access to the repository, and that script carried the user's own sign-ins to a machine that runs agents. Until then the node was online, cost money and turned all work away.

## Decision

The manager prepares a node before it is ready: tools, an EveryAPI key and GitHub deploy keys of its own, the projects, and a check that at least one agent provider works.

### Tools come in layers

`packages/daemon/cloud/toolchain.sh` installs `base` (`everyapi`, `claude`, `codex`, `agy`, `gh`, Git, a C compiler, `jq`, `ripgrep`) and one layer each for `go`, `node`, `rust` and `python`. The same script runs on every first start and in the build of images (`deploy/node-image`).

- **An image only saves time.** The script leaves a stamp for each tool and skips what has one, so any image, an old one or plain Ubuntu ends up with the same tools.
- **The project says what it needs.** `cloud: {layers: [go]}` in its `kaji.yaml` decides. Without it the files at its root do (`go.mod`, `package.json`, `Cargo.toml`, `pyproject.toml`). `--layers` overrides both, and `cloud_pool.layers` adds to every node.
- **The daemon picks the image** with the most of the wanted layers among the account's images that have the tag `kaji-layers`. `auto` stands for that and is the default at AWS. An image without the tag is used only when `cloud.aws.images` names it and `cloud.aws.image` or `--image` picks it; it then has to fit, instead of being replaced by Ubuntu.
- **A node learns more later.** Before work for another repository goes to a ready node, `Prepare` installs the missing layers and gets access to it.
- **Every download is checked** against the checksum of its publisher, and a tool that fails is named in the node's `missing` instead of failing the node.

### Keys belong to the node

- **EveryAPI**: the daemon makes a key called `kaji-node-<id>` with the `everyapi` CLI of its own computer, valid for `everyapi_key_days`, and writes it over SSH. The account's own sign-in never leaves the computer.
- **GitHub**: the node makes one key pair for each repository, whose public half becomes a deploy key. GitHub ties a deploy key to one repository, so a small SSH wrapper chooses the key by the repository in the request.
- **They end with the machine.** The record says that keys exist before they are made, and a node leaves the list only after they are revoked. If that fails, its error says so and the daemon goes on trying.
- **No key is in an image, in the user data or in an argument list.**

### Ready means that an agent works

The node's own daemon is asked for its providers. With none of those in `cloud_pool.providers` ready, the node is destroyed with the reason. A provider through EveryAPI now also reports when the CLI is not signed in, on every computer.

## Alternatives considered

- **One image with everything**: one build. It grows with every language, a change of one tool rebuilds all of it, and its storage counts against the budget every day.
- **An image for each project**: the fastest start. Every project would need a build and storage, for tools that most of them share.
- **Copy the user's sign-ins to the node**: no key to make. An agent on the node could read credentials that stay valid after the machine is gone.
- **Sign the node in as a device**: a device cannot approve another one, so somebody would have to be there.
- **A GitHub token for the node**: `gh pr create` would work there. A token cannot be limited to one repository without an app of our own, and the daemon that dispatched the work can open the pull request.
- **mise or Nix for the toolchains**: they know more tools. Both add a manager to every node, and neither has the agent CLIs.

## Consequences

- Agents on a node can read that node's keys. They are limited to it, expire and are revoked with it.
- Making keys needs a signed-in `everyapi` on the daemon's computer, and `gh` with the right to administer the repository. Without `gh` a public repository is still cloned, and `missing` says that the node cannot push.
- A repository with private modules in others needs those in `cloud_pool.projects`, so that the node gets access to them too.
- A first start from plain Ubuntu takes some minutes longer than from an image.

## Verification

- The script installed all five layers on a clean Ubuntu 24.04, where `verify.sh` built a program with each and `apps/cli` was built with base and go.
- `bootstrap_test.go`, `access_test.go` and `pool_test.go` in `packages/daemon/cloud` cover the keys, their revocation, the SSH wrapper and a node without a provider. `packer validate` accepts the image definition.
- **Not done**: no image was built and no node was started at AWS. The first one has to pass the check at the end of `deploy/node-image/README.md`.
