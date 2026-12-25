---
version: alpha
name: Kaji phone client
description: "A message app whose contacts work for you. Warm near-black or cream ground, surfaces lifted by colour instead of shadow, an ink for the action that moves work forward, and orange for one thing only: this waits for you. People are round portraits, agents are square tiles."
---

# Kaji phone client

The design system of the compact layout (a window narrower than 600pt). Its parts are in `apps/kaji/internal/ui/phone` and its colours in `apps/kaji/internal/ui/theme/phone.go`; a page uses them and never its own sizes, colours or type styles. The desktop layout and its scene keep the theme they have.

The language follows a customer-messaging inbox: warm ground, charcoal ink, one orange. No logo, name, copy or typeface of another product is used; text is in the system font.

All numbers are pt, for a 390x844 screen with a 47 status bar and a 34 home indicator.

## Rules

1. There is one list, one conversation per contact, and one place at the bottom to talk. A decision is a message in its conversation, and also stands on top of the list until it is answered.
2. What is yours is ink: your bubbles, your decisions, compose. What waits for you is orange. Running is green, failed is rose with an x, an unread result is blue. No colour is decoration.
3. Shape tells a person (circle) from an agent (rounded square), the tile's colour tells the project and its mark the provider.
4. Status is a dot on the avatar and the words of the second line. No status pills, tinted rows, illustrations, scenes, gradients or ornaments; the one fade is the list's end under the tab bar.
5. A tap never lands on a card that has just come up, a command that is not wholly visible can never be allowed, and the list never re-sorts under a finger.
6. No text explains the interface. A label, an error, a limit and a confirmation stay; a sentence that repeats what the layout says goes.
7. Drafts, scroll, the filter and held answers survive a tab change, an opened conversation and a lost connection. Nothing spins forever.
8. Everything holds at 320 wide in Japanese, English and Chinese.

## Colour

The app follows its Appearance setting. Read colours through `phone.ColorsOf(cx)`.

| Token | Dark | Light | Accessor | Used for |
|---|---|---|---|---|
| ground | #161412 | #F4F0EA | Background | page, headers |
| surface1 | #221F1C | #FFFFFF | Surface | card, deck, attachment, field, sheet |
| surface2 | #2E2A26 | #EAE4DB | Surface2 | inline code, chip in Compose, offline bar, comment, Stop's disc |
| surface3 | #3B3631 | #DED6CA | Surface3 | progress track |
| button2 | #3B3631 | #EDE7DD | Raised | secondary button |
| code | #1C1917 | #FBF9F6 | CodeFill | diff page, code block |
| command | #1C1917 | #F4F0EA | CommandFill | command box in a card |
| chip | #2E2A26 | #FFFFFF | ChipFill | selected filter |
| tab | #3B3631 | #EAE4DB | TabFill | selected tab |
| bar | #2E2A26 96% | #FFFFFF 97% | BarFill | floating tab bar |
| hairline | #2C2824 | #E6E0D6 | Line | separators |
| hairlineStrong | #4A443D | #CBC1B3 | Border | field and bar border, grabber |
| text | #F6F1EA | #171411 | Text | names, questions, commands, agent text |
| muted | #BDB4A8 | #574F46 | Muted | work after a name, project, section, inactive tab |
| faint | #9E958A | #6F665B | Faint | time, read preview, placeholder |
| disabled | #6B645B | #A29A8F | Disabled | label of a disabled control that does not fade |
| ink | #F5EFE6 | #171411 | AccentFill | primary fill, compose key |
| onInk | #171411 | #FFFFFF | OnAccent | label on ink |
| inkPressed | #DDD5C9 | #38322C | theme only | primary while pressed |
| mine | #F0E8DC | #24201C | Mine | own bubble |
| onMine | #1A1714 | #FBF7F1 | OnMine | text in it |
| waiting | #FF8248 | #B93F00 | Waiting | orange text |
| waitingFill | #FF6A2B | #E85400 | WaitingFill | dot, count, usage bar over 80% |
| failed | #FF6F86 | #BE2340 | Danger | failed, Stop, delete |
| ok | #55CB93 | #0B7547 | Up | running, passed, done |
| unread | #74B6FF | #1A6BC0 | Unread | new result's dot and time, keyboard focus |

| Diff and code | Dark | Light | Accessor |
|---|---|---|---|
| added | #17301F, text #7FDCA6 | #E2F4E6, text #0B7547 | AddFill, AddText |
| removed | #3A1C20, text #FF9AA8 | #FBE5E6, text #BE2340 | DelFill, DelText |
| keyword | #D9A6F2 | #8A3FB0 | Keyword |
| string | #A8D59A | #2F7A34 | Literal |
| comment | #8B8277 | #766D61 | Comment |
| function | #86BDF5 | #1A5FA8 | Function |

