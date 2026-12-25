# Swarm cursors: many workers, one surface

Goal: a swarm whose workers each hold a pointer of their own on a shared canvas or desktop, and a view in which people watch all of them work at once. The example to beat: 30 workers paint one picture together.

Status: the canvas board, its live view and a demo with 30 scripted workers exist (`packages/daemon/canvas`). Everything else here is a proposal.

## The problem

A swarm today (`swarm` tool) isolates its workers: one worktree each, results merged at the end. Here they must share one surface and see each other's work while it happens.

`computer_*` tools cannot do that by themselves. They drive the one pointer the operating system has, with one keyboard focus. Thirty workers on it would drag each other's pointer away between a move and its click.

So a **board** owns the surface. Workers never touch the real pointer. They ask the board to act, and the board moves a virtual pointer for each of them.

## Model

| Part | Role |
| --- | --- |
| Board | Owns the surface, the clock and all pointers. One daemon hosts it: the lead's. |
| Pointer | One per worker: name, color, position, state (thinking, moving, painting). |
| Action | What a worker asks for: strokes on a canvas; click, drag or type on a desktop. It returns when the pointer has finished. |
| Frame | What changed in 50 ms. A viewer's first frame holds everything, so joining late or reconnecting needs no replay. |

**A worker plans, the board moves.** A model answers every few seconds, far too slowly to steer a pointer. One call therefore carries several whole strokes, and the board moves the pointer along them at a steady speed. That is what makes the movement smooth and visible, and it costs one model turn for many strokes.

**Layers instead of turns.** Every stroke names a layer. The sky painter may finish last and still not cover the lighthouse. Without layers the painters would have to wait for each other, and a swarm would be no faster than one worker.

**Regions are advice.** The lead gives each worker an area and a layer in its assignment. The board does not enforce them, since good pictures need overlap at the seams. Workers look at the canvas between calls and adapt.

## Tools

```
swarm        { tasks, surface: { kind: "canvas", width, height } }   the lead starts it
canvas_look  { region? }                -> picture, and who works where
canvas_draw  { strokes: [{ color, width, layer, points }] }   -> returns when drawn
```

`surface` changes three things in `swarm`:

- Workers get no worktree, because they produce no commits. They get the canvas tools.
- The limit rises from 16 to 32 workers.
- The combined message to the lead also carries the picture. The lead looks at it and can start a second round for corrections.

Workers on other hosts call the board through the host link, as other forwarded tools do. Placement by load stays as it is.

## View

Frames go to viewers as session events, only to those who have the board open. The chat of the lead shows the canvas as a card that opens to full size. It is drawn with the app's own `core.Canvas`, so desktop, phone and web share one view. Viewers run 100 ms behind and glide between frames, which gives smooth motion from 20 frames per second.

People can follow one worker, hide the names, and stop a worker or the whole swarm. Later they can take a pointer themselves and paint along.

The recorded demo needs about 16 KB per second for 30 pointers.

## Desktop

The view, pointers and frames stay the same. What changes is how an action reaches an application. In order of preference:

1. **Browser pages.** Each worker drives its own page through the browser's debugging protocol, which takes input per page without the system pointer. Truly parallel, and the board shows all pages as tiles or one shared page with all pointers.
2. **A virtual display per worker (Linux).** Each worker has a small desktop of its own, shown as tiles. Truly parallel for any application, at the memory cost of one display and application per worker.
3. **One real desktop, taking turns.** All pointers are visible on the shared screen, but the board lets one action through at a time: move, click and restore as one step. Typing needs the focus, so a worker holds the desktop for a whole click-and-type sequence. Pointers move together, while clicks happen one after another. This suits a few workers, not thirty.

Whether an application such as a paint program can take several real pointers at once depends on the system and the program. It needs a trial per platform before anything is promised.

Desktop mode keeps today's safeguards: it works only while the user has turned computer use on, the host shows who controls it, and one button ends it for the whole swarm.

## Limits to plan for

- **Cost.** Thirty workers are thirty model sessions. The lead's budget per worker applies, and a cheaper model is the sensible default for painting.
- **Memory.** Placement assumes 1 GB per worker, so thirty need about 30 GB across the hosts. A canvas worker needs no compiler or tests; a light harness such as Kaji's own agent could lower this a lot.
- **Provider rate limits.** Thirty sessions starting at once may hit them. Starts should be staggered.
- **Quality.** Models place strokes roughly. Expect a naive style, and let the lead plan a correction round.

## Steps

1. **Done:** board, live view, replay file, 30 scripted workers.
2. Canvas tools and `surface` in `swarm`; try 4, then 10, then 30 real workers.
3. Canvas card in the app, stop and follow controls.
4. Workers on other hosts.
5. Browser pages as a surface, then virtual displays, then the shared desktop.

Step 2 decides whether the idea holds: the demo proves the surface and the view, not that models paint well together.

## Try it

```bash
go run ./packages/daemon/canvas/demo                       # live at http://127.0.0.1:7788
go run ./packages/daemon/canvas/demo -record replay.html   # one file that plays anywhere
```

The demo's view has no login and listens on this computer only.
