# Agent Note: The Hosts page manages the load balancer of every computer

Status: implemented

## Problem

A daemon behind a load balancer can be drained, updated or rolled back (`kaji cluster`, #423). Settings > Daemon does it for the active host only. Someone who runs sessions on several computers has to switch the whole app to a computer to see which of its daemons still drains, and cannot compare the computers. A saved host that the active daemon does not place work on gives no reason for it.

## Decision

Every card in Settings > Hosts shows the placement state and limits of its computer, the daemons behind its load balancer, and the actions to drain, update and roll back. Settings > Daemon keeps the same actions for the active host.

- **Messages**: the page uses `MsgClusterStatusReq`, `MsgClusterActionReq`, `MsgHostLoadReq` and the active daemon's placement status. The protocol has nothing of its own for this page.
- **Who is asked**: each daemon answers for its own cluster. A saved host is asked over the app's connection to it, a linked one through the active daemon. `NodesState.refreshClusters` asks every 3 seconds, and only while the page is shown.
- **`not_linked`**: `state.NodeNotLinked` is a reason that exists only in the app, for a saved host in reach that is missing from the active daemon's placement. Its load comes from the host itself.
- **Confirmation**: all three actions ask first, and the question names the computer, since several are on the page. The question closes when the daemon or the previous version it is about is gone. Settings > Daemon updates without a question, as only one host can be meant there.
- **Permission**: actions show only with `PermDaemonManage`. For a linked daemon the access to the active one counts, because the request goes out with the active daemon's credential.

A daemon without a load balancer (`BalancerPID` 0) shows no daemons and no actions.

## Alternatives considered

- **Only link from a card to Settings > Daemon**: one place would own the actions. It switches the active host, which changes the whole app for a look at one computer, and it still shows only one computer at a time.
- **A `not_linked` reason in the protocol**: every client would show the same word. The daemon that places work does not know which hosts an app has saved, so it can never send that reason.

## Consequences

- The state and the actions of all computers are on one page, without a switch of the active host.
- Each open page sends one more request per computer every 3 seconds, and two for a host that is not linked. A push message for cluster changes becomes worth its cost if the number of computers makes this traffic visible.
- The two pages lay out the daemons differently and share only the badges, the texts and `clusterConfirmDialog`. A new member state or action has to be added to both.

## Verification

`TestKajiNodesCluster` and `TestKajiNodesClusterPhone` in `apps/kaji` run the app against real daemons whose load balancer is a fake: they cover the reasons, a canceled and a confirmed action, a rollout started elsewhere, and a question whose daemon leaves. `TestClusterActionApplies` covers when a question is dropped.
