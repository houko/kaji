# Swarm size and shared canvas

A swarm splits work among parallel sessions. Every worker gets a git worktree and a pointer on a shared canvas with it; nobody has to ask for them. This page covers how many run at once, and how they paint one picture together while people watch.

## How large a swarm is

The lead gives one task per part of the work, from 2 to 32 unless the user allows more. It never chooses a number of workers: that follows from the tasks left and from what the computers can carry, up to the limit below.

| Question | Answer |
| --- | --- |
| When does a worker start? | When a task waits and a host stays at or below the load cap with one more worker, with 1 GB of memory and 2 GB of disk to spare. |
| What is the load of a host? | The highest of CPU use, load average and running sessions, per core. Workers started in the last minute count on top, because load averages rise slowly. |
| What if every host is over the cap? | No new workers. Running ones go on, so the swarm shrinks as they finish. One always runs, so work never stands still. |
| When is it looked at again? | When a worker ends, and every 15 seconds. |
| What is the cap? | 85% of the cores. `swarm_max_load` in the daemon's `config.yaml` changes it. |
| How many run at once at most? | 8, on all hosts together, since they share one provider account. The lead can ask for fewer with `maxWorkers`. |
| What if the work grows? | The lead calls `update_swarm` to add tasks, change `maxWorkers` or drop what has not started. |

### Limits the user raises

| Setting | Default | At most | What happens beyond it |
| --- | --- | --- | --- |
| `swarm_max_tasks` | 32 | 200 | `swarm` and `update_swarm` fail and say how the user can raise it. |
| `swarm_max_workers` | 8 | 64 | A higher `maxWorkers` fails the same way. Other tasks wait in the queue. |
| `swarm_max_cost_usd` | 10 | 1000 | The swarm ends once its workers cost this much together. |
| `swarm_max_minutes` | 120 | 1440 | The swarm ends after this many minutes in which a worker was at work. |

They are in **Settings > Models & permissions > Limits** and in `kaji daemon config get` and `set`. A change applies to running swarms too: a higher limit starts more workers, and a lower one replaces fewer of those that finish. The tools name the limits in their descriptions and results, so the lead plans within them.

The queue is stored, so a restarted daemon goes on with it. The lead gets one message when all tasks are done, queued ones included. A worker's provider process ends once the worker is done, which frees its memory for the next; a message to it starts it again.

A new worker counts on top of the CPU and load readings for a minute, since those rise slowly, and stops counting as soon as it ends. Two leads with swarms at the same time share that count, so they do not fill a host twice.

### When the budget is used up

The swarm ends. Tasks without a worker are dropped, and running workers are stopped where they are, also on other hosts. Commits stay on their branches and other changes in the worktrees. The lead gets its usual message, which begins with the limit that was reached and says of every task whether it finished, was stopped or never started.

| Where | What it says |
| --- | --- |
| The conversations of the lead and of each stopped worker | A card with the limit. **Continue once** on a worker lets it go on by itself, outside of the swarm. |
| `kaji swarm status` | What the swarm used and may use, for as long as it is at work. |
| `kaji swarm events` | `stopped`, with the limit, for every task that did not finish. |

The lead can give one swarm less with `maxCostUsd` and `maxMinutes`, never more. The budget is checked every 5 seconds and before every new worker, and survives a restart.

- **Money** is what the providers of the workers report, over all attempts. Claude reports a turn's cost when the turn ends, so its workers can go beyond the limit by the turns that are running. A provider that reports no cost is limited by time only. What the lead itself and sessions started by workers cost does not count.
- **Time** counts once however many workers run. It stands still while no worker is at work, while all of them wait for the user's answer, and while the computer sleeps. What a worker on another host waits for is not known, so its waiting counts.
- A host that cannot be reached for 2 minutes after the stop is given up. Its worker may still be at work there, and the message says so.

## What every worker gets

Kaji creates both when it starts the worker, before the `swarm` tool returns.

| | Where | Until |
| --- | --- | --- |
| A worktree on a branch of its own, off the lead's commit | On the worker's host | Workspace cleanup or the user removes it. |
| A pointer with its name and color | On the lead's canvas, also for a worker on another host | The worker rests. It comes back when the worker goes on. |

Painters of a lead outside of a repository, or in one without commits, have no worktree and work in the lead's workspace. They change no files.

## What a task may ask for

| Field of a task | Meaning |
| --- | --- |
| `nodeSelector` | Labels the host must have, such as `{"os": "linux", "gpu": "yes"}`. |
| `tolerations` | Taints the task accepts: `key`, `key=value`, or `*` for all. Naming a `host` accepts its taints. |
| `cpu`, `memoryGb` | Room to set aside on the host, one core and 1 GB when omitted. The worker is not limited to it. |
| `priority` | -100 to 100. Higher ones start first. |
| `preempt` | The task may pause a running worker of lower priority in the same swarm when no host has room. |

