# Changelog

## 0.2.0 - 2026-12-25

Agents you manage are now called sessions.

- Cloud nodes at AWS and Google Cloud come with Claude Code, Codex, Antigravity and the tools of the project's language, signed in through EveryAPI with a token that belongs to the node alone and ends with it.
- On Linux, a connection to Kaji on the same computer no longer slows to a crawl now and then while a long chat loads.
- In the remote desktop on a phone, two fingers that slide side by side scroll what is under them, also while the picture is zoomed in.
- The remote desktop can stay sharp on a slow connection: with the new switch at the top right, the other computer sends fewer pictures instead of blurry ones.
- A schedule can now run once at a set time, such as tomorrow at 9:00, and every schedule can stop runs that take longer than a time limit; `kaji schedule create --at 09:00 --time-limit 45m` does the same on the command line.
- While you control a Mac from another device, the new switch at the top right darkens the Mac's own screens so nobody in front of it can watch; holding Esc there brings them back.
- `kaji demo` always starts with its sample work; it sometimes showed none.
- The status page of a daemon starts with the slots that are free right now, and every computer says in plain words what limits it and what to do; the control page names the resource a computer is short of.
- On macOS and Linux, the `kaji` command in `~/.local/bin` becomes the daemon's version each time the daemon is updated or starts, `kaji --version` works, and when the versions still differ one line says which command makes them the same.
- `kaji` without a command welcomes you with the Kaji logo, the state of the daemon, how busy each of your computers is, which agents are ready and the commands to start with, and never hangs; commands say in plain words when the daemon does not answer instead of waiting forever, and the settings of earlier versions are taken over by themselves.
- The control center and the event webhook report within about half a minute when a pull request in a GitHub repository of your sessions is opened, merged or closed, asks for a review or fails its checks, with the session it belongs to; `pull_request_events` in `config.yaml` sets it per repository.
- The control center reports a session that has waited 10 minutes for an answer, shows how long each one waits, tells when a pull request is merged, and no longer reports short changes of a computer's load or a digest without news.
- A computer you connect on one of your computers is now known to all of them, and removing it removes it from all of them; computers that need a password stay where you added them.
- A swarm now has a budget, $10 and 120 minutes unless you change it in Settings > Models & permissions > Limits: when it is used up its workers stop and the conversation says why, and `kaji swarm status` shows what was used.
- The pointer of a painter that was stopped leaves the shared canvas at once instead of finishing its strokes.
- The recap of a session you come back to begins with what you asked for in the first place.
- Text selected in a terminal can be quoted in your message, from the terminal's menu or with the Quote button.
- Each cloud provider has its own daily budget, 30 USD unless you change it, which `kaji cloud list` shows; Google Cloud nodes now show their price for small shared-core machines too, start in Tokyo by default and can use images of your own.
- On Linux, Kaji now also keeps a server without a desktop from going to sleep by itself when you reach it over SSH, and it no longer claims to keep the computer awake when the system refused or a desktop can still put it to sleep.
- Automatic placement goes to the least loaded computer that can take the work and says in one line why, a used-up GitHub API quota no longer keeps a computer from cloning the project, and the app shows how many more sessions fit on each computer now, whatever else keeps it busy.
- Automatic placement and swarms also use connected computers that do not have the project yet: the computer clones it first, with its own access to the repository.
- A daemon that runs as a service finds agents installed in `~/.local/bin`, `~/.opencode/bin`, Homebrew and similar folders instead of showing them as not installed.
- In the remote desktop on a phone, a button gives the window in front on your Mac the shape of the phone's screen and shows it alone, large enough to read; it gets its place back afterwards.
- Computers can carry labels and taints that decide which automatic work they get, swarm tasks can ask for CPU, memory and priority, failed swarm workers try again by themselves, `kaji swarm status` and `kaji swarm events` show what happens, and workspace cleanup can remove the worktrees of finished workers.
- Add project > GitHub signs a computer in to GitHub, lists and searches your repositories and imports one into a folder that Kaji chooses; `kaji project import`, `repos` and `github login` do the same on the command line, and `kaji project sync` brings a project to another connected computer.
- The button at the top right of a workspace offers only what delivers the work: a waiting request is answered in its card, which Command+G or Ctrl+G goes to, and a running session is stopped from the message box.
- On phones, the new Hosts tab shows the load of every computer and starts a session on the one you pick, and the bell in Control opens one page for notifications and push addresses.
- Settings > Models & permissions > Backup models lists models that go on with a turn when its own model stops, such as with a used-up quota or a refused login, and the conversation says which one took over and why.
- MCP servers can be set once for all sessions, or for those of one project, whatever their agent: Settings > MCP servers, a project's settings and `kaji mcp` add, test and switch them.
- When you open a session that was quiet for five minutes, one or two sentences say where it stands; Settings > Models switches this off, and `kaji session inspect` shows it too.
- "Always allow" for a shell command can cover just what it does, such as `go test`, instead of everything the tool runs; it now survives a restart, and the session's settings menu and `kaji permit rules` list what is allowed and take it back.
- The models you or your organization list for Claude Code's own model menu (`modelPicker`) are offered in Kaji too, after the built-in ones or instead of them.
- Kaji's own agent gives a model of Ollama a context that holds a whole turn, instead of the 4,096 tokens in which it soon forgot what it was asked.
- A session that found out something lasting about a project can offer it as a rule for later sessions; it applies only after you review and adopt it.
- Skills can be installed from a repository, in Settings > Profiles & Skills or with `kaji skill add`: you see every file first, and exactly the commit you saw is installed.
- `kaji plugin update`, `kaji workspace cleanup run`, `kaji hub status` and `kaji ssh-tunnel` end with an error when their work failed, instead of reporting success.
- Settings > General > Translate replies shows the reply that ends a turn in the language of the app without a press, when it is written in another one.
- Settings > Profiles & Skills and Settings > Access show the skills and the devices of the host you switch to, instead of those of the one before.
- A page of Settings opens at its top, also after you scrolled down another one.
- A board can be kept in step with a GitHub project, in its settings or with `kaji board project set`: planned items become cards, and a move on either side moves the other; what somebody outside the repository wrote waits for you even with auto-run on.
- Press a picture waiting in the message box to draw boxes, arrows and numbered notes on it before you send it.
- Phone message copy now matches the readable assistant reply shown on screen while keeping user prompts verbatim.
- Sidebar and inbox search now accepts multiple words, accents and agent identity fields consistently across desktop, phone and remote-host workspaces.
- A workflow run goes on after a restart however many runs came after it, delay and parallel steps finish as they should, and canceling a run also stops what its shell commands started.
- What you open and manage is now called a session instead of an agent, in the app and on the command line, where `kaji session` replaces `kaji agent`.
- A HEIC or AVIF photo you attach reaches every agent as a picture when the session runs on a Mac, or on Linux with the tools of libheif.
- This version cannot open the data of earlier versions: start with a new Kaji folder and pair your devices again.
- `kaji session move`, `kaji mirror`, `kaji creation status --follow` and `kaji file watch` end with an error when they lose the daemon, and `kaji permit` answers a request only when the ID you give names exactly one.
- Update the desktop app, the command line, remote computers and the phone together, since they cannot connect to earlier versions.
- `kaji open` on a folder that is already open goes back to its workspace instead of adding another one.
- MCP servers that ask for a sign-in can be signed in to, in Settings > MCP servers or with `kaji mcp login`; the host keeps and renews the sign-in, and sessions never see it.
- Saving a file that is a link, such as a CLAUDE.md that leads to AGENTS.md, changes the file it leads to and keeps the link.
- Pictures you attach show as thumbnails in the composer as well, and open in full.
- New work in a folder that holds several repositories can have a worktree of its own too: Kaji makes one of every repository, all on one new branch, with copies of the files beside them.
- Settings > Daemon takes a proxy that sessions, terminals and Kaji itself reach the internet through; its password stays sealed on the host.
- Finished steps of OpenCode, Gemini and other ACP agents keep their command, file and output, and a Pi turn whose model request failed says so instead of ending as if it had worked.
- Workspaces at work keep their places in the sidebar and on Home: the one that started last is on top.
- A worktree that you open again while its archived workspace is still being cleaned up stays, instead of being deleted under you.
- Turning off "Press Enter to send" in Settings takes effect: Return starts a new line in every composer of the desktop app, and Command+Return or Ctrl+Return sends.
- A turn that an ACP agent ended early, because it refused the request or reached a limit, says so instead of looking finished, and Muse Code starts with the command and environment you set for it.
- Command+Return and Ctrl+Return deny an open permission request with the text as the reason, like Return, instead of sending the text as a message.
- A pull request's checks include the statuses of services such as Vercel or CircleCI, and a worktree with new files counts as changed even when your Git settings hide them.
- After the daemon updates itself, the installed `kaji` command runs as the same version, and `kaji daemon status` shows one version instead of two.
- Every daemon serves a web page at `/status` that shows the live state of itself and all computers it is connected to.
- The `/status` page charts the last half hour of each computer, says with numbers why one gets no automatic tasks, and can be filtered, sorted and searched in light and dark, on a phone too.
- A computer with a CPU or memory limit of 10% or less takes automatic tasks again after it once reached that limit.
- Codex sessions with sub-agents no longer end their turn early or mix the sub-agents' text into the reply, and imported Codex sessions show their messages and commands and can be continued.
- Editing a queued message puts it ahead of what you have already typed.
- Settings > Models & permissions > Titles follow the conversation gives a session that moved on to other work a new title; one you gave yourself stays.
- A message to a bot or a group, a reply to a work item and a reply written on Home come back into their field when they cannot be sent.
- A reply in another language can be translated into the language of the app: Translate stands with its other actions, code and file paths stay as they are, and the original is one press away.
- Settings > Hosts says whether each computer gets the next automatic task or what holds it back, and drains, updates or rolls back the daemons behind its load balancer.
- A turn you stop says after how long it was stopped, and one cut off because Kaji quit unexpectedly says so instead of seeming to run on.
- Stopping a turn or closing a session also ends the commands its agent started, instead of leaving them running on the computer.
- While an agent works, the composer says that Return queues your message and which key steers the turn instead, and the thinking level shows beside the model.
- Opening a workspace from the sidebar shows the model its agent runs in the composer, not the one used last.
- A conversation with very long turns opens instead of losing the connection again and again, and a jump to an earlier message reaches it however far back it is.
- A message sent into a running turn that was not read there no longer stays in the chat twice when the app was away meanwhile.
- A command's long output keeps its end, where the failures are, and the output of a running command shows its last line.
- A program in a terminal gets one answer when it asks about the cursor or what the terminal can do, also with two apps on that terminal or none.
- The file list, and a conversation on a phone, open the changes of the workspace even when only pictures or other files without lines changed.
- When a new workspace is ready while you already fill in the next one, your text stays, and a notice opens the finished one.
- Claude Code and Codex can use several accounts side by side: add one under the agent in Settings > Providers, and it signs in and keeps its settings and conversations on its own.
- On Windows, an agent you just installed is found without restarting Kaji.
- A new window opens on the computer you are looking at also when that needs a token or SSH.
- An open file that could not be read when you came back to a workspace keeps its tab and is read again later.
- Files you attach to a question of another computer are sent with the answer.
- A permission you answered on another computer no longer shows up again right after.
- The open workspace keeps its state in the sidebar, selected workspaces carry a check, and a project is titled as you named it.
- A step that worked says nothing more, a failed one stands out with its reason, and folded steps say how many failed.
- A long turn that fills the context or loses its model goes on by itself like a short one, and a large picture of an earlier message can be marked up again.
- Adding an SSH host keeps the dialog open until the host is connected, says why it is not, and installs Kaji there when it is missing.
- When checks fail on a pull request that a session opened, or that you opened from its workspace, the session hears of them once per run and stops after three failed runs in a row; Settings > General switches this off.
- On a Mac you reach over SSH, agents find the login they keep in the keychain, as long as somebody is logged in at that Mac.
- Workspace cleanup recognises work that was squash or rebase merged, and removes its worktree and branch instead of keeping them for review.
- The Auto permission mode has shell commands reviewed that could write outside the workspace through an option or after a `cd` that may not have run.
- An issue in the PR tab's list goes on the project's board with one press, as a card that links back to it; `kaji board add --issue` does the same, and an issue that is on the board already is not added twice.
- The computer no longer turns off its screen and locks itself while you only watch it over remote desktop.
- A worktree that holds another repository with changes or commits that are nowhere else is no longer removed without asking, also when that repository lies in an ignored folder.
- The "Orbit arcade" model can be built with newer versions of Kiln too.
- In a workspace on a plain folder you choose which of its git repositories Changes, Git and the header work with, and each action stays in the repository it was started in.
- The new Deploy tab deploys a workspace to Kubernetes, Fly.io, Railway or your own Docker server, and shows every change before it is made.
- Deploys also work with Argo CD, can take over an app that something else created, run a command such as a database migration before a new version starts, and set the start command and the name of the app for each target; two deploys to one Docker server at the same time no longer make one of the apps unreachable.
- Settings > Providers says which agents have a newer version, also those installed with npm, Homebrew, uv or pipx, and updates them all with one press; `kaji provider update --all` does the same.
- The Deploy tab picks up a deploy that is still running after you quit and reopen the app, or that was started elsewhere: it shows the progress from the beginning and can stop it.
- Sessions that start at the same moment no longer fail because git was still adding the worktree of another one.
- Token counts now cover every request of a turn and list cached input on its own, so the token budgets of goals and child sessions count what the agent really used; budgets of Codex sessions run out sooner than before.
- A shortcut you choose in Settings > Shortcuts opens a small panel over any app to start a task, without leaving what you are doing.
- A file reference in a reply opens at the line, column or range it names, and a right click on it opens the file in another editor, shows it in the files or copies it.
- A daemon with many or large workspaces on a Mac no longer runs out of files and stops answering.
- Rewinding a conversation removes exactly the turns after the chosen message, also those Kaji started by itself, and forgets a usage limit that a removed turn ran into.
- "Improve prompt" in the menu next to Send words your draft more clearly before you send it: commands, code and file names stay as they are, and Undo brings your own words back.
- Agents are also found after a start from the Dock when your shell's profile leaves a program running in the background.
- "Allow once" and "Always allow" no longer make agents such as Gemini CLI, Qwen Code and goose save a permission for the whole project or for good.
- The Usage window has a History tab with the tokens and spend of past turns by day, model and project, deleted sessions included; `kaji usage history` shows the same, and total tokens now count every turn from this version on.
- A session you come back to marks where the messages begin that arrived while you were away.
- On phones, the message field of a conversation shows again while you are not writing in it.
- A workspace on a plain folder with several git repositories below it lists them with their branches and changes instead of saying that it is not a git repository, and `kaji checkout repositories` does the same.
- `kaji cloud` creates machines at AWS, Google Cloud, Azure, Alibaba Cloud, Tencent Cloud or Volcengine once you accept the price, lets placement put work on them, and destroys them when they are idle.
- When a session works in another worktree than its own, its conversation says so and opens that worktree as a workspace.
- `kaji rollout` builds every merge to Kaji's main branch on your computer and brings it to all your computers, directly or through a Cloudflare R2 bucket or a GitHub release, one after the other, going back where it does not work.
- The daemon copies its database once a day while it changes, and `kaji daemon backup` lists, makes and restores copies.
- Stopping a turn that is only just starting stops it for good, queued messages keep their order around compactions and restarts, and a turn paused by a usage limit goes on soon after the computer wakes up.
- `kaji session export` prints a whole conversation as Markdown or JSON.
- A session whose model service is overloaded or whose connection drops waits a moment and goes on by itself instead of stopping with an error.
- A session whose agent has deleted or lost its copy of the conversation goes on in a new one that starts with the chat history, instead of failing or forgetting everything.
- A Claude Code turn whose login, model or credit is refused now ends as failed, with the reason, instead of looking finished.
- A merged pull request no longer archives its workspace while a session or a terminal still works there, or when you pinned it; the daily cleanup takes it later.
- A name, label or archive that you change while Kaji sets a base branch, adopts an arena winner or restores a worktree is kept.
- Pages and ports opened through a connected computer keep loading after many downloads or uploads were cut off, instead of stopping until you reconnect.
- A picture you attach reaches Kaji Agent, Gemini CLI, Pi and other agents as a picture instead of a file name, and a photo taken upright reaches every agent upright.
- Select text in an open file or a rendered Markdown document and press Quote to add it to your message, with the path and lines it came from.
- A swarm now has at most 32 tasks and 8 workers at once unless you raise it in Settings > Models & permissions > Limits, and painters' pointers leave the shared canvas when they stop work.
- Point at a message you sent to see when you sent it, copy it, send it again, or change it and send the new version in its place.
- CSV and TSV files open as a table, with their text one press away under Source.
- Shortcuts take you to your previous or next message in a conversation and reopen the browser tab you closed last.
- The list of subagents names the model that really answers for each of Claude's subagents, next to its type.
- The browser console shows what the page logs and its errors, counts the errors on its button, and adds them to your message.
- Pages and HTML previews that set no background of their own are readable in the dark theme, as they stand on white like in any browser.
- A file that could not be uploaded stays with your message, where you can try again or remove it, and the message no longer leaves without it.
- On phones, a conversation also shows where it stands after a break, a rule it proposes for the project and in your language when it tries again, and "Always allow" can cover one command instead of the whole tool.
- New worktrees can go to a folder you choose, also on another disk, instead of beside their repository: Settings > Worktrees & cleanup, or `kaji daemon config set worktrees.root`.
- Sending from a phone includes the word the keyboard is still composing, and quick replies speak the app's language and ask before they replace a draft.
- A turn that makes the same call 20 times in a row with the same result is stopped instead of running on; `turn_repeat_calls` in the daemon's settings changes the number, and 0 turns it off.
- "Send later" in the Send menu keeps a message and sends it to the session at the time you choose, even with the app closed; `kaji session later` does the same on the command line.
- A button beside Send opens the message box to most of the window for a long message, where Return starts a new line; Escape makes it small again.
- Settings > General can start Kaji when you log in to your computer.
- Appearance has a code font for files, diffs, code in replies and terminals, and a wide or full width for conversations; the file editor now also follows the code size.
- A `localhost` link in a reply, a document or a terminal of another computer opens the page of that computer in Kaji's browser, the menu of a web link offers both browsers, and in Kaji's browser links for a new window get a tab and downloads go to your downloads folder.
- The browser can keep several accounts of one site apart: its new profile button gives a tab sign-ins of its own, signs out of all sites in one profile, or deletes a profile with its cookies.
- On a Mac, a key that works in any app can put a picture of the window in front into your message; record it under Settings › Shortcuts, at "Attach a picture of the front window". Nothing is sent until you send it.
- Files and folders dropped on the file list are copied into the folder under the pointer, also on another computer; nothing there is replaced, and what did not arrive can be tried again.
- Models you mark with the star in the model browser stand above all others there, in the model menu of the message box and on Home, and choosing one switches to its agent too.
- The find bar of an open file marks the matches and goes from one to the next with Return and Shift+Return, Replace changes the one you are at, and undo takes it back.
- An open file comes back at the lines where you left it, and undo no longer takes back in one file what you typed in another.
- While a session works, its current step is named once, in the title of its steps, and that title no longer spins while the session waits for your answer.
- Files shows PDFs, plays videos and sounds, and lists what a zip archive holds, also for large files on another computer.
- A Markdown file with several headings shows its outline beside the text, or from its menu on a phone, and links to a heading of the same file go there.
- "Files of this session" in a session's menu, and `kaji session files`, list what the session wrote or edited, also in a folder without git; press a file to open it.
- Closing a terminal that still runs something asks first and names the program.
- Above the files of a change, a line says how many of its lines are code, tests, generated files and documents.
- The notification of a finished session takes your next message, and that of a question its options or an answer in your own words, without opening Kaji.
- On Linux text after a tab stands in its column and words that are too long for their box break, and holding Escape closes only the dialog on top.
- The Cloudflare console opens from More, the command center or Settings > Integrations with an API token, which stays in the keychain of this device; leaving it asks first when something there is not saved.
- Rest the pointer on a workspace in the sidebar to see its whole title, its state, model and branch, and the last reply.
- While a session uses the browser, its conversation stays on screen and a small view in the corner shows the page; press it to open the browser there.
- Drag a file or folder from the file list, an editor tab or a reply to the desktop, a mail or another app, or onto the message box to attach it, when its workspace is on this computer.
- Settings > MCP servers and a project's settings find servers in the official MCP registry: a result shows who published it and the whole command or address, and fills in the form, where keys go to the secrets; `kaji mcp search` lists them.
- Automatic placement no longer takes idle computers for busy after a burst of work, and a task waits up to five minutes for a computer whose CPU is busy instead of failing after 30 seconds.
- Start typing without clicking a field first: the text goes into the message box, or into the new task on Home.
- The message field and its buttons in a chat, on Home and in the quick task panel now follow the app's language as soon as it is changed.
- The lists of code and terminal fonts no longer offer fonts without letters, such as emoji fonts.
- Terminals show the pictures of programs that print them as Sixel or for iTerm2, such as `chafa`, `img2sixel` and `imgcat`.
- On Android a web page that gives one file after another has to ask first, as on other devices.
- The sidebar lists every other computer with its workspaces under its name, which folds them, and the + beside it starts a workspace there.
- The large message box keeps Send and its other buttons in view when the window is small.

