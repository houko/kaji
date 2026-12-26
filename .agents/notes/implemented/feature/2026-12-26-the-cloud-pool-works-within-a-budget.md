# Agent Note: The cloud pool creates nodes within a budget that is approved once

Status: implemented

## Problem

Every cloud node needed somebody who accepted its price. Work that waited at night for a host with room went on waiting, although a machine for ten cents an hour would have taken it. A node was also nobody's to share: each was made for one purpose and held until its idle time was over.

## Decision

`cloud_pool` in config.yaml holds the machine types that the daemon may create by itself, and `cloud.aws` the region, the usual type, the images and the daily budget, as for any provider. `kaji cloud pool enable` approves types and budget once. From then on the daemon creates nodes for waiting work by itself, and asks again only for what the list or the budget does not cover. This replaces the approval of each price in [the daemon owns cloud nodes](2026-12-26-daemon-owns-cloud-nodes.md), which stays for nodes outside the pool.

- **The pool is off by default.** Its defaults (AWS Tokyo, six types, 30 USD a day, 3 USD an hour) take effect with the approval, and each can be changed. `kaji cloud pool` shows every value and whether it comes from config.yaml. A session cannot enable the pool, and its settings cannot be changed over the wire.
- **One ledger and one budget per provider.** `cloud_spend` holds one row for each span in which a node cost the same: list price × time. Rows outlive their node, and those of the older table `cloud_charges` are taken over once. A day is a UTC day. For the pool's provider the disk, the public address and the stored images count too, the images with the size of their disks, the most their snapshots can take. A stopped node costs only its disk.
- **What cannot be stopped comes first.** A node that the user approved, a stored image and the disk of any node go on to the end of the day, so the budget keeps that money for them. An approval has to fit today and on every full day. The pool gets the rest.
- **Admission to the pool looks an hour ahead.** A node is created if everything together stays below `hourly_cap_usd`, and if one more hour of all pool machines fits into the rest of the day's budget. It is checked under the manager's lock right before the record is saved, so two creations cannot take the same room.
- **When the budget is used up the pool stops.** Five minutes before that, each pool node without work or unsaved changes is destroyed, and any other is stopped with its disk (`paused`) and goes on when the budget allows. A running turn is cut off by that.
- **Work asks for a node; the daemon does not predict.** The wait loop of placement calls `Grow` after 10 seconds, or at once when no host can ever take the work. One node is created for each `sessions_per_node` waiting pieces of work, one after the other, and those already on their way count. After a node that failed nothing is created for 10 minutes. Work waits up to 30 minutes while a node is coming.
- **Nodes are shared.** Each session has a worktree of its own there, as on any host. `--exclusive` keeps placement off a node, for heavy or untrusted work.
- **Placement sees a node once it is ready** (`Placeable`), and never an exclusive one.

`cloud.budget` is a new event of the webhook and the control center, sent once a day when `daily_alert_usd` is passed.

## Alternatives considered

- **Read the bill from the provider**: exact, traffic included. The numbers come hours late, so a cap could not hold.
- **Admit pool nodes for whole days, like approved ones**: no node would ever be stopped. 30 USD a day would then allow 1.25 USD an hour, and a burst of a few hours could not use what an idle morning left.
- **Destroy everything at the cap**: cheapest. A node with commits that were not pushed would lose them, and the disk of a stopped one costs half a cent an hour.
- **Convert other currencies**: the pool could cover more providers. It needs exchange rates; the pool works with AWS only, and nodes priced in another currency do not count.
- **Keep warm nodes ahead of the work**: sessions would start sooner. An idle node costs as much as a busy one, and an image brings the start down to minutes.

## Consequences

- The sums are an estimate. Traffic, taxes and discounts are not in them, and neither is what the agents use at EveryAPI.
- The budget can be passed by what a node costs while the daemon cannot stop it, and by approved nodes after someone lowers the budget.
- While the daemon is off, nothing stops the nodes at the cap. They count once it is back.
- The default prices are from memory of the public price list of December 2026. The daemon asks the price list first when the credentials allow it, and refuses a type that costs more than the list says.

## Verification

`pool_test.go` and `budget_test.go` in `packages/daemon/cloud` run the caps, the stop and the next day with a fake clock. `TestPoolMakesANodeForWaitingWork` in `packages/daemon/server` starts work through a node that nobody asked for. `cloud_spend_test.go` in `packages/daemon/store` covers the ledger. No test has used a real AWS account.