Tiles are filled with `theme.IdentityFill` of the project, #4A4F57 without one; the mark is white. In a list of whom to write to, a provider stands for itself: Claude #C96A4A, others #4A4F57.

Text on ground and surface1 has a contrast of at least 4.7:1, the primary label 16:1. White on a tile is 4.3 to 4.7, for a mark or a letter only. In light, waiting and unread text never lie on surface2.

## Type

System font (SF, Roboto, PingFang SC, Hiragino Sans), letter spacing 0 so Chinese and Japanese are never tightened. Mono is SF Mono or Roboto Mono. Nothing is smaller than 12. Text follows the system's text size; only the tab label and counts are capped, at 1.3x.

| Style | Size/line | Weight | Used for |
|---|---|---|---|
| TypeTitle | 28/34 | 700 | title of a tab |
| TypePerson | 24/30 | 700 | name on a contact page |
| TypeNavTitle | 17/21 | 600 | title of a pushed page |
| TypeName | 17/24 | 600 | name in a row and in the deck |
| TypeWork | 15/24 | 400 muted | work after a name |
| TypeReading | 16/25 | 400 | agent text |
| TypeBubble | 16/23 | 400 | own message |
| TypeComposer | 17/25 | 400 | open composer |
| TypeCompose | 18/28 | 400 | new conversation |
| TypeLabel | 16/22 | 400 | row of a card, a sheet, Settings |
| TypeTask | 16/23 | 400 | question, task in full |
| TypeBody | 15/22 | 400 | preview, second line |
| TypeButton | 16/22 | 600 | button, text action |
| TypeKind | 14/19 | 500 | what a request asks |
| TypeSection | 14/20 | 600 muted | section header, card title |
| TypeScope | 14/18 | 400 | computer name in a header |
| TypeMeta | 13/18 | 400 faint, tabular digits | time, second line of a header, counts |
| TypeTab | 12/15 | 500, selected 600 | tab label |
| TypeMonoBox | 13.5/21 | mono | command box |
| TypeMonoName | 14/20 | mono | file name, inline code |
| TypeMono | 13/21 | mono | diff, output |
| TypeMonoLine | 12/21 | mono | line number |

## Space and shape

- Page inset 16; deck and offline bar 12. A list is at most 640 wide, centred.
- Row: avatar 50, gap 12, text edge and hairline from 78. A row with an icon in a card: icon 21, label edge 50.
- Card padding 14, 10 to 12 between cards, 8 between buttons. Conversation: 19 between turns, 8 between paragraphs.
- Corners are continuous (`phone.Rounded`): command box 10; button and code block 12; card 16; deck and decision 18; bubble 20 with 6 at the bottom right; sheet 22 at the top; field 23; open composer 22; tab bar and compose key 30; filter 17; tile 28% of its size.
- Elevation is a change of surface. The one shadow is under the floating bar and the compose key: 0 6 20 black 18%.
- A target is at least 44x44. Where the drawing is smaller, enlarge the view itself: a hit slop ends at its parent.

## Components

**Portrait** (`FaceAvatar`). One of six embedded portraits by `Look % 6`, cropped to its centre 78%, in a circle. **Tile** (`TileAvatar`): the project's colour, the provider's mark at 52%. Sizes: 28 queue, 32 owner, 38 conversation header, 44 deck, 46 team and recipient, 50 row, 58 strip, 96 contact page. `RowAvatar` picks the right one for a row of the Control list.

**Status dot.** Bottom right, 14, ringed by 3 of the colour behind the avatar. Waiting orange, running green, failed rose (17, with an x). Idle and done have none. The accessibility label says the status in words (`Badge.Words`).

**Tab header** (`TabHeader`), 56. Title, the computer (7 dot, name up to 96 wide, chevron 15; the dot turns faint while it does not answer), the page's own icons (44 each, in the text's colour), the owner's portrait, which opens Settings. The title stays whole and the computer's name is cut first. The offline bar stands under it. The search icon opens a field in the filters' place, on every tab.

**Pushed header** (`PushHeader`), 56. Back chevron in a 44 target with the orange count of other conversations that wait (hidden at 0); an optional avatar 38; title and faint second line, one target when they open something, with a chevron down at the second line when it chooses what the page shows; trailing actions. A hairline below only over a scrolling conversation.