### Connected computers

- A message that waits for a computer goes out as soon as that computer is back, whichever one the phone shows, and its conversation says that it waits.
- Switching to a computer that does not answer no longer shows the last one's conversations as its own, and a message written there no longer gets lost.
- A phone reaches your other computers also while the one it shows is away, instead of calling them all offline.
- A computer that goes to sleep or drops off the network shows as offline within a minute, and since when it stopped answering, not since it connected.
- A conversation that is up to date after a reconnect no longer says that its history could not be refreshed.
- A notification that starts the app, or that belongs to another of your computers, opens its conversation once that computer answers.
- The browser opens the web servers that run on a paired computer, on a phone too, if the device was paired with owner access.
- A port opened from Scripts or a workspace's list of ports loads in the browser tab that is already there.
- A cloud computer whose order took minutes to go through is found and used, or destroyed if it failed, instead of being left running.
- When remote desktop ends while you drag or hold a key, the computer lets go of the button and the key.
- Starting a Tailscale tunnel before Funnel is allowed says so and names the page that allows it, instead of showing that page as the public address.

### Messages

- A photo or a file shows in the composer while it uploads, the message waits for it, and one that cannot be uploaded says so.
- A new session or a fork that takes a while to start no longer replaces the conversation you have opened meanwhile.
- Two windows no longer bring back or remove each other's unsent messages, and sessions you read in one stay read in the other.
- "Send to a new session" on a phone starts a new session with the message, set up like the one on screen, instead of giving it to that one.
- A message sent into a running turn reaches the session once when the connection drops before the answer comes back.
- A stop that does not reach the computer says so, and the phone's stop button is off while the computer is away.
- A reason you wrote for a denial comes back into the message box when the denial does not reach the computer.
- What you type into a question form now also reaches Codex, Muse and OMP.

