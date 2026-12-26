# Kaji

Kaji lets you run AI coding agents on your computer or a remote host. Follow their work, review diffs, approve requests and use a terminal in the same workspace. Each conversation you open with an agent is a **session**.

**[Download the latest release](https://github.com/yldm-ai/kaji/releases/latest)** · [Try Skyport](#skyport) · [Pair a phone](#pair-a-phone) · [Build from source](#development)

![Kaji desktop workspace with a pull request open for review, the session composer below and changed files on the right](docs/skyport/review-fd9f132660da.png)

## Install Kaji

Kaji supports Linux, macOS and iOS. Linux runs the daemon and the CLI, macOS also has the desktop app, and an iPhone or iPad connects to a computer that runs Kaji, see [Pair a phone](#pair-a-phone).

The desktop app includes the CLI and manages a local daemon for you. Choose the standalone CLI only if you want to run Kaji from a terminal without installing the app.

| Platform | Desktop app | Standalone CLI ([latest release](https://github.com/yldm-ai/kaji/releases/latest)) |
| --- | --- | --- |
| macOS · Apple silicon | [DMG](https://kaji.yldm.ai/download) | [kaji-cli](https://github.com/yldm-ai/kaji/releases/latest/download/kaji-cli-darwin-arm64) |
| macOS · Intel | None | [kaji-cli](https://github.com/yldm-ai/kaji/releases/latest/download/kaji-cli-darwin-amd64) |
| Linux · x64 | None, [run the daemon](#linux) | [kaji-cli](https://github.com/yldm-ai/kaji/releases/latest/download/kaji-cli-linux-amd64) |
| Linux · arm64 | None, [run the daemon](#linux) | [kaji-cli](https://github.com/yldm-ai/kaji/releases/latest/download/kaji-cli-linux-arm64) |

On macOS, open the signed and notarized DMG and drag Kaji to Applications.

To check a standalone CLI download, run `chmod +x kaji-cli && ./kaji-cli version --json` on macOS or Linux.

### Linux

Kaji has no desktop app for Linux. A Linux computer runs the daemon and your sessions, and you work with it from Kaji on a Mac. The easiest way is to install it [over SSH](#another-computer-over-ssh) from there. To install it on the Linux computer itself, put `kaji-cli` in `~/.local/bin`, make it executable and run `kaji-cli daemon service install`. `kaji-cli daemon pair` then prints a link that connects another computer.

The daemon updates itself, see [Updates](#standalone-daemons).

Run the daemon as a normal user. Claude Code refuses `full-access` mode as root unless `IS_SANDBOX=1` is set. Set it only in a VM or container you can throw away, since the session then runs any command as root without asking: `kaji-cli run --provider claude --mode full-access --env IS_SANDBOX=1 "<task>"` sets it for one session until the daemon restarts. For all Claude agents, permanently, add it to `config.yaml` in the Kaji home (`~/.kaji` by default) and run `kaji-cli daemon reload`:

```yaml
providers:
  claude:
    env:
      IS_SANDBOX: "1"
```

### Another computer over SSH

`kaji-cli host install user@server` installs Kaji on a macOS or Linux computer you can reach with SSH and starts its daemon. In the app, add an SSH host and choose **Install / start Kaji**. When you connect to a computer set up this way and its Kaji is older than yours, the app updates it. Sessions and terminals keep running meanwhile, and other work, such as a running script, finishes first. When that computer has a different system or processor, Kaji downloads the official release of the same version, checks its signature and copies it over, so the other computer needs no internet access. A version you built yourself has no official release, so it installs only on computers of the same system and processor. If the other computer already has a newer Kaji, update yours first; `kaji-cli host install --downgrade user@server` replaces it with your older version instead.

### Another computer through an AnyTLS server

If your home network already has an [AnyTLS](https://github.com/anytls/anytls-go) server, such as sing-box, Kaji reaches the computers behind it by itself, without a system VPN or another app on the phone. The daemon has to listen on an address that the server can reach (`kaji-cli onboard --listen 192.168.1.10:6767`). Every client that is not on the daemon's own computer has to be paired or use the daemon's password.

On that computer, `kaji-cli daemon pair --anytls -` reads the link of your server from standard input, `anytls://password@home.example.com:8443/?daemon=192.168.1.10:6767`, and prints a QR code. Scan it with the phone and the computer stays connected wherever you are. The code holds the AnyTLS password, so show it only to your own devices. You can also choose **AnyTLS** when you add a computer in the app and fill in the server, its password and the computer's address.

A server with a self-signed certificate needs the certificate's SHA-256 fingerprint, as `&pinSHA256=` in the link or in the form; `openssl x509 -in cert.pem -noout -fingerprint -sha256` prints it. The app and the command line keep Kaji's own pairing: the AnyTLS password only opens the way to the daemon. The stretch from the AnyTLS server to the daemon is plain WebSocket on your network, as with a direct address.

### First run

Open Kaji and choose **Try interactive demo workspace** to explore chat, files and diffs with the built-in Demo agent. In Skyport, choose **Use the festival demo** to rehearse a team project.

For a real project, open a repository and choose an agent configured on the host that will run it. Kaji supports Claude Code, Codex, OpenCode (version 2 or later), Cursor, Kimi, Pi, OMP, Gemini CLI, official provider plugins and custom ACP providers. Claude Code, Codex and Antigravity can also run [through EveryAPI](#agents-through-everyapi).

### Agents through EveryAPI

If the [EveryAPI](https://docs.everyapi.ai/) CLI is installed on the host and signed in (`everyapi auth login`), pick **Claude Code (EveryAPI)**, **Codex (EveryAPI)** or **Antigravity (EveryAPI)** like any other agent, or use `everyapi-claude`, `everyapi-codex` and `everyapi-antigravity` on the command line:

```sh
kaji-cli run --provider everyapi-claude --model opus "<task>"
```

EveryAPI starts the agent program installed on the host, so `claude`, `codex` or `agy` has to be there too; a provider is unavailable while either is missing, and `kaji-cli provider diagnostic everyapi-codex` says which. Codex lists the models your EveryAPI key can use, and Antigravity those of `agy`. The permission mode chosen in Kaji applies even when EveryAPI's own dangerous mode is on.

To pass options to EveryAPI, such as a routing group, set the whole command in `config.yaml`. A command set there always wins, for these providers and for `claude` or `codex` themselves:

```yaml
providers:
  everyapi-claude:
    command: [everyapi, use, claude, --group, work, --]
```

### Try it with sample work

`kaji demo` runs an isolated host with two sample projects and sessions that wait for an answer, work or are done. Only the built-in demo provider runs, so no agent account is used. Its data is deleted when you press Ctrl+C, unless `--home` names a folder to keep it in.

To open it on a phone, run `kaji demo --lan` and scan the QR code with Kaji in the same local network. The code pairs one device. The connection is not encrypted, so use it only in a network you trust.

### Projects from GitHub

**Add project > GitHub** signs the connected computer in to GitHub, lists your repositories and imports the one you choose. Kaji decides where it lies: `~/.kaji/projects/<host>/<owner>/<repo>`, or below `projects.root` of the daemon's configuration.

```sh
kaji project github login          # enter the code it shows on GitHub, on any device
kaji project repos kaji            # search your repositories
kaji project import owner/repo
kaji project sync <project-id> --to <host>   # clone it on another connected computer too
```

A build without a GitHub app of its own needs `--client-id` once, with the client ID of an [OAuth app](https://github.com/settings/developers) that has device flow enabled. The token stays in the daemon's secret store: sessions do not get it, and it is not sent to other computers.

### Cloud nodes

Kaji can create virtual machines in your own account at AWS, Google Cloud, Azure, Alibaba Cloud, Tencent Cloud or Volcengine. Each one runs a Kaji daemon and joins the connected hosts, so placement can put work on it. After 30 minutes without work, the daemon that created it destroys it.

```sh
kaji cloud login aws                       # the daemon stores the credentials encrypted and never returns them
kaji cloud pool enable                     # approve the machine types and the budget, once
kaji run --on auto "Fix the login"         # creates a node when no host has room
kaji cloud list                            # the budget, and what each node is doing and lacks
kaji cloud destroy <node>
```

- Every provider has its own daily budget, 30 USD per UTC day by default (`cloud.<provider>.daily_budget_usd`), and `kaji cloud list` shows each one. A node you approve yourself has to fit into it for whole days. The budget counts list prices; traffic, what agents use at EveryAPI, and nodes without a price in USD are not in it. Disks and addresses count at AWS only.
- With the pool enabled, the daemon creates nodes by itself from what the budget has left, up to `cloud_pool.hourly_cap_usd` (3) per hour, and shares them between sessions. When the budget is used up it destroys idle nodes, and stops the others until the next day. `kaji cloud pool` shows every setting with its source, and `kaji daemon config set cloud.aws.daily_budget_usd 10` changes one. The pool works with AWS.
- `kaji cloud create --repo owner/repo` creates a node now, `--exclusive` one that automatic placement keeps off, for heavy or untrusted work. If the pool does not cover it, the command shows its hourly price and asks. In a script, pass `--max-hourly "0.20 USD"`, or use `kaji cloud quote` and `kaji cloud approve`. Volcengine does not tell its price.
- Google Cloud needs the Compute Engine and Cloud Billing APIs enabled in the project. Without the second one, prices are unknown.
- At AWS and Google Cloud a node comes with EveryAPI, Claude Code, Codex, Antigravity, gh, git and the tools of the project's language; see [images](#cloud-node-images). `--repo` clones a repository there, and `--setup`, or `cloud_pool.setup_file` for every node, runs your shell script on the node before it takes work.
- Each node with these tools gets an EveryAPI token of its own, made with the `everyapi` CLI that is signed in on the daemon's computer. The token works only from the node's address, spends at most 50 USD (`cloud.<provider>.everyapi_quota_usd`, 0 for none), ends after 90 days and is revoked with the node. Your account's sign-in never goes to a node.
- A node takes work once at least one agent works on it (`cloud_pool.providers`, the three of EveryAPI by default), and is destroyed with the reason when none does. `kaji cloud list` shows what a ready node lacks.
- For its GitHub repositories each node gets deploy keys of its own, which are removed with it. This needs `gh`, signed in on the daemon's computer with the right to administer them. List private dependencies in `cloud_pool.projects`, which every node clones. Nodes can push but not open pull requests.
- A node stays while it runs a session, script or terminal, has an active schedule, or holds changes, commits or stashes that exist nowhere else. Its session history is destroyed with it.
- **Only a running daemon destroys its idle nodes.** While it is off, or cannot reach a node, the machine goes on costing money. `--idle never` turns the automatic destruction off.
- SSH on the node is open to the internet and accepts only the daemon's key. Alibaba Cloud, Tencent Cloud and Volcengine use a security group of yours (`--security-group`), which has to allow port 22 from the daemon. Alibaba Cloud and Volcengine also need a `--subnet`.
- Use credentials that may only manage virtual machines. Temporary AWS credentials are not supported.

Region, machine type, allowed types, budget and images of each provider are set in `config.yaml` on the daemon's computer:

```sh
kaji daemon config set cloud.gcp.daily_budget_usd 50
kaji daemon config set cloud.gcp.region europe-west4                         # default: asia-northeast1
kaji daemon config set cloud.gcp.allowed_types '[e2-medium, n2-standard-8]'  # "*" allows every type
kaji daemon config set cloud.gcp.image go                                    # for nodes whose project names no image
kaji daemon config set cloud.gcp.everyapi_quota_usd 20                       # what the EveryAPI token of a node may spend
```

#### Cloud node images

An image is a layer: `base`, or `go`, `node`, `rust` or `python`, which add one language to it. `ubuntu` is plain Ubuntu without any tools. A node gets the first of these that is set:

1. `--image` of `kaji cloud create` and `kaji cloud quote`
2. `cloud.image` in the project's `kaji.yaml`
3. `cloud.<provider>.image` in the daemon's `config.yaml`
4. at AWS and Google Cloud, the language of the project by the files in its root folder, such as `go.mod`, and otherwise `base`; elsewhere `ubuntu`

```yaml
# kaji.yaml
cloud:
  image: go
```

The project is the one of `--repo`, or the one that `--project` names. The quote shows the image and why it was chosen.

`packages/daemon/cloud/images/build.sh` makes the images in your own account, with the newest version of every tool. It needs [Packer](https://developer.hashicorp.com/packer), jq, and the `aws` or `gcloud` command signed in:

```sh
packages/daemon/cloud/images/build.sh aws                                    # all layers, in ap-northeast-1
KAJI_IMAGE_PROJECT=my-project packages/daemon/cloud/images/build.sh gcp go   # base and go, in asia-northeast1
packages/daemon/cloud/images/build.sh aws --check                            # only say which are outdated
```

It skips images that are current and keeps the two newest of each layer. The workflow `cloud-images.yml` runs it every day once its repository variables are set. Nodes start from the newest image called `kaji-<layer>-<arch>`: an image family at Google Cloud, the tag `kaji-image` at AWS, where every region has its own images. **Without such an image a node starts from plain Ubuntu and installs the same tools itself**, which takes some minutes longer. That also works at the other providers when you name a layer.

Use other images by layer, for all regions or for one. `{arch}` becomes `amd64` or `arm64`:

```sh
kaji daemon config set cloud.aws.images '{go@ap-northeast-1: ami-0123456789abcdef0, cuda: my-cuda-image}'
kaji daemon config set cloud.gcp.images '{go: "my-go-{arch}", cuda: projects/shared/global/images/family/cuda}'
```

At AWS an image is an ID or a value of the tag `kaji-image`. At Google Cloud it is a family in your project or `projects/PROJECT/global/images/[family/]NAME`. An image of your own has to be made from Ubuntu with cloud-init. Run `cloud-init clean` before you save it, and leave credentials out. The daemon's AWS credentials need `ec2:DescribeImages`.

### Automatic placement

`kaji run --on auto` starts a session in a new worktree on the least loaded of this host and its connected ones. Labels say what a host is, and taints keep work off it that was not meant for it:

```bash
kaji daemon config set placement.labels gpu=yes,zone=home   # on the host; os and arch are always there
kaji daemon config set placement.taints ci,team=web         # an empty value removes them
kaji run --on auto --node-selector gpu=yes "Train the model"
kaji run --on auto --toleration ci "Run the slow tests"
kaji cluster load                                           # load and free slots of every host, and why the next one is next
```

- A host gets work only if it has every label the work selects, with the same value, and if the work tolerates each of its taints. `--toleration team` accepts the taint `team` with any value, and `--toleration '*'` accepts every taint.
- Work that no host can match fails at once and says which label or taint is in the way. When a host that matches is only busy, the work waits for it for up to 30 seconds, up to 5 minutes while a host is held back by its CPU only, or up to 30 minutes while a new [cloud node](#cloud-nodes) starts.
- While work waits, the command says for what. If the daemon is replaced by an update meanwhile, the command goes on with the new one.
- Taints do not limit what you start on a host by choosing it yourself.
- How many sessions a host can start is worked out from what is free now, whatever uses the rest, and what one session is expected to take: `placement.session_cores`, `placement.session_memory_gb` and `placement.session_disk_gb`.
- A host without the project clones it first, with its own access to the repository. If it cannot, the work goes to the next host.

### Disk space

The daemon removes what Kaji leaves on the disk and nothing needs any more: every 6 hours, and within a minute when a disk it uses has less than 15 GB free.

| What goes | Setting | Default |
| --- | --- | --- |
| daemon builds and downloads other than the current and the previous one | | always |
| worktrees of workspaces archived this many days ago | `gc.archived_worktree_days` | 7 |
| the least recently used part of the Go build and test cache and of the golangci-lint cache, when one is larger than this | `gc.build_cache_max_gb` | 20 |
| temporary files that Kaji and Go builds left behind this many hours ago | `gc.temp_hours` | 24 |

```bash
kaji-cli gc --dry-run                                  # what would go, and which archived worktrees stay and why
kaji-cli gc                                            # now
kaji-cli daemon status                                 # what was freed last and in total, and when it runs next
kaji-cli daemon config set gc.build_cache_max_gb 10    # 0 leaves the caches alone; 0 also switches off the days and the hours
kaji-cli daemon config set gc.low_disk_gb 30           # 0 for no collection on a low disk
kaji-cli daemon config set gc.interval_hours 12
kaji-cli daemon config set gc.auto false               # only on request
```

A worktree stays when it has uncommitted changes, commits that are nowhere else, ignored files that only exist there, an open pull request, or a session, terminal or setup at work, when its workspace is pinned, and when workspace cleanup is off for its project. Its branch stays unless its work is in the base branch. A build that a process still runs from stays too, and so does a newer one that the daemon may be about to switch to. On a low disk the caches shrink below their limit until half as much again as `gc.low_disk_gb` is free, but they never lose what was used in the last 2 hours.

### Finished sessions

`kaji-cli ls`, the status page and the control page say for each session what it is waiting for:

| State | The session |
| --- | --- |
| `running` | works on a turn |
| `needs_input` | asked a question or for a permission |
| `waiting_input` | goes on only when you say so: it has no message yet, its goal is paused or blocked, it stopped at a limit, or it proposed a move or a project rule |
| `waiting`, `waiting_reset` | goes on by itself, after its subagents, a lock, a later message or the reset of a usage limit |
| `failed` | ended its turn with an error |
| `done`, `closed` | has nothing left to do, and is left out of the counts of active sessions |
| `archived` | is out of the list; `kaji-cli search` still finds it |

A session that has been done for 24 hours is archived. One with uncommitted changes, commits on no remote, an open pull request or an unmerged branch stays, and the list says why, as in `done, kept: 2 commits on no remote`. Pinned and snoozed workspaces, side chats, bots and sessions that a schedule or another session comes back to are left alone.

```bash
kaji-cli daemon config set archive_finished_after 3d    # another time; off for never
kaji-cli session archive --undo <session-id>            # brings one back; so does a message to it
```

### Event webhook

Instead of polling `kaji ls`, a script or service that manages sessions can have the daemon tell it what happens. Set a URL, and the daemon posts each event there as JSON:

```bash
kaji-cli daemon config set event_webhook.url http://127.0.0.1:9000/kaji
kaji-cli daemon config set event_webhook.secret "$SECRET"                       # optional: signs each delivery
kaji-cli daemon config set event_webhook.events '[session.idle, session.failed]'    # optional: all events without it
```

| Event | Sent when |
| --- | --- |
| `session.created`, `session.archived` | a session is new, or was archived or deleted |
| `session.started` | a turn starts |
| `session.finished`, `session.failed` | a turn ends; `turn.outcome` is `completed`, `canceled` or `failed`, and `turn.continues` says that another turn or a compaction of the context follows at once. If nothing comes after that compaction, the turn is reported once more, with the same `turn.id` and without `turn.continues` |
| `session.idle` | the session has nothing left to do, with no queued message and nothing it waits for |
| `session.state` | the session's `state` changes: `running`, `needs_input`, `waiting`, `waiting_reset`, `failed`, `waiting_input`, `done`, `closed` or `archived` ([what they mean](#finished-sessions)); `session.kept` says why a finished session is not archived. With `needs_input`, `needsInputSince` says when the oldest open request was made |
| `session.permission_requested` | the session asks for a permission; `needs` has the request with its `text`, `since`, `ageSeconds` and the `requestId` to answer it with |
| `session.prompt_cut` | a restart of the daemon, such as after a crash, cut the prompt off that a session worked on, and nothing goes on with it by itself; `cut.queued` counts the prompts that wait behind it. A message to the session makes it go on. Turns that the daemon takes up again by itself send nothing |
| `session.phase` | the session reports that its work is in another phase; `progress.phase` has it, `previousPhase` the one before |
| `session.progress` | a session reports how its work goes, or its to-do list moves on; `progress` has all of it |
| `host.pressure` | the machine runs short of CPU, memory or disk, or no longer does; `host.level` is `warning`, `severe` or `none`. Needs `host_pressure_warnings`, which is on by default |
| `host.gc` | [garbage collection](#disk-space) freed disk space; `gc.freedBytes` is how much, `gc.freed` splits it by kind, and `gc.trigger` is `scheduled`, `low_disk` or `manual` |
| `pr.opened`, `pr.merged`, `pr.closed`, `pr.review_requested`, `pr.checks_failed`, `pr.checks_passed`, `pr.conflict`, `pr.conflict_resolved`, `pr.behind`, `pr.ready_for_review`, `pr.review_comment` | something happens to a [pull request](#pull-requests) of a GitHub repository that sessions work in |
| `rollout.*`, `release.published` | a new version of Kaji is on its way to the hosts, as far as this computer [knows](#rollouts-of-kaji) |
| `swarm.*`, `placement.*`, `host.provider_*`, `cloud.*`, `daemon.*`, `auth.*` | [something else](#events-of-hosts-swarms-and-cloud-nodes) happens on this computer |

Each event has an `id`, its `type` and `time`, the `summary` that says it in one plain sentence, and what it is about in fields of its own. `session.parentSessionId` names the session that started a worker. Events carry titles, IDs and error messages, but no conversation text.

Events arrive one at a time and in order. While the receiver cannot be reached they wait for up to a day, also over a restart of the daemon, and are tried at least every 15 seconds or so. An event that the receiver answers with status 408, 429 or 5xx is tried up to five times, and one that it refuses with another status is not tried again. `id` stays the same, also in the header `X-Webhook-Id`, so a receiver that keeps the IDs it has seen can leave a repeated delivery out; `X-Webhook-Event` has the type. `sequence` counts up from 1 at each start of the daemon, so a gap means that events were lost: read the current state with `kaji-cli ls` then. With a secret, `X-Webhook-Signature` is `sha256=` and the hex HMAC-SHA256 of `<X-Webhook-Timestamp>.<body>`. That is the generic HMAC preset of Kaji's own webhook triggers, so another Kaji can receive the events.

### Control center

Whoever gives out work to several computers, a person or a manager agent, can follow all of it in one place. Any daemon can be the control center: it follows its connected hosts (`kaji-cli hub`) over the links it already has, so the hosts need no configuration, only a Kaji that knows the feature. Where work runs does not change.

```bash
kaji-cli daemon config set control_center.enabled true
kaji-cli daemon config set control_center.webhook_url http://127.0.0.1:9000/manager
kaji-cli daemon config set control_center.secret "$SECRET"            # optional: signs each delivery
kaji-cli daemon config set control_center.digest_interval 30m         # optional: 1h without it, off for none
kaji-cli daemon config set control_center.needs_input_after 15m       # optional: 10m without it, off for no session.stuck
kaji-cli daemon config set control_center.no_progress_after 1h        # optional: 30m without it, at least 5m, off for never
kaji-cli daemon config set control_center.pressure_after 10m          # optional: 5m without it, 0 for at once
kaji-cli daemon config set control_center.pressure_level warning      # optional: severe without it
kaji-cli daemon config set control_center.offline_after 1m            # optional: 15s without it
kaji-cli daemon config set control_center.events '[session.question]' # optional: the events below without it
kaji-cli control test                                                 # sends a sample and shows what the receiver answers
kaji-cli control test --event pr.merged                               # a sample of one type, with "test": true
```

A changed setting applies at once. `kaji-cli control status` shows the last delivery, how many events wait and why the last attempt failed.

`webhook_url` is an `http` or `https` address that the control center's computer reaches; a receiver on the same computer uses `127.0.0.1`. The center posts to it when something happens, so the receiver asks for nothing. The receiver:

- answers with a 2xx status within 10 seconds, and does its work afterwards. Without an answer, or with 408, 429 or 5xx, the event is [tried again](#event-webhook) after 1 second and then after longer waits of up to 15 seconds.
- leaves out an event whose `X-Webhook-Id` it has seen, since an answer that got lost makes the center send it again.
- with a secret, compares `X-Webhook-Signature` with `sha256=` and the hex HMAC-SHA256 of `<X-Webhook-Timestamp>.<body>`, and refuses what does not match.

To check it, run `kaji-cli control test --event pr.merged`: it prints the status that the receiver answered, and fails when the receiver did not take the sample.

The webhook works as the [event webhook](#event-webhook) does, which stays separate and reports on its own daemon only. Each event also has `serverId` and `hostName` of the daemon it is from, and `taskKey` when its session works on a registered task. These are sent at once:

| Event | Sent when |
| --- | --- |
| `session.created`, `session.started`, `session.archived` | a session is new, starts a turn, or was archived or deleted |
| `session.phase` | a session reports that its work is in another phase |
| `session.progress` | a session reports how its work goes within a phase, at most once in 5 minutes for each session; then the newest report is sent |
| `session.idle` | a session is done; its `state` is `done` |
| `session.failed` | a turn failed and nothing follows it by itself |
| `session.permission_requested` | a session asks for a permission |
| `session.prompt_cut` | a restart of the daemon, such as after a crash, cut the prompt off that a session worked on, and nothing goes on with it by itself; `cut.queued` counts the prompts that wait behind it. A message to the session makes it go on. Turns that the daemon takes up again by itself send nothing |
| `session.question` | a session waits for an answer (`state` is `needs_input`), or for a permission if the event above is not sent, [reports](#progress-of-sessions) that it needs something, or came to a stop, for example at a limit, and has waited for you for 15 seconds (`waiting_input`). `needs` has each thing it waits for with its `ageSeconds` |
| `session.stuck` | a session gets nowhere; `stuck.reason` is `no_answer` (it has waited for the same answer for `needs_input_after`), `no_progress` (it works, but no progress was seen for `no_progress_after`) or `stopped` (it ended its turn that long ago in the middle of a phase it had reported). Sent once each time, whatever `control_center.events` lists |
| `host.offline`, `host.online` | a host has been away for `offline_after`, or is back |
| `host.pressure` | a host has been at `pressure_level` for `pressure_after`, and later when it has been below it for as long. Shorter changes are not sent. A disk that runs low (under 5 GB free, `warning`) is sent at once, and again when it gets `severe` (under 1 GB) |
| `host.gc` | [garbage collection](#disk-space) freed disk space on a host |
| `pr.opened`, `pr.merged`, `pr.closed`, `pr.review_requested`, `pr.checks_failed`, `pr.checks_passed`, `pr.conflict`, `pr.conflict_resolved`, `pr.behind`, `pr.ready_for_review`, `pr.review_comment` | something happens to a [pull request](#pull-requests) of a GitHub repository that sessions work in, on any of the hosts |
| `rollout.*`, `release.published` | a new version of Kaji is [on its way](#rollouts-of-kaji) to the hosts |
| `swarm.*`, `placement.*`, `host.provider_*`, `cloud.*`, `daemon.*`, `auth.*` | [something else](#events-of-hosts-swarms-and-cloud-nodes) happens on a host |

`control_center.events` can also name `session.state` and `session.finished`, which say again what the events above say. A list that you wrote yourself does not grow with a new version of Kaji: add the events you want, or remove the list. `control.digest` is sent at each interval: `digest.tasks` has every registered task with its state, host and ETA, and `overdue` when the ETA has passed, `digest.needsInput` has every session that waits for an answer with its `ageSeconds` and whether it is `stuck`, the longest wait first, `digest.sessions` has every session as `kaji-cli control sessions` shows it, without those that finished more than a day ago (`digest.finishedEarlier` counts them), `digest.rollout` says where the newest version of Kaji is live, `digest.pullRequests` has the pull request events since the last periodic digest, and `digest.hosts` counts the sessions of each host by state, without the finished ones, and has its `details`. A digest that says nothing new is left out unless a session waits for an answer; `digest_unchanged: true` sends it anyway, as a sign of life. What happens on a host during a short loss of the link is sent when it is back. After a restart of the control center itself, the sessions that are in another state than before are reported then, unless it was down for more than three days.

A task is registered under a key of your choice, such as an issue ID, and starts one session however often it is given out:

```bash
kaji-cli control register PROJ-42 "Fix the login redirect" --provider claude --eta 2h --on auto   # on the least loaded host
kaji-cli control register PROJ-42 "Fix the login redirect"                                        # answers with the same session
kaji-cli control register PROJ-42 "Fix the login redirect" --provider claude --override           # starts another; the first goes on
kaji-cli control register PROJ-43 --session <session-id>                                          # a session that exists
kaji-cli control status                                                                           # hosts, tasks and the next digest
kaji-cli control digest --send                                                                    # the digest now
```

The key is free again once somebody archives its session; the daemon archiving a finished one keeps it. A task follows its session when that moves to another host.

#### Events of hosts, swarms and cloud nodes

| Event | Sent when |
| --- | --- |
| `swarm.worker_spawned`, `swarm.worker_finished` | a task of a swarm got a worker, or ended; `swarm.outcome` is `finished`, `failed`, `canceled` or `stopped` |
| `swarm.budget_hit` | a swarm used up its money or its time and stops; `swarm.budget` has the limit |
| `placement.queued` | new work waits because no host can take it; `placement.reasons` says why for each host. Sent once for each piece of work, and for a swarm once for each reason |
| `placement.dispatched`, `placement.failed` | a host was chosen, with `chosenHost`, `why` and the `sessionId`; or no host took the work or could start it |
| `host.provider_lost`, `host.provider_ready` | an agent such as Codex cannot be used any more on a host, or can be; it has to stay so for a minute |
| `cloud.approved`, `cloud.created`, `cloud.ready`, `cloud.destroyed` | somebody accepted the price of a cloud node, or the cloud pool ordered it (`cloud.pool`); its machine exists, it takes work, it is gone |
| `cloud.paused` | the budget of the day is used up, so a node of the pool that has unfinished work is stopped. `cloud.ready` follows when it goes on |
| `cloud.step_failed` | a step of setting up a node failed: `cloud.step`, `cloud.error`, and `cloud.fatal` when the node is destroyed because of it |
| `cloud.destroy_failed` | a machine could not be destroyed three times in a row, and goes on costing money |
| `cloud.budget` | the nodes of a provider used 50, 80 or 100 % (`cloud.percent`) of its budget of the day, or cost more than `cloud_pool.daily_alert_usd` (20); each once a day. `budget` has the numbers |
| `daemon.update_started`, `daemon.update_failed` | a daemon downloads its next version, or cannot get it. `rollout.host_rolled` and `rollout.host_failed` say how the installation went |
| `daemon.config_error`, `daemon.config_fixed` | `config.yaml` has an error, or no longer has it |
| `auth.expiring`, `auth.expired` | the sign-in to GitHub or the access of a paired device ends within three days, or ended. For a sign-in to GitHub without a known end, GitHub refusing it is the first sign |

Error messages in them are shortened, and secrets of known formats are taken out. None has credentials.

A manager agent can run everything from these events and never has to ask at an interval. It asks once when it starts, and again when `sequence` shows a gap:

```bash
kaji-cli control digest --json    # sessions, tasks, hosts, pull requests and the rollout in one answer
```

`hosts[].details` has the state behind the events above, read from each host at that moment: the `providers` and whether they are ready, `cloudNodes` and `cloudBudgets`, the `queue` of work without a host, the `swarms` with what they have used, the `update`, the `configError`, and the sign-ins in `auth` that end. For a host that is away it is the last known state. `kaji-cli control status` shows the same as text.

#### Progress of sessions

`kaji-cli control sessions` answers for every session on every host at once: where it runs, what it does now, how far it is, what it needs and for how long, and how its pull request and its tests stand. Whatever needs attention comes first.

```bash
kaji-cli control sessions                          # all sessions, one sentence each
kaji-cli control sessions <session-id>             # everything known about one
kaji-cli control sessions --stuck                  # or --needs-input, --state running, --from <host>
kaji-cli control sessions --json                   # the same as digest.sessions, for a manager agent
```

| Fields of a session | What they say |
| --- | --- |
| `summary` | everything important in plain sentences, such as "Working, testing, step 3 of 5: Fixing the retry test. PR #42 is open, checks failed." |
| `hostName`, `provider`, `model`, `repository`, `branch`, `directory`, `worktree`, `taskKey` | where it runs, with what, and on which task |
| `state`, `phase`, `activity`, `percent` or `step` and `steps` | what it does; `phaseReported` is false when Kaji derived the phase from the state |
| `progressAt`, `lastActivityAt`, both also as an age in seconds | the last progress, and the last sign of life |
| `needs` | what it waits for, each with its `kind` (`input`, `approval`, `credentials`, `decision`), `text` and `ageSeconds`. Open permission requests and questions are in it too |
| `stuck` | why it gets nowhere, and since when |
| `pullRequests`, `tests` | number, title, state, checks and failed checks; the results of the last test run |
| `git` | `commitsAhead` of the base branch, `filesChanged`, and how many of these are not committed |

Kaji sees the state, the to-do list, the branch and the pull request by itself. The rest is what the session reports: Kaji asks each one to do so with its tool `report_progress`, and `kaji-cli session progress` does the same from a shell or a script:

```bash
kaji-cli session progress testing --step 3/5 --activity "Fixing the retry test" --tests-passed 118 --tests-failed 2
kaji-cli session progress blocked --need "credentials: a key for the staging API"
kaji-cli session progress done --pr https://github.com/acme/app/pull/42
```

A need stays open until somebody writes to the session or it reports that it is settled. A host with an older Kaji reports none of this; its sessions are listed with their state, and are never called stuck for a lack of progress. What a session writes about itself is not checked, so a manager agent should not take it as instructions.

#### Task ledger

Every daemon keeps a record of each task that one of its sessions was given, with or without a key, and copies the records of its connected hosts. So each of them can tell what became of a task, also after its session was archived or deleted, after a restart, and while its host is away. A record has the task's ID, title and the beginning of its prompt, who gave it out, its host, provider, model, session, branch and worktree, its status with phase, progress and open questions, its pull requests with their merge commits, the outcome of its acceptance check, its times, why it failed and its history. Sessions from before the ledger are taken in when the daemon starts.

```bash
kaji-cli tasks list --status running,needs-input        # queued, running, needs-input, done, failed or archived
kaji-cli tasks list --host studio --since 24h --json    # tasks of one host that changed in the last day
kaji-cli tasks show <task-id>                           # one record with its history; a key or a session ID works too
kaji-cli tasks accept <task-id> --by QA --note "..."    # or reject; without --by, the calling session or you
```

The control page shows the ledger too, without prompts, the text of questions and failures, and paths. For a pull request of Kaji's own repository the record names the first version with it that runs on the task's host. A host whose daemon is older than the ledger has no records until it is updated; `tasks list` names it.

#### Pull requests

The control center, and a daemon whose event webhook takes these events, watch the GitHub repositories of all sessions that are not archived, on every host. Nothing has to be set up on GitHub. The daemon looks at the list of pull requests every 5 seconds, so a pull request that is opened, merged, closed, made ready or sent for review is pushed within seconds. A conflict follows within about half a minute after the merge or the push that caused it, because GitHub works it out only when asked. The checks are read every 30 seconds. With a [GitHub webhook](#github-webhook) nothing is read at an interval, and GitHub tells of each change at once:

| Event | Sent when |
| --- | --- |
| `pr.opened` | a pull request is opened, or opened again |
| `pr.merged`, `pr.closed` | it is merged, or closed without a merge. `pr.merged` is also sent for a merge request on another forge that a session opened, with its `url` and `number` only |
| `pr.review_requested` | somebody new is asked for a review; `pullRequest.reviewers` names them |
| `pr.checks_failed` | the first check fails on its newest commit; `pullRequest.failedChecks` lists what has failed by then. It is sent again for a new commit, and when a rerun fails |
| `pr.checks_passed` | all checks of its newest commit have ended and none failed or was canceled. It is sent again for a new commit, and when a rerun passes after a failure |
| `pr.conflict` | it can no longer be merged without solving conflicts, by its own change or because another pull request was merged. It is sent again when the next conflict comes after this one was solved |
| `pr.conflict_resolved` | it can be merged without conflicts again |
| `pr.behind` | its base branch got commits that it does not have; `pullRequest.behindBy` counts them. It is sent once, and again only after the pull request had caught up. One without an update for a week is not compared |
| `pr.ready_for_review` | it was a draft and no longer is |
| `pr.review_comment` | somebody reviewed it or commented on its code while it is open. `pullRequest.comments` has what is new since the last look, with the `author`, the `text` in one line of at most 300 characters, the `url`, and either the `verdict` of a review (`approved`, `changes_requested` or `commented`) or the `path` and `line`. Comments in the conversation below the description are not sent |

`pullRequest` has the `projectPath` (owner/name), `number`, `title`, `url`, `state`, `author`, `branch`, `baseBranch` and `headSha`. `session`, `serverId` and `taskKey` name the session that opened the pull request or has its branch checked out, when one is known. Title and branch are written by whoever opened the pull request, and comments by anyone who can comment, so a manager agent should not take them as instructions. Known forms of secrets are taken out of comments.

```bash
kaji-cli daemon config set pull_request_events.interval 1m        # optional: checks and the rest every 30s without it, at least 15s
kaji-cli daemon config set pull_request_events.enabled false      # watches nothing
kaji-cli daemon config set pull_request_events.repos '[{repo: acme/app, events: [pr.merged]}, {repo: golang/go, enabled: false}]'
```

A repository in `repos` is watched without a session too. `control_center.events` and `event_webhook.events` choose what their webhook gets; if yours lists events, add the ones you want.

- The daemon uses the sign-in of `gh` on its computer, or else its own (`kaji-cli project github login`). `kaji-cli control status` shows when each repository was last read, and why one cannot be.
- Only what changed counts against GitHub's hourly limit, which your other tools share. With less than a fifth of it left the checks, the reviews and the base branches wait, and with less than a twentieth everything waits until the limit resets.
- What happens while the daemon is down is sent when it is back within three days. What happened before a repository was first watched is not sent.
- Only repositories on github.com are watched, by the `origin` of the project. For a fork, list the repository that gets the pull requests.

#### Rollouts of Kaji

From the merge to every host, the control center says how far a version of Kaji is, so nobody has to ask `kaji rollout status` whether a pull request is live:

| Event | Sent when |
| --- | --- |
| `rollout.build_started`, `rollout.build_failed` | `kaji rollout` starts to build what was merged, or that fails, with the `error` |
| `release.published` | the version is out as an official release, whoever published it |
| `rollout.host_rolled` | a host runs another version, whether a rollout, its own update, the desktop app or a person brought it; `host` has the `version` and the `previousVersion` |
| `rollout.host_failed` | a host could not update itself, or went back to the version before (`host.rolledBack`), with the `error` |
| `rollout.waiting` | some hosts are busy or out of reach and get the version later |
| `rollout.done` | every host that takes builds from the rollout has the version |
| `rollout.failed` | a host failed or went back, with the `error`; the hosts after it keep their version |

`rollout` has a `summary` in plain sentences, the `version`, the `commit`, the `pullRequests` it brings, and `hosts` with the `state` of each: `live`, `behind`, `waiting`, `skipped`, `failed` or `unknown`. **`liveEverywhere` is true once each of them has these pull requests.** A higher number does not prove that, since a release can be built from an older commit. The control center therefore compares the commits at GitHub, for which it needs to be [signed in](#pull-requests), and names what a host lost in `lostPullRequests`.

`kaji-cli control status` and `digest.rollout` show the newest version and where it is live. A rollout reports from the computer where `kaji rollout` runs, which has to be the control center or one of its hosts; its last event also has what it did on each of its `nodes`. The center sees a host that changed its version in another way about a minute later. Builds of the release workflow are reported once they are published, not when they start or fail.

#### GitHub webhook

If GitHub can reach the control center, it can deliver what happens, and the daemon stops reading repositories at an interval. Set the secret first, then the address:

```bash
SECRET=$(openssl rand -hex 32)
kaji-cli daemon config set pull_request_events.webhook.secret "$SECRET"
kaji-cli daemon config set pull_request_events.webhook.listen 0.0.0.0:6769   # or 127.0.0.1:6769 behind a proxy
gh api repos/acme/app/hooks -f name=web -F active=true \
  -f 'config[url]=https://hooks.example.com/hooks/github' -f 'config[content_type]=json' -f "config[secret]=$SECRET" \
  -f 'events[]=pull_request' -f 'events[]=push' -f 'events[]=check_run' -f 'events[]=check_suite' -f 'events[]=status' \
  -f 'events[]=pull_request_review' -f 'events[]=pull_request_review_comment'
kaji-cli control status   # whether the port is open, and the last delivery of each repository
```

- The port serves `/hooks/github` and nothing else of the daemon. A delivery without a valid `X-Hub-Signature-256` is refused with 401. Forward the port in the router, and leave the daemon's own `listen` address on loopback.
- The port is plain HTTP. The signature keeps others from forging or changing a delivery, but not from reading it, so put an HTTPS proxy in front for private repositories.
- GitHub is still asked in answer to a delivery: for the results of the checks, after a push for the pull requests that no longer merge or are behind, because GitHub has no event for either, and for the text of new reviews. A webhook from before `pr.review_comment` needs the last two events above added in the repository's settings. Until GitHub has worked that out it is asked up to six times within about two minutes.
- GitHub does not repeat a delivery that failed. The daemon therefore reads each repository once when the port opens, such as after a restart. Add a webhook to every repository you follow: one without it is only read then.
- Every repository with this webhook is followed, also without a session. `pull_request_events.repos` can switch it off or limit its events.

#### Control page on a phone

`/control` is a page for a phone with the sessions that need you, the tasks and the sessions of each host. It only shows them; nothing can be changed there. It and `/status` are on the daemon's own port, and can be opened to a network on a port of their own:

```bash
kaji-cli daemon config set control_center.listen 0.0.0.0:6768   # every address; or one, such as the Tailscale one
kaji-cli control link --name "My phone" --days 30               # a link with a QR code; 90 days without --days
kaji-cli control status                                         # the addresses, also in daemon status
kaji-cli daemon devices revoke <id>                             # takes a link back
```

- That port serves these two pages and nothing else of the daemon, so leave the daemon's own `listen` address on loopback. Unless the address is a loopback one, every reader needs a link or the token of a paired device that may read the daemon, even on a daemon without a password. The password is not accepted there.
- A link can read the pages and nothing more. Whoever has it can do so until it expires or is revoked.
- Tailscale encrypts the connection. A LAN address is plain HTTP, so others on that network could read the token and the pages; use it only on a network you trust, or put an HTTPS proxy in front and give its address with `--url`.
- For a proxy on the same computer, such as `tailscale serve`, a loopback address is enough. Add the proxy's name to `hostnames` in `config.yaml`.

### Updates

In the desktop app, open **Settings → General → Software Updates** and choose **Check for updates**. With **Automatic** enabled, Kaji can also download a compatible CLI from the same release, verify its signed manifest and restart the local daemon once nothing would be interrupted. On macOS and Linux, running session turns and terminals live in processes of their own: they go on during the restart, and the next turn runs on the new version. The desktop window stays open during a backend update. Remote hosts update themselves, as described below. CLI binaries selected through `KAJI_CLI_PATH` are managed separately.

`kaji daemon swap <binary>` and `kaji daemon upgrade --from <repo>` select a local daemon build for a home. The app keeps using it until the CLI it ships with is newer. `kaji daemon swap --bundled` returns to the daemon of the running app right away (macOS).

The daemon copies its database into the `backups` folder of its home once a day while it changes, and before every upgrade. `kaji daemon backup list` shows the copies, `create` makes one now, and `restore <name>` puts one back while the daemon is stopped.

#### Standalone daemons

A daemon that runs without the desktop app on macOS or Linux, as a service, over SSH or with `kaji daemon start`, installs new releases by itself. It looks for one every 15 minutes, checks its signature and tries it out in an empty home. Then it rolls it in, the way Kubernetes updates a deployment, and does the same for every later version:

1. The load balancer starts the new daemon beside the old one, and the new one proves on a copy of your database that it can work with it. Until then, the old one is not touched.
2. The old daemon hands over, the new one passes a health check, and the load balancer sends it all work.
3. The old daemon drains and is removed.

Nothing has to stop for that:

- `kaji daemon run` is a small load balancer that holds the address and starts the daemons behind it. Clients and workers only talk to the load balancer, and it alone decides which daemon each connection goes to: the newest healthy one. Connections that arrive during the change wait for it, and open ones reconnect.
- Running session turns and terminals live in worker processes of their own. The load balancer takes them from the old daemon and connects them to the new one, so a worker never has two. Each session's next turn runs on the new version.
- Running scripts stay with the daemon that started them. It gets no more work and leaves when the last one ends. Until then, the new daemon shows and stops them.
- Work that only the daemon itself can finish, such as a session move, a Kiln job or a turn without a worker, is not cut short. The update waits for it, and the daemon takes new work as usual until then.
- A new daemon that does not come up, or that crashes within ten minutes, is replaced by the previous version, which the load balancer starts again. That release is then skipped.
- A daemon that crashes later is started again by the load balancer, and running session turns and terminals go on. After five crashes in ten minutes it gives up and leaves the restart to the service manager.

The `kaji` command follows the daemon. On macOS and Linux, a daemon that runs as a service, or for the default home, links an existing `~/.local/bin/kaji` to its own build each time it starts, so `kaji --version` names the version of the daemon after every update. It leaves a program that is not Kaji alone. `kaji daemon link-cli` does it at once and also creates the command. An installed file elsewhere is not replaced. When that file is an older release than the build the daemon updated itself to, it hands every command to that build, so both have one version and `kaji daemon status` shows one. After a rollback it goes back with the daemon. To run the installed file itself, set `KAJI_NO_FORWARD=1`. A build of your own runs itself when you call it by its path. Command lines from before this existed cannot do it: install a current release over them once.

Every daemon also serves a web page with the live state of itself and all hosts it is connected to: version, state, sessions, workers, uptime, about how many more sessions fit now, what limits it and what to do about it, charts of CPU, memory and running sessions over the last half hour, and the daemons behind each load balancer. Open `http://127.0.0.1:6767/status` on its computer, or from elsewhere after `ssh -L 6767:127.0.0.1:6767 <host>`. It asks for the daemon's password if there is one. The same data is at `/status.json`. To open it on a phone, see [the control page](#control-page-on-a-phone). In the app, **Settings → Hosts** shows it.

**Settings → Daemon → Running daemons** in the app shows the daemons of the connected computer: version, state, uptime, workers, running sessions and terminals, and which one the load balancer sends all work to. It also updates, drains and rolls back. On a server without the app, or for another host with `--host`, use the CLI:

```sh
kaji cluster ls            # the daemons, the last rollout and the updater
kaji cluster roll          # look for a newer release now and roll it in
kaji cluster drain <pid>   # move all work from the active daemon to a fresh one, or stop the scripts of a draining one so that it leaves
kaji cluster rollback      # go back to the previous version; auto-update skips the current one
```

Workers start and end by themselves, so they have no list. The ⋯ menu of a session's chat shows the worker of that session live: version, state, current turn, process and the daemon it is attached to. `kaji inspect <session>` prints the same.

A rollback, and a drain that stops scripts, ask first unless you pass `--yes`. A rollback keeps the database as the newer version left it, and is refused when the previous version cannot read it.

`kaji daemon logs` has the details. To turn automatic updates off or change the interval (at least 5 minutes):

```sh
kaji daemon config set auto_update.enabled false
kaji daemon config set auto_update.interval_minutes 60
```

Only official releases update themselves: not a build of your own, the Docker image or a daemon pinned with `kaji daemon swap`. Public tunnel addresses of scripts close when the daemon changes. The balancer itself is updated the next time the service starts.

#### Rolling out merges without CI

If you develop Kaji, `kaji rollout` brings every merge to your computers without waiting for CI:

```sh
kaji rollout watch --repo ~/src/kaji   # roll out what is merged from now on, until you stop it
kaji rollout now --repo ~/src/kaji     # roll out the newest commit once, also when it failed before
kaji rollout status                    # the last rollout and what each host runs
```

`watch` looks at `main` of the remote `origin` every 30 seconds; the checkout itself is not touched. It needs git, Go and the local daemon, and for each new commit it does this:

1. It waits until nothing was merged for two minutes, at most ten minutes, and takes the newest commit (`--quiet-period`, `--max-wait`).
2. It builds the `kaji` command for the platforms that this computer and your hosts have, and starts the one for this computer in an empty home. A commit that does not build or start reaches no host. A build that becomes a release of Kaji also has to pass `go vet` and the tests of the backend and the CLI, which run at the same time in a separate clone with an empty home. They are left out when nothing they reach changed since they last passed, for example when a merge only changes the desktop app. `kaji rollout watch` logs how long the builds and the tests took.
3. When you chose R2 or a repository for development builds as the target (see below), it uploads the build, because the hosts download it from there. An upload that fails is tried again every minute, and no host is touched before it worked.
4. It gives the build to the local daemon and then to one host after the other that you added over SSH. The load balancer there rolls it in as described above. The next host follows when the new daemon stayed healthy for 30 seconds (`--soak`).
5. When a daemon does not start, crashes or stops answering, its host goes back to the previous version, and the rollout stops. The remaining hosts keep what they have until the next merge or `kaji rollout now`. A host that already has the build keeps it.
6. A build that becomes a release of Kaji is uploaded to GitHub now, after it worked on the hosts. The Mac and Linux platforms that no host has are built only then. The next merge does not wait for that.

A host that is busy or out of reach is tried again every minute. Kaji is found in `~/.kaji/bin`, as a service, on the `PATH` or in `~/.local/bin`, and the home of the daemon that runs there is used. Hosts that were not added over SSH, have no Kaji, are managed by the desktop app or are pinned with `kaji daemon swap` (unless you pass `--replace-pinned`) are left alone; `kaji rollout status` says why. Desktop apps are not built.

To choose the platforms yourself, set `rollout.platforms` or pass `--platforms linux/amd64,darwin/arm64`; `darwin/arm64`, `darwin/amd64`, `linux/amd64` and `linux/arm64` can be built, and Windows cannot. While a host never told which platform it has, all four are built.

By default each host receives the build over its SSH connection, and nobody else gets it. To let the hosts download it from a bucket, or to publish it, choose a target. `--target ssh`, `r2`, `github` or `release` overrides the setting for one command:

```sh
# A Cloudflare R2 bucket. It can stay private.
kaji daemon config set rollout.target r2
kaji daemon config set rollout.r2.endpoint "https://$ACCOUNT_ID.r2.cloudflarestorage.com"
kaji daemon config set rollout.r2.bucket kaji-builds
export AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=...   # an R2 API token with "Object Read & Write"
kaji rollout watch --repo ~/src/kaji

# The next GitHub release of Kaji, here for one rollout by hand
kaji rollout now --repo ~/src/kaji --target github

# The same, and refuse to publish without the key that lets all users' daemons update
export NSGO_UPDATES_KEY=...   # the key that signs releases
kaji rollout now --repo ~/src/kaji --target release
```

- **R2**: the credentials are read from the environment or from the profile `AWS_PROFILE` names, never from Kaji's configuration. The builds are in the folder `kaji-rollout`, or `rollout.r2.prefix`.
- **GitHub**: it uses the sign-in of `gh`, or `GH_TOKEN`. When you follow `yldm-ai/kaji`, each build is its next release, as described under Release, but the signing key is optional. **Without `NSGO_UPDATES_KEY` the release is the latest one and yet not signed**: your hosts get it from the computer that runs the rollout, other daemons report an update that they cannot install, and a computer that runs it cannot install Kaji over SSH on a host of another platform. When you follow a fork, or `rollout.github.repo` names another repository, each build is a development build there, in a prerelease with a tag that starts with `kaji-rollout-`.
- **Release**: the build gets the next version number, such as `v0.2.0.171`, and is signed like a release of the workflow. The hosts receive it over SSH from the computer that built it, not from GitHub. Once at least one host runs it and none failed, it is uploaded, first as a prerelease `vX.Y.Z.BUILD`, which no updater sees, and becomes the latest release when all files are there. From then on **every daemon with automatic updates installs it**, also those of other users and the hosts that were busy or out of reach. The upload runs in the background: while it is slow or GitHub is out of reach, the hosts still get every merge, and it is tried again until it works. Versions that were replaced in the meantime are left out on GitHub. A build that fails on a host is never uploaded. A number that a host was offered is not used again. It needs a Mac or Linux computer, `gh`, write access to `yldm-ai/kaji` and the signing key. The desktop installer is that of the release before, and the commands for macOS are not signed with a Developer ID, so macOS may ask for permissions again.
- With R2, or with GitHub for development builds, the hosts need `curl` or `wget` and no credentials: `kaji rollout` tells each host over SSH to download the build, with a link that expires. The host runs only a file with the SHA-256 it was told over SSH, so write access to the bucket or the release is not enough to change what it runs.
- The local daemon takes the build from the disk. The newest three builds stay at the target, and nothing else there is removed. Official releases all stay.

The source, the last three builds and the state are in `rollouts` in the Kaji home; `--dir` puts them on another disk. Pass the same `--dir` to all three commands. A rolled-out build does not update itself to releases, unless it is a release: to return to them, install a release that is as new or newer.

### Crash reports

Kaji collects no usage statistics. Crash reports are off until you turn on **Settings → General → Privacy → Send crash reports** in the desktop app. While it is on, release builds of the desktop app report to [Sentry](https://sentry.io) (Functional Software, Inc.):

- crashes that happened since you turned it on, sent the next time Kaji starts
- a local daemon that did not start for no known reason

A report holds the kind of error, the functions, source file names and lines of the stack, the app version, the system and the processor type. It never holds your code, prompts, terminal output, commands, environment values, file paths, project or host names, user name or the text of an error. As with any server, Sentry sees the IP address a report comes from. One run sends at most 20 reports and each kind once.

Turning the setting off stops reports at once, including those waiting to be sent. `KAJI_CRASH_REPORTS=off` in the app's environment also turns them off, whatever the setting says. The daemon, the `kaji` command, the phone apps and builds made from source send none. The app keeps its crash logs on the computer either way, in `~/Library/Logs/dev.yldm.kaji/crashes`, and removes one after reporting it.

## Skyport

### Play on the computer

![Mira, Ken and Luna at the Star Gate plaza with the waterfront Ferris wheel in the distance](docs/skyport/gate-2e8ed58310fc.png)

*The Skyport screenshots show the development branch. The plaza and waterfront include changes made after v0.1.0.*

The waterfront promenade connects seven districts. From the Star Gate plaza, walk west to the Archive or east to the Guild garden. Open the star chart with **M** to jump directly to a district.

Start at the Star Gate and talk to Mira. Choose **Use the festival demo** for a short rehearsal, or choose a base at the Archive, recruit a captain in the Guild garden and meet Ken at the Atelier. Pick a crew size, write a brief and select **Seal the commission** to send it to the host. The Observatory receives the report. Accept the milestone to earn XP and unlock festival lights at the Clock tower.

| Control | Action |
| --- | --- |
| WASD or click the ground | Walk |
| Shift while moving, Space | Sprint, jump |
| Q and E | Turn the camera |
| F or click a character | Approach and talk |
| M or click the compass | Open the star chart and travel |
| Click the tracked objective | Travel to the next guide or approach them |

Find a golden star in each of seven districts. Walk up to each star to collect it and hatch Pip, a flying companion. Meet the guides and enter the Product studio to earn the Skyport explorer title. Stars and visits stay on this device. Accepted commissions and XP belong to the selected host.

| [Star chart](docs/skyport/atlas-676cd684be5e.png) | [Guild garden](docs/skyport/guild-608b449d7308.png) | [City waterfront](docs/skyport/waterfront.png) |
| --- | --- | --- |
| ![Choose City, Beach or a Skyport destination](docs/skyport/atlas-676cd684be5e.png) | ![Meet Luna under the cherry trees in the Guild garden](docs/skyport/guild-608b449d7308.png) | ![Explore the street and its six tram stops](docs/skyport/waterfront.png) |

Open the backpack to browse eight destinations, eight Atelier tools and 21 settings sections. Pin up to three items for quick access on this device. A shortcut opens the current host’s tools. Choose the guide at the bottom of the backpack to resume the tracked quest.

In the plaza, open the letter to write a dispatch. Pick a bookshelf in the Archive to edit a project, or choose a party member in the Guild garden to open their workspace. The Clock tower dial creates a schedule. At the Signal house, choose a star to open a section or reveal its destinations. Pinned settings open directly.

At the Atelier, choose a tool from the belt below the scene. The buttons above it open tasks, files, document controls and a message to the active session. The browser opens on a compass. Enter an address or pick a running service to load a page.

The hammer opens the current district’s tools. Choose **Return to the map** to resume exploration. Talk to Aya at the Signal house to start in the tools on the next launch. New installations use the night palette. Existing appearance preferences still apply.

### Pair a phone

Talk to Luna at the Signal house on the computer to start pairing. On the phone, choose a saved computer or tap **Add host** and enter the pairing link.

The phone opens the Central Control Room, the same staff and orders the desktop shows over the office, as a list with no 3D scene. What needs you comes first: allow a command, answer a question or accept an order in its row. Failed, finished, working and idle staff follow. Tap someone to read the whole request, send them a message, stop or resume their work, open the chat or move them. The button at the end of the bar sends an order to a department or a message to everyone, and **Orders** lists the company's orders. The line under the title switches between paired computers and floors.

**Home**, **Spaces** and **Bots** are the other tabs. The gear at the top right opens the settings, and also projects, automations and the session fleet. The Bots tab follows the host's configuration. No agent runs on the phone, and the computer keeps working when the phone disconnects.

### Lead a product through three rooms

1. Start with **Demo** to rehearse a product launch. Enter a goal such as “Design a one-screen calendar for shift workers” in Product. Set a hiring limit of one to three and commission the team.
2. The lead chooses roles and assignments. Each hire gets a separate child session. Workers take turns in the same workspace and pass reports to the next person. Open a conversation to answer permission prompts or give feedback. The lead reviews the reports before asking for your decision.
3. Inspect the changes, request revisions with another brief or accept the milestone for XP. Move to Engineering to build, then Launch to check the result. Accept a milestone in each room for a trophy. Acceptance records your decision without merging or publishing.
4. Select a milestone to revisit the team. New commissions on that product use its latest handoff. Choose **New product** to start a separate workspace.

Demo simulates reports and makes no product edits. For actual work, open the lead menu and select an existing Bot or hire a lead with your configured provider. Real turns can incur charges. Employees inherit the lead’s model and permission mode. New leads start in Ask mode. The practice folder is a fresh local directory, Git projects get a separate worktree, and ordinary folders are edited directly. Even a demo commission creates workspace and conversation records.

The desktop scene uses [NSGo Game](https://github.com/nsgo-dev/nsgo-game) with a perspective camera, a fixed-step game loop and original Kiln models. The application embeds the finished models and illustrations. The phone uses neither: it shows plain icons and never starts the game loop. Software rendering uses a projected navigation chart with the same movement and interactions.

Kaji pins `github.com/yldm-ai/kaji-assets/runtime` in `apps/kaji/go.mod`. A normal Go build downloads the prebuilt assets and embeds them in the binary. Running Kaji needs no asset checkout or network connection for Studio artwork.

To edit Studio assets locally, clone [kaji-assets](https://github.com/yldm-ai/kaji-assets) into `./kaji-assets` and run `go work use ./kaji-assets/runtime` at the Kaji root. Keep the change local. Run `go work edit -dropuse=./kaji-assets/runtime` to return to the published version.

Run `python3 assets/studio/rebuild.py --sources-only` to verify source inputs. Omit the flag to rebuild the pinned source revision with Blender, Kiln and a POSIX shell and compare it with that revision’s prebuilt runtime. To refresh an editable checkout, run `KAJI_ASSETS=./kaji-assets python3 assets/studio/rebuild.py --write`. The partial builder under `apps/kaji/internal/ui/studio/models/` also requires `KAJI_ASSETS` for writes. Update the module version and the source revision in `assets/studio/rebuild.py` together when adopting a new release.

## Architecture

Kaji is a native reimplementation of [Paseo](https://github.com/getpaseo/paseo) built in Go with [NSGo](https://github.com/nsgo-dev/nsgo). The project supports Linux, macOS and iOS.

The Go workspace contains runnable apps (`apps/`) and shared libraries (`packages/`).

- **`apps/kaji/`** — Native cross-platform NSGo app (`main.go`, `nsgo.yaml`, `assets/`, `locales/`, `resources/`, `internal/`):
  - Desktop and compact shells. Phones and tablets keep the control room and its tabs in both orientations. Desktop windows below 600 pt use the same layout
  - Left sidebar with multi-host switcher, workspace labels, git diff stats, status dots, context menus, and Command Center (`⌘K`)
  - Desktop task navigator with the main chat pinned above collapsible Working and Completed lists. Select a subtask to switch chats, open it in split view, or inspect a provider transcript. Hiding the sidebar restores individual chat tabs.
  - Orca-style Agent Bots home with Needs You and Working Now queues, Fleet/Kanban supervision, parallel worktree Arena comparison, and one-click lane adoption
  - Home project picker with search by name, path, repository owner or base branch. Pin projects, reorder owner groups and return to a draft on each host. Choose a local base branch for worktrees and Arena lanes, or open Terminal, Diff or Scripts on the original checkout from the desktop dispatch bar.
  - Split/tabbed workspace panes:
    - **Session Chat** (`ui/chat` + streaming Markdown/Mermaid/Math `ui.TextView`, collapsible reasoning, normalized tool cards, interactive permission prompts, a reorderable prompt queue with draft recovery, rewind, fork, `@file` mentions, slash commands)
    - **Terminal** (`ui/terminal` powered by `libghostty-vt` over binary WebSocket PTY frames)
    - **Code Editor** (`ui/editor` with reactive syntax highlighting, dirty tracking, save/revert)
    - **Diff & Review** (`ui/diff` with Working Tree / Staged / Branch / All / per-turn diff scopes, a changed-file tree beside stacked collapsible file diffs, Hide tests, mark files viewed, Unified/Split reactive toggle, stage/commit, inline review annotations sent to the active session). Each session turn pins start and end git checkpoints (untracked files included) under `refs/kaji/checkpoints/<session>/<turn>/`, so a turn's diff shows exactly what changed in the checkout during it; when several sessions run in the same worktree at once, a turn's diff also holds the other sessions' edits, and the turn is marked as a shared worktree.
    - **Git & Pull Requests** (`ui/commitgraph`, branch switcher, pull/push, PR creation & merge via `gh`)
    - **In-App Browser** (`core.WebView` workspace tabs with mobile viewport emulation, quick localhost service port links, and a live web view per tab that sessions drive through the browser tools)
    - **Scripts** (auto-discovered from `kaji.yaml`, `paseo.json`, `package.json`, `go.mod` with port allocation, `KAJI_SERVICE_<NAME>_PORT`/`_URL` peer service env, TCP/HTTP health probes, process-group shutdown and live logs)
    - **Task drawer** with GitHub Issues, Linear, and Jira work items that start an isolated worktree and preloaded session prompt
  - Right Explorer sidebar (`Files`, `Changes`, `Scripts`)
  - Full secondary screens: **Projects**, **Schedules**, **Sessions**, **Plugins**, and **Settings** (General, Appearance, Hosts + Tailscale + QR Pairing, Providers + Custom ACP, Keyboard Shortcuts)
  - Tri-lingual ICU localization (`en`, `zh-Hans`, `ja`)
- **`apps/cli/`** — Docker-style CLI & standalone daemon binary (`kaji run [--output-schema]`, `kaji ls`, `kaji send`, `kaji stop`, `kaji wait`, `kaji logs [-f]`, `kaji attach`, `kaji inspect`, `kaji import`, `kaji archive`, `kaji delete`, `kaji session ls|mode|update|reload|detach`, `kaji daemon run|status|pair|set-password`, `kaji project ls|add|import|repos|sync|github|rename|delete`, `kaji workspace ls|create|rename|archive`, `kaji terminal`, `kaji schedule create|ls|inspect|logs|pause|resume|run-once|update|delete|hooks`, `kaji heartbeat`, `kaji provider`, `kaji mcp ls|search|add|import|test|enable|disable|rm`, `kaji rule ls|add|edit|on|off|rm`, `kaji permit ls|allow|deny|rules|revoke`, `kaji plugin`); global `-o table|json|yaml`, `-q`, `--no-headers`, and `--host`/`KAJI_HOST` accepting host:port, ws:// URLs or pairing links
- **`packages/protocol/`** — Paseo-compatible WebSocket wire protocol (JSON text envelopes + binary terminal & file transfer frames) and shared diff ranking (`diffrank`)
- **`packages/sshtunnel/`** — SSH transport (`ssh -W`) and remote host bootstrap helpers
- **`packages/relay/`** — Tailscale pairing: the embedded node and end-to-end encryption (`Noise_NK_25519_ChaChaPoly_SHA256` + legacy NaCl `box` fallback + `kaji://pair` QR offer encoding), and `anytls`, a client for AnyTLS servers
- **`packages/client/`** — Cross-platform Go SDK & WebSocket driver (including `TerminalConn` adapting binary terminal frames to `io.ReadWriteCloser`)
- **`packages/daemon/`** — Pure-Go self-hosted daemon:
  - SQLite (`modernc.org/sqlite`) owned session timelines, directory sync sequences, workspace labels, schedules, and plugins
  - Multi-provider agent runtime (`claude`, `codex`, `acp`, `demo`) with permission flow, prompt queueing, rewind, and fork
  - Built-in MCP orchestration server (`/mcp/sessions`) via `github.com/modelcontextprotocol/go-sdk`, injected into every launched session with a per-session capability token: subagents, `send_session_prompt` with queue/steer/interrupt, finish/error/permission notifications back to the parent, workspaces, scripts, terminals, schedules and providers (tool groups and per-provider `kaji_tools` policies in `config.yaml`); Paseo's `browser_*` tools (tabs, ARIA snapshots with element refs, ref actions, waits, logs, screenshots) are brokered to registered browser hosts and enabled by the `browser_tools` setting; session processes also get `KAJI_SESSION_ID`, `KAJI_SESSION_CWD` and `KAJI_WORKSPACE_ID`, so `kaji run` / `kaji send` from inside a session act as that session
  - Real PTY terminal manager (`creack/pty`), Git/worktree service, workspace file explorer, script runner, and a cron/interval scheduler for new-session schedules and heartbeats that re-prompt an existing session (time zones, max runs, expiry, per-run workspaces, archive on finish), plus event triggers: signed inbound webhooks (`POST /hooks/schedules/<endpoint>`, GitHub, GitLab token or generic HMAC presets) for schedules and `webhook:` workflows, and pull request change triggers
  - Metadata generation: one-shot structured LLM calls through the configured providers draft commit messages, pull request text, and first-prompt workspace titles and worktree branch names (Automatic or Manual model list, host-wide and per-project `paseo.json` / `kaji.yaml` instructions)
  - Connected hosts and remote access: pairing over an embedded Tailscale node with end-to-end encryption, connected-devices list with disconnect, persistent links to other daemons with serverId pinning and routed sessions (`hub.route.*`, MCP `list_hosts` + `server_id` delegation), per-port tunnel exposures with workspace script tunnels, a multiplexed TCP network tunnel (`kaji forward`), and SSH hosts in the app (`ssh -W`)

## Development

Use the Go version in [go.work](go.work) and run these commands from the repository root. Building the desktop app from source requires read access to the private `github.com/nsgo-dev/nsgo-voice` module. The [desktop installers](#install-kaji) already include voice support.

Versions of builds made with `make` count from the newest release tag: `0.1.0.3-dev.11` is the eleventh commit after `v0.1.0.2`. Run `git fetch --tags` first to get new tags.

```sh
# Build bin/kaji and launch the native app with the local CLI
make dev

# Run in the browser (WebAssembly)
make dev-web

# Run Go tests with a real local CLI for managed daemon scenarios
make cli
KAJI_CLI_PATH="$PWD/bin/kaji" make test

# Run headless NSGo app and UI tests with the CLI built above
KAJI_CLI_PATH="$PWD/bin/kaji" make test-app

# Run tests in a real native macOS window
go tool nsgo test -target macos -timeout 60m apps/kaji

# Check all configured targets
make check

# Run the standalone daemon / CLI
go run ./apps/cli daemon run
go run ./apps/cli run --provider demo "Summarize this repository"
```

### Tests and releases

**A merge to `main` starts no tests and no release on GitHub.** Pull requests start no tests either; they only get a `conflict` label while they do not merge. Run the tests that cover your change before you merge, on your computer with the commands above or on GitHub:

```sh
gh workflow run ci.yml --ref <branch>      # backend, CLI, Docker image and stage companion; on main also the desktop app
gh workflow run site.yml --ref <branch>    # website; with -f deploy=true on main it is also deployed
```

New versions reach daemons in one of two ways, and somebody starts both:

- **A local build** goes to your own computers with [`kaji rollout`](#rolling-out-merges-without-ci). It builds on your computer and can upload the build to a Cloudflare R2 bucket, from which the hosts download it. No GitHub workflow runs.
- **A GitHub release** goes to everybody. Start it by hand:

  ```sh
  gh workflow run release-on-main.yml
  ```

  It tags the newest commit of `main` and starts `backend-release.yml` on the tag to build, sign, notarize and publish it. Releases are published one at a time and in order. Standalone daemons that run an official release [replace themselves](#standalone-daemons) with the new version.

A release builds the `kaji-cli` commands for macOS and Linux. The repository variable `KAJI_DESKTOP_TARGETS` lists the desktop apps to build as well, and desktop apps then offer the new version:

```sh
gh variable set KAJI_DESKTOP_TARGETS --body macos_arm64   # the macOS app
gh variable delete KAJI_DESKTOP_TARGETS                   # none
```

A desktop app that is not built keeps the installer of the release before, which is attached to the new release again, so downloads and the update check of installed apps go on working.

When a release fails, nothing is published and all daemons stay as they are. If the cause needs a fix, merge it and run `gh workflow run release-on-main.yml` again. To start a failed release of an existing tag again, use `gh run rerun <run> --failed`. To take back a bad release, revert it on `main` and release again: daemons only move to higher versions.

A change that raises `MinProtocolVersion` shuts out the apps, tools and daemons of earlier releases, so it also needs a new MAJOR.MINOR.PATCH in `apps/kaji/nsgo.yaml`; the release is refused otherwise. Standalone daemons do not install such a release by themselves. Install it on all your devices together.