**Tab bar** (`TabBar`). Floats, 16 from the sides: a capsule 60 high with Control `messages-square`, Spaces `layers` and Team `users-round`, icon 22 over the label, the selected one filled; 10 beside it a 60 ink circle with `square-pen`. A 9 orange dot marks a tab where something waits while another shows. Hidden on pushed pages and with the keyboard up. It stands 26 above the edge on iOS and 14 above the navigation bar on Android; lists end `TabClearance` above the edge and fade into the ground under it. Tapping Control again scrolls to the top.

**Filters** (`Chips`). 44 line, chips 34, horizontal scroll. Only filters with rows show, with their count, orange for what waits. A chip filters the list in place.

**Conversation row** (`ThreadRow`), 69. Line 1: name and work, time at the right. An agent's name is its task. Line 2, one line: for an agent the project in muted 500, then
- unread: the result's first sentence in text colour, blue time and a blue dot;
- running: what it does now, green; the text changes, the order does not;
- failed: the reason in rose and one text action, whose target is the right 96 of the row at full height;
- waiting without a card: what it asks, orange;
- queued: a clock and "queued";
- read: faint.
Swiping left shows two actions (Done and Snooze; Stop and Snooze while running). Holding opens the menu. No swipe answers a request.

**Decision card** (`RequestCard`), one component in three places. Deck: who asks and what they work on, what it asks in orange, up to 4 lines of the command, Deny and Allow once. Conversation: the whole request, opened from 12 lines on, then "Always allow" as a text row that asks for confirmation. Dock, at the foot of a tool: as the deck, without the head.
- A command breaks at spaces only. Longer than the deck shows, Allow becomes View all, which opens the conversation at the request.
- A question's options are secondary buttons, side by side when two short ones fit, else stacked. Several questions or a free answer: one button Answer, which opens the conversation. There a field under the options takes an answer of one's own, unless the agent takes its options only, and each open question of a form has its own field.
- Plan: View, Approve. Finished mission: View, Accept.
- The answer's outcome takes the buttons' place for 700ms, then the next card comes and ignores taps for 400ms. When the host refuses, the buttons return with a toast. Everything is disabled while the computer is away.
- Two or more in the deck: the next two avatars and a chevron at the right go to the next one, as swiping left does. Oldest first.
- In a conversation, after its last answer, "Next: {name}" stands in the card's place for 4s when something else waits.

**Failure card** (`FailedCard`). The reason in full and the action that goes on with the work.

**Buttons** (`Button`). 46 high; Primary ink, Secondary button2, Plain without a fill; what stops or removes is a rose text action (`DangerAction`). Pressed inkPressed or 70%, disabled 40%, busy a spinner 18 in the label's place. One Primary on a page. `Equal` shares a row between two.

**Card** (`Card`, `ActionRow`). Surface1, rows of 50 with a hairline from the label's edge, value muted at the right, chevron when it opens a page, check mark when it is the current choice. A choice pushes a list with a check mark or opens a sheet, never a desktop select. `CardTitle` names a card on the edge of its rows.

**Section** (`SectionHeader`). Name and count, 14/20.

**Strip** (`Strip`). Whom to write to: columns of 70 with a 58 avatar on a quiet Control page, 66 with 46 in Compose, where the chosen one has an ink ring 2.5, 5 out. Several people at once, a department or everyone, are a mark in a circle. Horizontal scroll.

**Sheet** (`Sheet`). Corners 22, grabber, at most 90% high, one vertical scroll.

**Offline bar** (`OfflineBar`). Under the header, 52, surface2: `wifi-off`, "Disconnected 12 min ago", Reconnect with a spinner while it dials. It keeps the page's last content in place at full contrast.

**Empty** (`EmptyList`, `Unreached`). An icon, what is missing, the action that changes it. Only when there is nothing at all to list.

## Pages

Tabs: Control, Spaces, Team. Everything else is a page on the stack, a sheet, or Compose.

**Control.** Header with search; filters when something waits or failed or there are more than 8 rows; the deck; the rows. One row per mission (which absorbs its workspace, child workspaces and seats), bot (which absorbs its home agent) or workspace; sub-agents count as their parent. Order: the last turn event (asked, finished, failed, started, you wrote), which is also the time shown; pinned rows first. A request in the deck is not repeated as a row. All connected computers are in it. The order holds while the list is scrolled or touched. The Waiting filter shows every request as a card. Tapping a row opens its conversation.
- Quiet: no deck and no filters. The strip of staff, least busy first, then installed providers, takes the deck's place. With 8 rows or fewer, previews take 2 lines, an unread one 3.
- Offline: the deck folds into rows that wait, without buttons; running rows say when they were last seen; conversations open; answering, retrying, committing and starting are disabled.