### Phone

- Each open question of a form has its own field, and a question with options also takes an answer in your own words.
- A new conversation can be sent while the keyboard is up on a phone held sideways, where a key now puts the keyboard away.
- The files a message names keep their names in its actions, however long their folder is.
- Back closes the find bar of a file or a terminal first, and the next file opens without it.
- The menu of a workspace no longer offers window and tab commands.
- Screen readers say the folder and state of files, subagents, scripts and folder suggestions, and TalkBack says which workspaces are picked while several are being edited.
- The settings and their search offer only what a phone has, without the chat display, the chat outline and "Press Enter to send".
- The settings search finds the voice endpoints and the daemon's details by their names in Japanese and Chinese.
- A session profile you add, change or delete works in new sessions at once, not only after the daemon starts again.
- One daemon can be the control center of your computers: it reports sessions that finish, fail or need an answer to a webhook, sends a regular digest, and `kaji control` gives each task to one session only.
- The control center and the `/status` page open on a phone over the LAN or Tailscale: set `control_center.listen`, then scan the QR code of `kaji control link`, which signs the phone in to read and nothing more.
- Icon buttons ease into their hover and pressed colors like the other buttons again.
- Remote desktop also shows and operates the Android phones, tablets and emulators attached to the computer, and so can sessions that may use it.
- On a Mac with Xcode, remote desktop and the sessions that may use it also show and operate the iOS simulators that run.
- Settings show the values of the selected host and keep edits for one host from being saved on another; until a host has answered they show a dash and say why.
- A session that started others is told when Kaji quitting unexpectedly cut one of them off, no longer takes a turn for a permission request you already answered, and once it is archived the others ask you themselves.
- Sessions that end while the one that started them is busy are reported to it in one message, which costs one turn instead of one for each.
- A session that gives another round of work to a session it started is told when that round is done, too.
- A terminal that prints faster than the connection can carry no longer cuts off the computer: it catches up with its current screen, while chat and Git go on.
- After the computer wakes up, changes its network, or the app comes back on a phone, dead connections are noticed and dialed again within seconds.
- On a slow connection, the lists of a computer are read again until they arrive, and messages that wait for it are sent then.
- Files open in a workspace are up to date when you return to it, and one with unsaved edits says that it changed on disk.
- The sidebar, the file list and a conversation keep only the glow and small stars of the chart behind their text, and the row the keyboard is on no longer has a cut-off ring around the whole list.
- The switches of an open workspace's panels no longer look like the button to press: an open one is teal with a gold rim, like the open tool in the row below.
- The usage page and the breakdown of the context window write token counts and costs short, such as 12.4k and $0.02, and the Chinese interface uses one word for each thing.
- Settings asks before it removes a computer or revokes access, and says so when a removal fails.
- Kaji gives back the memory that opening the 3D office takes, about 4 GB on a Mac, as soon as the office is on the screen.
- Kaji loads the 3D office only when its window can be seen, so it stays small when it starts behind a locked screen.
- The panel under the commit graph is always about the commit you picked: it no longer shows the files of the one before, and offers to try again when a commit cannot be read.
- A review comment you have not saved yet is still there when you come back from the chat or another workspace.
- A folder in the file list that cannot be read stays open and offers to try again, instead of closing without a word.
- The 3D office needs about 0.7 GB less graphics memory, and its models are 11 MB smaller.
- `kaji rollout --target github` publishes builds of Kaji's repository as numbered releases, such as v0.2.0.171, and marks them as the latest once they work on your computers, instead of adding development prereleases.
- `kaji rollout` brings a release to your computers directly from the one that built it, and uploads it to GitHub only after it worked on them, in the background, so that a slow upload delays no later version.
- `kaji rollout` runs the tests of the backend and the CLI before it publishes a release, and publishes nothing when one fails.
- `kaji rollout --target release` publishes the local build as the next official release once it works on your computers, and a rollout finds Kaji on a host wherever it is installed, not only in `~/.kaji/bin`.
- A locked Mac that you control from Kaji now asks for its password in the language of the app, with the user name filled in.
- When a locked Mac cannot be unlocked from Kaji because its Screen Sharing is off, the remote desktop says so and names the setting to turn on.
- Moving a session to another computer goes on when the connection between the two drops for a moment during the import, instead of ending as failed although the session arrived.
- When an app closes or loses its connection, a dictation it was just starting ends too, and sessions are no longer offered the browser of an app that is gone.
- A bot can no longer give a bot it creates more permissions than it has itself.
- Updating a plugin works for annotated Git tags, leaves a switched-off plugin off without starting it, and no longer waits for programs its build left running.
- A plugin whose server ended is shown as failed even while a program it started still runs.
- One damaged record no longer hides all your schedules, boards or plugins: the others are listed, and the daemon log names the damaged one.
- Deleting a workflow also removes its run history, and a run that was still queued ends as canceled.
- Bots in a group answer every message, also when several arrive while a bot is still writing or the daemon restarts meanwhile, and no longer post an earlier reply again.
- The studio reads the whole report of an employee who worked for a long time, instead of stopping the assignment because no report came back.
- A bot in Slack answers a message once, and people who may not ask it no longer make Slack stop its events.
- Notes that several bots write to a memory at the same moment are all kept, and importing a bot keeps notes of the same name and notes with names in any script.
- The version of an agent is no longer replaced by a warning that its program prints, and its updates are found again.
- Settings > Appearance > Interface size takes effect, on phones and tablets too: 13 to 16 points scale the text of every window at once, on top of the text size of your system, while the file editor, terminals and a computer's diffs keep the Code size.

