# Agent Note: The daemon creates cloud nodes and owns them until their machines are gone

Status: implemented

## Problem

Placement spreads work over the connected hosts, but someone has to own, install and pair each of them. A burst of sessions needs more computers for some hours. Machines rented by hand for it are easy to forget, and a forgotten machine costs money until somebody reads the bill. A machine destroyed too early takes commits with it that were never pushed.

## Decision

A daemon creates virtual machines at AWS, Google Cloud, Azure, Alibaba Cloud, Tencent Cloud and Volcengine, installs kaji on them, registers each as a connected host, and destroys them when they are idle. `packages/daemon/cloud` holds the life of a node and one adapter per provider, `packages/daemon/server/cloud.go` connects it to the daemon, and `kaji cloud` is its only interface.

- **A node is a connected host.** The manager adds `cloud-<id>` to the hub with an `ssh://` address. Placement has no notion of clouds: its rules on projects, providers and load apply unchanged. The hub refuses to remove such a host, since the machine would go on without anyone who sees it.
- **Installation is the SSH bootstrap** that `kaji host install` uses. cloud-init only creates the account, the SSH keys and the packages. What comes before it is in [cloud nodes prepare themselves](2026-12-26-cloud-nodes-prepare-themselves.md).
- **Money needs an approval**, of each price or once of the pool, which [the cloud pool works within a budget](2026-12-26-the-cloud-pool-works-within-a-budget.md) owns. The rest of this point is about a node outside the pool. `cloud.node.quote.request` resolves every default and prices the machine. `cloud.node.approve.request` names the quote and must repeat its price and currency, or accept explicitly that the price is unknown. A quote is good for one node and 15 minutes. The approval needs `PermDaemonManage`, and is refused by a practice daemon.
- **An agent does not approve.** The CLI refuses `approve`, `pool enable` and a `create` that the pool does not cover when `KAJI_SESSION_ID` is set, and no MCP tool exists for cloud nodes. This guards against eagerness; it is no security boundary, because a program with the user's rights can clear the variable.
- **Credentials stay in the daemon's sealed secrets.** No message returns them, and none reach a node. The setup script can hold sign-ins, so it is sealed as well, goes over SSH and is deleted once it ran. The host key pair is made before the machine and pinned, so the first connection is verified already. Its private half is in the user data, which programs on the node can read.
- **Every provider has a daily budget of its own**, 30 USD by default. Spending at one provider never uses up another's. An approval is refused when the provider's machines, the new one included, could cost more than the budget today or on any full day, so the limit also holds when nothing is destroyed. The cost is written down before the machine is requested and outlives the node, because a destroyed machine still counts on its day. If it cannot be read, nothing is approved. Nodes of the pool follow [rules of their own](2026-12-26-the-cloud-pool-works-within-a-budget.md).
- **Defaults and limits live in `cloud.<provider>` of `config.yaml`**: region, machine type, allowed types, budget and images. No message changes them, so a client with the right to manage the daemon still cannot raise a budget; it only reads what applies. An approval checks types and budget again, since both can change after the quote. Google Cloud has a built-in list of allowed types; the other providers allow every type until a list is configured.
- **Image layers are names for the user's own images**, one of them the default. A missing layer refuses the quote instead of falling back to plain Ubuntu, where the node would fail later. A family is resolved with the quote, so a repeated create request is identical. A provider supports this by implementing `imageResolver`; Google Cloud and AWS do. At AWS the default is `auto`, [the best image of the account](2026-12-26-cloud-nodes-prepare-themselves.md).
- **New credentials must show the machines that exist.** Those of another account would find nothing, and the daemon would take that for a destroyed machine.

### Life of a node

`creating` → `booting` → `installing` → `ready` → `destroying`, with `paused` for a pool node over the budget, or `failed` after the machine of a node that did not come up is destroyed. One goroutine drives each node. Every step must be repeatable, because a restarted daemon begins the interrupted one again.

- The record is saved before the provider is asked. Machines carry the tag `kaji-node` and are looked up by it, so a request whose answer was lost leaves no unknown machine.
- "Not listed" means "gone" only after the machine was seen once or two minutes have passed. An error never means "gone".
- A destruction is repeated until the provider lists nothing. `destroy --forget` gives up on one that keeps failing.

### Idle

