# Agent Note: Long command output keeps its end

Status: implemented

## Problem

`BoundTimelineItem` cuts a timeline row to its budget, about 64 KB for a tool call, and kept the start of every long string. A test run or a build says at its end what failed, so that part was lost.

## Decision

The output of a tool call keeps about a quarter from its start and the rest from its end (`cutToolOutput` in `packages/protocol/timeline_bound.go`), cut at line ends, with a marker line between them. Every other string keeps its start.

- Both ways to cut, the direct one and the one through JSON, call `cutToolOutput` before the general cut, and what it leaves must fit `cutBoundString`. Otherwise the end is cut off again, and bounding a bounded row no longer returns it unchanged.
- The view of a running command follows its last line until the reader scrolls up or selects text, and again once they are back at the end. The output of a finished command opens at its first line.

## Alternatives considered

- **Keep only the end**: the most room for the failure. The first lines often say which command and which versions ran.
- **A larger budget**: it only moves the limit, and every row is stored and sent to every client.

## Consequences

- The end of a build or a test run is always there.
- Output with structure, such as JSON, has a gap in its middle and cannot be read by a parser. Before, it was already incomplete.
- Rows that were cut before keep only their start.

## Verification

`timeline_bound_test.go` cuts through both paths and bounds the result again. `tool_log_test.go` covers following, a slow scroll up and a selection, and `TestKajiCommandOutputEnd` the whole.