## 0.1.1 - 2026-12-25

What changed since the first release.

- Running turns go on through a restart or an upgrade of the daemon.
- Kaji has an agent of its own that needs no other program, only a model service.
- The models of a service you just saved for that agent stay listed.
- The phone app is rebuilt around conversations.
- On phones, a short vertical swipe in an empty composer recalls the previous or next sent message.
- Remote desktops are shown as video, on iPhone and iPad too.
- An optional desktop pet shows what your agents are doing.

### Agents

- Kaji's own agent works with any service that speaks the OpenAI or Anthropic API, such as a gateway or a local server.
- Claude Code's replies appear while they are written.
- An agent profile takes effect in full: its instructions, model, mode and tools reach every new agent started with it, from the app, the command line or another agent.
- A subagent runs on its caller's provider, model and thinking level unless told otherwise, and gets the same task rules.
- A message sent into a running turn that the agent did not read goes out with its next turn.
- A session that cannot decide can ask an advisor, a stronger model that reads its conversation and the code, or several at once to compare what Claude, GPT and Gemini say; the "Advisor", "GPT Advisor" and "Gemini Advisor" profiles set their models.
- The composer can choose one model for all subagents, and "Task instructions" shows what a subagent was told.
- The sidebar and the conversation show how long an agent's turn has run.
- The workspace list, the phone and `kaji ls` show live whether a session is writing code, running tests, compiling, waiting or idle, and `kaji ls --watch` keeps the list up to date.
- Workspaces in the sidebar no longer change places each time a session turns to something else.
- A turn names its agent once, news from other agents is one plain line, and pictures you sent show as thumbnails.
- A turn that ends while you read back stays unfolded until you are at the end again.
- A session that archives a workspace stops what runs in it and leaves a worktree with unsaved work to you, and the scripts it starts get the same port and variables as yours.
- The steps an agent works on stay open until its turn ends.
- `/swarm` splits a task among parallel workers, each in its own worktree on the least loaded of your computers, and brings their results back into the conversation. The number of workers follows the work and how busy the computers are.
- A swarm can paint a picture together: open Canvas in its workspace to watch every worker's pointer draw, live.
- Agents that work on the same thing can take turns with locks, and several finished agents are reported in one message.
- A picture or a file can be sent without a message.
- Files you send to a session stay out of Git, so they are not committed with its changes and do not keep a worktree from being archived.
- Files with very long names can be sent to a session.
- An agent is no longer woken for what it already knows, and a worker still running after a restart is no longer lost.
- A session whose subagents still run in the background keeps the computer awake, holds back an update that waits for idle, and counts when you quit.
- An agent that waits for other agents or for a lock no longer counts as finished, so its notification comes when there is something to look at.
- Codex keeps its own instructions beside Kaji's.
- A conversation that is still loading no longer looks empty.
- When Claude Code refuses full access because Kaji runs as root, the error says how to go on.
- An agent program that quits early fails its turn with the reason it gave, `kaji ls` shows why a session failed, and a compaction that hangs is stopped like any other stuck turn.
- Claude models are offered as Opus, Fable, Sonnet and Haiku, and your installed Claude Code picks the version, so the list no longer goes out of date.
- Claude Code, Codex and Antigravity can run through EveryAPI: with its command line tool installed and signed in, pick them like any other agent.

