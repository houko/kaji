# Agent Note: Cloud nodes start from layered images and get their tools without one too

Status: implemented

## Problem

A cloud node on plain Ubuntu has no agent CLI, no EveryAPI and no compiler, so placement gives it nothing until a setup script of the user has run for minutes. A first image made by hand at AWS (`ami-04d62397096fcdc69`) went stale at once: it has Go 1.22 and Node 18 and lacks agents. An image that nobody can make again ages from its first day, and one image with every language is large and is made again for every update of any of them.

## Decision

- **One base and thin layers.** `base` holds EveryAPI, Claude Code, Codex, Antigravity, gh, git, jq, ripgrep and a C toolchain. `go`, `node`, `rust` and `python` each add one language to it.
- **One script installs everything.** `packages/daemon/cloud/images/provision.sh` makes the images, and the daemon carries the same file to run it on a node that has no image. The tools are therefore the same either way, and an image is only a faster start.
- **Versions are the current upstream ones, fixed for one build.** `build.sh` reads them first, the installation uses exactly these, checks each download against the publisher's checksum and compares what each tool reports. A hash of versions, scripts and parent image is stored on the image as its fingerprint. A build whose fingerprint exists is skipped, so the daily workflow `cloud-images.yml` makes an image only after an update of a tool, of Ubuntu or of the scripts.
- **The image is chosen in this order:** `--image`, `cloud.image` in the project's `kaji.yaml`, `cloud.<provider>.image` in the daemon's configuration, the language of the project by the files in its root folder, `base`. The quote says why. Detection counts only at AWS and Google Cloud, where Kaji has images; elsewhere a node stays plain Ubuntu unless a layer is named.
- **No image ID is in the source.** The default is a name, `kaji-<layer>-<arch>`: a family at Google Cloud, the newest image with the tag `kaji-image` in the node's region at AWS. `cloud.<provider>.images` replaces it, for one region with a key such as `go@ap-northeast-1`.
- **A missing image of Kaji's own layers means plain Ubuntu plus the script.** A configured image that is missing refuses the quote, as before, because only the user knows what was in it.
- **Each node has an EveryAPI token of its own.** The daemon creates `kaji-node-<id>` with the everyapi CLI of its computer, limited to a quota (50 USD unless `everyapi_quota_usd` says otherwise), to the node's address and to 90 days. It goes over SSH once, after the first boot, and is revoked before the machine is destroyed. The node gets the relay key and not the account's access token, so it can use models and cannot manage the account.
- **`seal` ends every image build.** It removes the keys, history and identity of the building machine, and fails the build when a home folder has a file in which one of the tools keeps credentials.

## Alternatives considered

- **One image with all languages**: nothing to choose. It is some GB larger for everyone, and any update of any language makes it again.
- **A container image on the nodes**: layers and a registry exist already. Kaji, its agents and their terminals would run in the container, away from systemd, Docker and the machine they are meant to use, and the node would download it at every start.
- **Versions pinned in the repository**: a build can be repeated exactly. Someone has to raise them for tools that are released daily, which is how the first image went stale.
- **A second setup script for nodes without an image**: it could be shorter. Two lists of tools would drift apart, and the difference would only show on some nodes.
- **Node.js in the base, for the npm packages of the agents**: it is the documented way to install them. The packages contain native programs, which run without it, and a project would find a Node.js that it did not ask for.
- **Copying the account's EveryAPI sign-in to the nodes**: nothing to create or revoke. A leaked one opens the whole account and cannot be ended for one node.
- **The token in the user data**: no further connection is needed. Programs on the machine can read the user data at any time, and the provider keeps it.

## Consequences

- The first node of a layer without an image takes some minutes longer and needs the download servers of all its tools; when one does not answer, the node fails with the reason.
- Two images per layer, architecture and cloud are kept, 20 GB disks of which only the used part is billed.
- The AWS credentials of the daemon need `ec2:DescribeImages`. Without it, default images are not found and the script runs.
- A token that cannot be revoked keeps the node in the list, not its machine. `destroy --forget` drops the node, and the token ends by its expiry.
- Repositories with several languages get the first one of Go, Rust, Python and Node; `kaji.yaml` decides otherwise.
- The EveryAPI CLI prints its list of tokens for people only. The daemon reads the ID from that text, so a change of it makes nodes come up without a token.

## Verification

- `image_test.go` covers the order of choice, regions, missing images and the images at AWS, the installation on a node, the token's way there and its revocation; `everyapi_test.go` covers the commands.
- `packages/daemon/cloud/images/build_test.sh` runs `build.sh` against a cloud that exists only in the test.
- In fresh Ubuntu 24.04 containers, `provision.sh` installed every layer for amd64, and base, Go, Node, Rust and Python for arm64. A new account on the sealed base and Go layers built the CLI with `GOFLAGS=-p=2`, and the daemon of that build reported `everyapi-claude`, `everyapi-codex` and `everyapi-antigravity` as ready, which means installed and not signed in. The installation without an image, as a user with sudo, was run for Rust.
- `packer validate` accepts the template for both clouds.
- Not run: a build or a node at a real cloud, and a real token with its limit to an address.
