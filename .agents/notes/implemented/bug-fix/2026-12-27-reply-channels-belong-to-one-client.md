# Agent Note: Reply channels belong to one client

Status: implemented

## Problem

The Go client keeps the channels that wait for replies in a pool, so that a request makes no new one. The pool was shared by the whole process. A test that runs in a `synctest` bubble could get a channel made in the bubble of an earlier test, and Go then ends the test program with "select on synctest channel from outside bubble". `TestWorkspaceCreationIsWaitedForAcrossReconnects` failed this way at random.

## Decision

Each client has a pool of its own, as it already has its own timers.

## Alternatives considered

- **No pool**: a new channel for each request. It works too, but gives up what the pool was added for.

## Consequences

A new connection starts with an empty pool, and its first requests make their channels.

## Verification

The tests of creating a workspace in `apps/kaji/internal/state`, 20 times in one process: they end with the error above before the change and pass after it. The tests of `packages/client` pass.