### Files, review and Git

- The file list shows the right Git marks, for renames and new folders too, and joins folders that hold only one folder.
- Renaming a file no longer replaces another file of that name.
- The review shows every changed file, or says why it does not and offers to load it.
- The file list follows every file that comes and goes, in folders without Git and for ignored files too.
- Going to another workspace clears the changes and the branch of the one you left at once, and changes that could not be read say why instead of counting as none.
- The review compares the two versions of a changed image, and the Markdown preview shows pictures and opens links.
- New worktrees start from the latest state of the base branch on origin.
- A worktree of a large repository has the time it needs, and one that cannot be created says why.
- The commit graph goes back to the first commit and can show all branches.
- A commit lists its files as a tree, with the changes and the whole text of each.
- The desktop has a Repository view with staging by line, blame, conflicts, interactive rebase and bisect.
- Merging into the base branch refuses while that branch's folder has uncommitted changes or an unfinished operation, and a merge that fails is undone in full.
- Creating a branch or stashing during an unfinished merge is refused instead of dropping the merge.
- Discarding a file whose name has brackets, such as `[id].tsx`, no longer touches other files.
- An arena keeps its other entries when the chosen one has nothing to merge, and starts only in a Git repository.
- Pull says how many commits it brings, checked when the Git pane opens.
- Cloning a private GitHub repository uses the account of `gh`, a clone that fails says why and leaves nothing behind, and a cloned or new project is ready for its first task.
- Kaji says that `gh` is missing or signed out before a pull request fails.
- The changes shown beside each workspace are current, and an archive that asked first can be undone as well.
- A file on another computer can be saved to this one.
- Excel, Word and PowerPoint files (.xlsx, .docx and .pptx) open in the editor, where you can change their cells and text and save them.
- A workspace whose worktree could not be removed says why and tries again when you ask, and the worktree's uncommitted changes are never deleted unasked.
- A force push is refused when it would remove commits you never took in, and removing a worktree asks first when its commits are on no branch.
- Variables written to `.env` live there alone, so later edits of the file count. Changing one leaves the other lines as they are, and a `.env` that cannot be read is not touched.
- In a design preview, links to a section of the page work instead of loading Kaji in its place, and a long file name no longer covers the toolbar.
- A design appears as soon as the session writes it and follows later edits, pages up to 16 MB can be previewed, and a turn that ends without its file says so and can be tried again.
- Design files are named after what they show, and the open one can be saved to your device from the file menu.
- The design pane can make a logo: it shows every concept at small sizes, in a Dock, a taskbar and on phones, and exports the icon files for macOS, iOS, Android, Windows and the web.