**Conversation.** Header: avatar 38, name, work or project; the target opens the contact page. At the right +N −N in mono, which opens Changes, absent when clean. Text edge 16.
- A person's earlier orders are rows on top, one each, more than 3 collapse into one.
- Time, centred, only after a gap of 30 minutes.
- Yours: bubble at the right, at most 300. Pending or queued at 55% with a clock; tapping offers send now, edit, withdraw.
- What it did: one 44 row, "Read 9 files, ran 3 commands", its duration, a chevron to the steps. While running, a card with the command, the seconds and the last line of output.
- Agent text: no bubble, no name, no portrait. Holding it offers copy, select, read aloud, save as rule, fork from here, rewind to here, details; fork and rewind confirm, and all are accessibility actions too.
- Files changed: a card of 44 rows, path cut in the folder and never in the file name; more than 4 behind one row.
- Decision, then delivery: one card at the end of a finished turn that follows the work from commit to push, pull request, checks and merge, with the pull request's link. Merged, it is one row.
- A request scrolled off the screen leaves a 44 bar above the composer that goes back to it.

**Composer.** At rest: plus, field 46 with the microphone in it, Stop at the right while running. While a permission waits the field denies with a reason. Open: a surface with radius 22, 8 above the keyboard; attachments, text up to 40% of the free height, then plus, model, send mode while running, Stop and Send. Stop never leaves while a draft exists. Holding Send offers send to a new agent, stash and saved prompts.

**Steps.** Sheet, one flat list with search. Failed steps are open, with the last 12 lines of output; the full output is a page.

**Tools.** Changes, terminal, files, browser, scripts, commits, design: each a page with its own header and a request, when one waits, at its foot.

**Changes.** Scope under the title, a strip of files, the diff on the code surface with wrapped lines and folded unchanged runs. Tapping a line comments on it. The dock has one Primary, by state: send the comments, commit and push, create the pull request, merge, fix the checks. The pull request's link stays after delivery.

**Compose.** A full page: recipients (recent, providers, others, Everyone last), the text, chips for project, branch, verification and options, then plus, microphone and the Primary: Start for an agent, Assign to {name} for a person, Send to all for Everyone, with Meeting beside it. The text is kept until the host has taken it. Offline, the Primary says that it sends once connected and is disabled.

**Contact.** Portrait or tile 96, name, role and place; four actions 64 high (new task, find, later, stop while running); cards for current work, tools, settings and earlier orders. A free agent's page also lists its workspace's agents.

**Team.** Three tiles 82 high (orders, groups, operations), then people and bots by department, rows of 64 with a 46 avatar. A row opens the conversation, or the contact page when there is none.

**Spaces.** Every project and workspace, archived ones too. Filters: all, board, compare, archived. Project header 46 with a 26 tile, rows 58 with a state word and branch and counts in mono.

**Settings.** Pushed. The computers with the current one checked, usage as bars 6 high with percent and reset time (orange over 80%), then the computer's sections, then the app's.

## Navigation

- Pages push on the platform's stack: slide, edge swipe and Android's back all pop it. Compose, the computers and other sheets lie over the stack.
- Back closes, in order: menu or dialog, keyboard, sheet, what the page has open in its own place (`phone.InPage`), the page, then from another tab to Control. In Control it is the system's.
- A page brings its own insets: `phone.TabPage` for a tab, `phone.ListPage` for a pushed page that ends in a list, which runs on under the home indicator, `phone.PushPage` for one with something at its foot, neither for a page that draws under the keyboard itself.

## Motion and touch

- Deck: an answered card fades into its outcome in 120ms, holds it 700ms, and the next slides in from the right in 240ms, ease-out.
- The list reorders with a spring, never while scrolled or touched. A new message rises 8 and fades in, 160ms. A working spinner turns once in 1.6s.
- Pushes are the platform's; sheets take 280ms in and 200ms out; the composer opens in 200ms and follows the keyboard.
- Reduce Motion: cross-fades only.
- Haptics: success on allow, accept and merge; light on deny, send and an option; warning when the host refuses; selection on a tab and a filter.

## Narrow and large

320 wide: nothing is removed. Names keep their width before work and project, filters and chips scroll, two buttons share a row by the length of their labels, the primary button grows to fit its label. Tablets and landscape: lists stay 640 wide in the middle, the tab bar too.
