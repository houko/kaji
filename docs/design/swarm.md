# Swarm size and shared canvas

A swarm splits work among parallel sessions. This page covers how many run at once, and how they paint one picture together with a pointer each while people watch.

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

They are in **Settings > Models & permissions > Limits** and in `kaji daemon config get` and `set`. A change applies to running swarms too: a higher limit starts more workers, and a lower one replaces fewer of those that finish. The tools name the limits in their descriptions and results, so the lead plans within them.

The queue is stored, so a restarted daemon goes on with it. The lead gets one message when all tasks are done, queued ones included. A worker's provider process ends once the worker is done, which frees its memory for the next; a message to it starts it again.

A new worker counts on top of the CPU and load readings for a minute, since those rise slowly, and stops counting as soon as it ends. Two leads with swarms at the same time share that count, so they do not fill a host twice.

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
| `kaji swarm status` | The swarms at work, oldest first. Each task has its state, host, session, retries, and why it waits and when it is tried again. |
| `kaji swarm events` | The log of the tasks: queued, waiting, started, retried, preempted, finished and so on, the newest last. `--swarm` and `--session` (the lead) narrow it, `--limit` says how many. |

Both take `-o json`. The status is read from the stored queue, so it is the same after a restart, and a swarm leaves it once all its tasks are done. The log outlives swarms and their sessions; the daemon keeps the newest 5000 events. A task has no session in the status until its worker exists.

Clients use `swarm.status.request` and `swarm.events.request`, which need the same permission as listing sessions. A daemon that has them sets `swarmStatus` in its features. A page of events is newest first and holds 100 unless `limit` asks for up to 1000; `before` takes the ID of the last one to get the next page.

## Canvas

With `canvas` in the call, the workers of a swarm paint one picture instead of changing code. The operating system has one pointer, so workers never touch it. A board in the lead's daemon has a pointer per worker and moves them all on one clock.

| Part | Role |
| --- | --- |
| Board | Owns the picture and the pointers. One per lead, stored, so a second swarm goes on with the same picture. |
| `canvas_draw` | A worker sends up to 128 strokes. It returns when the pointer has drawn them. |
| `canvas_look` | The picture as an image, whole or in part, and who is where. The lead has it too. |
| Frame | What changed in 50 ms: new points of lines, pointer positions, who came and left. The first frame holds everything. |

**A worker plans, the board moves.** A model answers every few seconds, too slowly to steer a pointer. One call carries whole strokes and the pointer follows them at a steady speed, so movement is smooth and one model turn gives many strokes.

**Layers instead of turns.** Every stroke has a layer from 0 to 9, so a slow background painter never covers the work of a faster one, and nobody waits.

**Pointers come and go with the workers.** A pointer appears with a worker's first stroke and leaves once the worker stops work or is deleted and everything is drawn, also when the user sends it more work after its swarm has ended. Colors and starting places are spread evenly for any number.

A painter waits for its model and its pointer most of the time. It counts as a quarter of a core and 512 MB.

**A still picture costs nothing.** While no pointer has anything to do, the board's clock stands still and the picture is not saved again. New strokes, a new pointer or one that leaves start it.

## From the daemon to the app

A client that shows the canvas sends `canvas.watch.request` with the lead's session ID and gets `canvas.frame` events until it unwatches or disconnects. Nobody else gets them. When a client's link is slow its frames wait; if it falls 5 seconds behind it gets the whole picture again instead of a backlog. The label `kaji.canvas` on the lead and its painters names the lead, so clients know from the session list where a canvas is.

The app draws natively in a workspace tab. It runs 120 ms behind and glides between frames. The list beside the picture names the painters at work, and a press opens a painter's chat.

## Limits

- Painters run on the lead's computer only. Workers on other hosts would need a way to call the lead's board, and host links go one way.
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