### Hosts

- Kaji installs itself over SSH on computers of another platform, and updates them when it connects.
- The app reaches a computer at home through your own AnyTLS server, without a VPN or another app.
- An older Kaji no longer replaces a newer daemon.
- An SSH host you connect to for the first time is no longer reported as having changed its key.
- A daemon that runs without the desktop app, on a Mac or Linux computer, installs new releases by itself while sessions, terminals and scripts go on.
- When such a daemon crashes, it is started again by itself, and sessions and terminals go on.
- The full output of a running script stays readable after the daemon updated itself.
- Settings shows the daemons of a computer with what each still runs, and updates, drains or rolls them back; `kaji cluster` does the same in a terminal.
- A session's ⋯ menu shows the worker process that runs it, with its version, what it does and its daemon; `kaji inspect` shows the same.
- The host menu marks each computer that waits for you, and Settings names the computer a switch changes.
- The desktop says why a computer does not answer and offers to try again.
- Linux runs the daemon and the command line; the desktop app is for macOS and Windows.
- Files sent to a remote computer show their progress, where they arrived, or why they failed.
- Asking for screen recording or accessibility opens the right list in System Settings, and Kaji notices when you allow it.
- `--home` reaches only the daemon of that Kaji home, and says so when none is running.
- `kaji demo` starts a host with sample work, for a look around from a phone or this computer.
- A phone says why a computer does not answer.
- Settings > Hosts shows every computer live: its state, CPU, memory and load, and the sessions and workers it runs.