A paused worker goes on later in the same session and worktree. So does one that failed, up to `retries` times (2 unless the swarm says otherwise, at most 5), after 30 seconds and then twice as long each time, up to 5 minutes. Usage limits, refused logins and other errors that only repeat are not tried again. When a host stays out of reach, its tasks start over on another one, which counts as a retry.

**Settings > Workspace cleanup** has a rule that removes the worktrees of finished workers once the lead's branch or the default branch contains their commits.

## Watching a swarm

| Command | Shows |
| --- | --- |
| `kaji swarm status` | The swarms at work, oldest first. What each used of its budget, and for each task its state, host, session, retries, and why it waits and when it is tried again. |
| `kaji swarm events` | The log of the tasks: queued, waiting, started, retried, preempted, finished, stopped by the budget and so on, the newest last. `--swarm` and `--session` (the lead) narrow it, `--limit` says how many. |

Both take `-o json`. The status is read from the stored queue, so it is the same after a restart, and a swarm leaves it once all its tasks are done. The log outlives swarms and their sessions; the daemon keeps the newest 5000 events. A task has no session in the status until its worker exists.

Clients use `swarm.status.request` and `swarm.events.request`, which need the same permission as listing sessions. A daemon that has them sets `swarmStatus` in its features. A page of events is newest first and holds 100 unless `limit` asks for up to 1000; `before` takes the ID of the last one to get the next page.

## Canvas

Every swarm has a canvas with a pointer per worker. With `canvas` in the call, the workers paint one picture on it instead of changing code. The operating system has one pointer, so workers never touch it. A board in the lead's daemon has a pointer per worker and moves them all on one clock.

| Part | Role |
| --- | --- |
| Board | Owns the picture and the pointers. One per lead, stored, so a second swarm goes on with the same picture. |
| `canvas_draw` | A worker sends up to 128 strokes. It returns when the pointer has drawn them. |
| `canvas_look` | The picture as an image, whole or in part, and who is where. The lead has it too. |
| Frame | What changed in 50 ms: new points of lines, pointer positions, who came and left. The first frame holds everything. |

**A worker plans, the board moves.** A model answers every few seconds, too slowly to steer a pointer. One call carries whole strokes and the pointer follows them at a steady speed, so movement is smooth and one model turn gives many strokes.

**Layers instead of turns.** Every stroke has a layer from 0 to 9, so a slow background painter never covers the work of a faster one, and nobody waits.

**Pointers come and go with the workers.** A pointer appears when a worker starts, rests at the bottom until its first stroke, and leaves once the worker is done and everything is drawn. When the worker was stopped, failed or was deleted it leaves at once, without what it still had to draw. When it goes on, after an error, a restart or a message of the user, the same pointer comes back, also after its swarm has ended. Colors and starting places are spread evenly for any number.

A painter waits for its model and its pointer most of the time. It counts as a quarter of a core and 512 MB.

**A still picture costs nothing.** While no pointer has anything to do, the board's clock stands still and the picture is not saved again. New strokes, a new pointer or one that leaves start it.

## From the daemon to the app

A client that shows the canvas sends `canvas.watch.request` with the lead's session ID and gets `canvas.frame` events until it unwatches or disconnects. Nobody else gets them. When a client's link is slow its frames wait; if it falls 5 seconds behind it gets the whole picture again instead of a backlog. The label `kaji.canvas` on the lead and its workers names the lead, so clients know from the session list where a canvas is. `kaji.painter` marks the workers that only paint.

The app draws natively in a workspace tab. It runs 120 ms behind and glides between frames. The list beside the picture names the workers at work, and a press opens the chat of one on this host.

## Limits

- Painters run on the lead's computer only. The pointer of a worker on another host shows that it is at work but cannot draw, which would need a way to call the lead's board, and host links go one way.
- Models place strokes roughly. Expect a naive style, and let the lead plan a second round.
- How well real models paint together has not been tried. The demo provider proves the path from the tool to the screen, not the art.

## Try it without a model

Start a session with the Demo provider and send `Paint a sunset with a swarm`, then press **Canvas** among the workspace tools. `Paint a small sunset with a swarm` takes a few seconds.

## Later: desktops instead of a canvas

The board, the frames and the view stay; what changes is how an action reaches an application.

1. **Browser pages.** Each worker drives its own page through the browser's debugging protocol, without the system pointer. Truly parallel.
2. **A virtual display per worker (Linux).** Parallel for any application, at the memory cost of a display each.
3. **One real desktop, taking turns.** All pointers show, but the board lets one action through at a time. This suits a few workers.

It works only while the user has turned computer use on, and one button ends it for the whole swarm.