The manager asks a ready node every minute with `cloud.activity.get.request`. The node reports what runs or is scheduled, how long ago a session last changed, and unsaved work: changed files, commits on no remote and stashes in every project, workspace and worktree. Either one keeps the node. The home folder and the folders of tools below it, such as `.claude` and `.config`, are no project even when a session ran there: only the repositories in the home folder count. A node that does not answer is not idle, and after a gap of three minutes its idle time starts over.

Before a destruction the manager holds new work with the request that also prepares a daemon restart, and asks once more, so a session that starts in between is not lost. `destroy` runs the same check unless it is forced.

### Providers

| Provider | Price from | Needs from the user |
| --- | --- | --- |
| AWS | price list API | nothing; the security group `kaji-nodes` is created once and kept |
| Google Cloud | billing catalog, cores plus memory, kept for a day; shared-core E2 types by the fraction of a core that is billed | the Cloud Billing API enabled in the project; a network that allows SSH, as the default one does |
| Azure | public retail prices | nothing; each node has a resource group of its own |
| Alibaba Cloud | `DescribePrice` | subnet and security group |
| Tencent Cloud | `InquiryPriceRunInstances` | security group |
| Volcengine | none, always unknown | subnet and security group |

## Alternatives considered

- **Terraform or Pulumi with one module per cloud**: they know every resource of these clouds and keep the state of a machine already. They are a separate program to install on each daemon's computer, their state would be a second truth beside the daemon's store, and neither has an answer for idle time or a price that has to be accepted. A node needs four calls, which the official SDKs offer.
- **Hand-written REST clients instead of the SDKs**: the binary would grow far less. Six request signatures and their retries would be ours to maintain, against the rule on dependencies.
- **A node that shuts itself down when idle**: it would work without the daemon that created it. A stopped machine still costs its disk at most providers, and deleting itself takes provider credentials on a machine that runs agents.
- **Pairing through a relay instead of SSH**: no open port. It needs a relay or tailnet account on each node, while the SSH path installs and connects with one key.
- **A spending limit instead of an approval per node**: a limit lets agents scale by themselves. It was rejected at first because billing data comes hours late. The pool has one now that counts list prices and time instead.
- **One budget for all providers**: a single number to set. A burst at one provider would then block work at another.
- **Checking only what today can still cost**: it would admit many machines late in the evening, which then exceed the budget for the whole next day. The pool does check only that, because the daemon stops its nodes.
- **Destroying approved nodes once a budget is used up**: approvals already keep the total within it, and after someone lowers it, destroying machines could lose work.
- **A price table in the source for Google Cloud**: it would work without the Cloud Billing API, and it would be wrong without anyone noticing after a price change.

## Consequences

- Work can be placed on machines that exist only while they are needed, without a change to placement.
- **Idle nodes are destroyed only while the daemon that created them runs.** One on a laptop that sleeps leaves them running, and an unreachable node is kept too. This becomes worth a second guard, such as an expiry at the provider, if nodes are found running for days.
- The sessions of a node are destroyed with it. Their pushed branches remain.
- `kaji project sync` brings the repository of a project of this daemon to a node that is up.
- An open terminal, an active schedule or a forgotten uncommitted file keeps a node and its cost. `kaji cloud list` names the reason.
- A setup script can run twice, when the daemon stops between its end and the saved record.
- SSH of a node is open to every address, by key only, since a daemon's own address changes.
- Known prices are list prices of the machine. Disk, address and traffic can come on top.
- Budgets are in USD and no exchange rate is known, so nodes with an unknown price or one in another currency are outside of them; `kaji cloud list` counts these nodes. A budget of 0 refuses them too.
- AWS keys are long-lived ones, since temporary ones would expire before the node is destroyed.
- Six SDKs come into the daemon and CLI. The stripped CLI for Linux on amd64 grows from 81 to 102 MB, and its compressed download from 30 to 35 MB.

## Verification

- `packages/daemon/cloud/clouds_test.go` runs all six adapters against one fake HTTP transport; `manager_test.go` covers approvals, lost answers, restarts, idle time and destruction with a fake clock.
- `budget_test.go` covers separate budgets, a restart, the change of day and allowed types; `gcp_price_test.go` covers the catalog, its cache, a disabled API and images.
- `TestCloudNodeJoinsPlacement` in `packages/daemon/server` places a workspace on a node whose machine is a second daemon.
- `TestCLICloudCreatesNothingWithoutAnAcceptedPrice` in `apps/cli` runs the commands against a daemon with a fake provider.
- No test and no manual run has used a real cloud account. The first use of each provider has to confirm its permissions, image names and price lookup.