### Command line

- `kaji checkout`, `kaji pr` and `kaji review` do what the Git pane does: stage, discard, commit, stash, pull, push, and open, answer and review pull requests.
- `kaji session` rewinds and forks a conversation, manages its queued messages and subagents, marks finished sessions as read, and marks the latest one of a workspace as unread; `kaji profile` creates and edits session profiles.
- `kaji file`, `kaji script` and `kaji machine` read and change a workspace's files, follow its scripts and show a computer's load and ports.
- `--on <host>` lets `kaji run`, `send`, `permit`, `question`, `checkout`, `pr`, `board`, `provider` and most other commands act on a connected computer, also one with a password, and `kaji host waiting` prints the command that answers each session.
- `kaji workspace` pins, colors and labels workspaces and sets their environment; `kaji board` edits whole boards, and `kaji arena` starts and settles an arena.
- `kaji run`, `kaji send` and board cards take pictures and other files with `--image` and `--file`, with or without text, and every session can now open them.
- `kaji workspace create --issue` starts a session on a GitHub, Linear or Jira issue in a worktree of its own.
- `kaji usage` shows every limit with the time it resets, and why and when a reading failed.
- `kaji bot group set` changes a group's members, lead and rules, and `kaji bot set` changes how often a bot looks around and tidies its memory.
- `kaji script logs --follow` keeps printing a script's output until it ends, and `kaji workspace setup-status` shows the output of a setup command that failed.
- `kaji workspace recovery` and `kaji workspace ls --all` say why an archived workspace's worktree is still there and how to try again.
- Restoring a workspace whose worktree was only partly deleted brings the missing files back and keeps the ones still there.
- `kaji daemon` and `kaji onboard` heed `$KAJI_HOST`, and what only works on this computer, such as `start`, `swap`, `config` and `set-password`, refuses to run for another one.
- `kaji daemon set-password` takes effect in the running daemon at once, the password is no longer lost when another setting is saved, and it can be read from a prompt.
- `kaji host` and `kaji hub status` no longer print the stored passwords, `kaji host add` completes an address such as `192.168.1.20:6767` and refuses what is none, and an unreachable host says why.
- `kaji workspace env`, `kaji secret` and `kaji plugin settings` no longer repeat a value in an error message.
- `kaji workspace env set` and `unset` running at the same time keep each other's variables.
- `kaji secret` refuses an empty `--project` or `--workspace` instead of acting on the whole daemon.
- `kaji hub sync` compares files by content, never deletes what it leaves out or writes through a link, copies large folders to another host in parts, and changes nothing when its source is missing or cannot be read, or the target cannot be written.
- `kaji wait`, `kaji run` and `kaji send` no longer return while a session waits for its subagents or a lock.
- `kaji run`, `kaji send`, `kaji wait` and `kaji session side-chat` exit with an error when the turn failed, was stopped or ran out of time. `kaji send` also ends with an error, not with the answer to another message, when its message was withdrawn from the queue.
- A worktree asked for outside a Git repository, and a workspace or a session for a folder that does not exist, are refused instead of working in the wrong place.
- `kaji run`, `kaji workspace create`, `kaji worktree create`, `kaji pr checkout` and `kaji arena` wait as long as a large repository needs for its worktree, and `kaji pr checkout --prompt` checks its agent before it creates anything.
- `kaji run` and `kaji workspace create` say so when a branch is in use elsewhere and the workspace gets a new one.
- `kaji run`, `kaji workspace create` and `kaji worktree create` refuse options that do not fit together, and a pull request number that is none, instead of ignoring them.
- A fork's pull request checked out with `--pr-number` or by a workflow gets no local files and runs no setup or scripts until you trust it, and a branch you already have is never overwritten.
- Five options that hid a global one have new names: `session move --to` and `session copy --to`, `mirror --from`, `hub sync --peer` and `tunnel expose --local-host`.
- `kaji session update` moves a session to another provider or model, and `--option key=value` on `kaji run`, `kaji session update` and `kaji profile` sets the options that `kaji provider models --options` lists.
- `kaji session goal show` and `kaji session inspect` show a session's goal, and `inspect` also its usage limit and background work.
- `kaji run`, `kaji schedule`, `kaji board` and `kaji arena` accept a model the provider runs without listing it, and refuse one it does not have before anything is created.
- `kaji bot`, `kaji board` and `kaji studio` refuse a provider or model that does not exist, and a bot that moves to another provider no longer keeps the old model.
- A relative path given to a `kaji` command means the folder in the current directory, also when that does not exist, and is refused for a daemon on another computer.
- The daemon can post to a webhook when a session starts, finishes, fails, needs an answer or turns idle and when the computer runs short of CPU, memory or disk; set it with `kaji daemon config set event_webhook.url`.

### Everything else

- The iPhone Lock Screen, an Android notification and a Home Screen widget show the agents that run, and can let you allow or deny a short command.
- A request that auto mode flagged can be allowed only in Kaji itself, not from a notification.
- Staging, stashing and switching branches in a large repository get the time they need, and closing Kaji or losing the connection meanwhile no longer leaves the repository locked or half changed.
- A workflow step whose session you stop fails, so the workflow no longer goes on with half an answer.
- Usage limits stay on show when a reading fails, with the reason and the time of the last one.
- Dictation keeps what you type meanwhile, and stops when you send or open another conversation.
- The terminal splits into nested panes.
- The terminal has its own font, colors and cursor under Settings > Appearance, and can take them from Ghostty, Kitty or Alacritty.
- A setting opened from the command palette stands out for a moment, a switch that is on no longer looks like a chosen row, and checkboxes are square.
- The workspace header runs the project and opens its page, and the workspace list marks each workspace with a running script.
- A broken `kaji.yaml` is reported with the line or the script at fault, and its `servicePort` and `healthUrl` take effect.
- A damaged record no longer keeps Kaji from starting, a damaged pairing key is reported instead of replaced, and an update keeps a copy of the database.
- Searching, copying or watching a folder that holds Kaji's own data no longer makes Kaji lose what it saves afterwards.
- Kaji Studio can be run from the command line and shows which computer it is connected to.
- Buttons and status words are easier to read, in light and in every dark variant.
- Crash reports can be sent to the developers. This is off until you turn it on.
- A dialog that opens right after you add an item no longer stays invisible while it blocks the window.

## 0.1.0 - 2026-12-02

The first release of Kaji, a native Go and NSGo port of Paseo for running and supervising coding agents on your own machines.

- Agents for Claude Code, Codex, OpenCode, ACP providers, plugins and a built-in demo, with permission prompts, queued prompts, rewind and fork.
- Workspaces with chat, terminal, editor, diff review, git and pull requests, an in-app browser and scripts, side by side in split panes.
- Fleet and Kanban supervision, the parallel worktree Arena, Agent Bots, and task integrations for GitHub Issues, Linear and Jira.
- Local and remote hosts over Tailscale, SSH or the local network, pairing by QR code, and the `kaji` command line.

### Workspace shell

- Sidebar grouping by project or status with collapsible sections, multi-select with bulk archive, rename and archive-project actions, and a warning before archiving a worktree with unpushed commits.
- Each workspace keeps its own panes, editor tabs, unsaved edits and composer draft, restored after a restart.
- Command center file search, agent model, mode and thinking controls, archived workspace search and tab commands.
- An add-project flow with host-side folder search, GitHub repository search for cloning, new folders, and suggestions from your agent history.
- First-run onboarding, rebindable keyboard shortcuts, dark theme variants, new windows and remembered window bounds.
