---
version: alpha
name: Kaji phone client
description: "A near-black canvas with light text and one lavender accent, which fills only the action that moves work forward. Hierarchy comes from type weight and grey steps, separation from hairlines. Lists are flat: no cards, tiles, pills, gradients, shadows or illustrations."
---

# Kaji phone client

The design system of the compact layout (a window narrower than 600pt). The components are in `apps/kaji/internal/ui/phone`; pages use them and its colours and type styles instead of their own. The desktop layout and its scene keep the theme they have.

The palette and type scale follow a product-tool design language: a near-black canvas, grey steps for hierarchy, a single accent. No logo, name, copy or typeface of another product is used; text is in the system font.

All numbers are pt, for a 390x844 screen with a 47 status bar and a 34 home indicator.

## Rules

1. Status is shown once, by the badge on the avatar. No status words in rows, no tiles, chips, cards, bands, outlines or tinted rows.
2. Lavender fills one kind of thing: the action that moves work forward (Allow once, Accept, Dispatch, Broadcast, Send), and a switch that is on. Lavender text marks a text action, the caret and the selected check mark.
3. Amber, red and green mean status only.
4. Every list on every page uses the same row and the same text edge (68).
5. The page never re-sorts under a finger, and a command whose end is hidden can never be allowed.

## Colour

The app follows its Appearance setting.

| Token | Dark | Light | Used for |
|---|---|---|---|
| bg | #010102 | #FFFFFF | page, header, tab bar, badge ring |
| surface | #0F1011 | #F6F7F8 | command box, input, offline bar, disabled button |
| raised | #1D1E21 | #ECEEF1 | secondary button, avatar, compose key, menu, segmented track |
| sheet | #121315 | #FFFFFF | bottom sheet |
| hairline | #1E2023 | #E6E8EB | 1pt separators, input border |
| hairlineStrong | #36383E | #CDD0D6 | sheet top edge, grabber, chevron, menu border, focused input border, selected segment |
| text | #F7F8F8 | #0F1011 | names, questions, commands, labels |
| muted | #B9BEC7 | #454A53 | second line, header icons and text buttons |
| faint | #8A8F98 | #656A73 | place, section header, idle second line, inactive tab, placeholder |
| disabled | #5A5D64 | #A4A8B0 | label of a disabled control only |
| accent | #5E6AD2 | #5E6AD2 | primary fill, switch on |
| accentPressed | #525DC0 | #525DC0 | primary fill while pressed |
| onAccent | #FFFFFF | #FFFFFF | label on accent |
| accentText | #959FF5 | #4E59C4 | text action, caret, check mark |
| waiting | #F0A53A | #A86400 | amber text, tab dot |
| waitingFill | #F0A53A | #C97A00 | amber badge disc |
| failed | #F2706B | #C5372F | failed badge, "Failed" text, Stop |
| ok | #4CB364 | #1C7F40 | working ring, done badge, check |
| scrim | black 62% | black 35% | behind sheets |

Badge glyphs take the bg colour. Measured contrast: every text pair used is at least 4.6:1; white on accent is 4.7:1.

## Type

System font (SF, Roboto, PingFang SC, Hiragino Sans). Mono is SF Mono or Roboto Mono. Letter spacing 0 for Chinese and Japanese.

| Style | Size/line | Weight | Spacing | Use |
|---|---|---|---|---|
| title | 24/28 | 600 | -0.5 | tab page title |
| person | 22/28 | 600 | -0.4 | name on the employee page |
| navTitle | 20/26 | 600 | -0.3 | title of a pushed page |
| compose | 17/24 | 400 | -0.2 | text being written in a sheet |
| name | 16/22 | 600 (500 when idle) | -0.2 | row title, sheet title, request title |
| listLabel | 16/22 | 400 | -0.2 | settings and action rows, input |
| task | 16/23 | 400 | -0.1 | task on the employee page |
| body | 15/21 | 400 | -0.1 | second line, question |
| button | 15/21 | 600 | -0.1 | buttons, text actions (500 for header text buttons and pickers) |
| scope | 14/20 | 400 | -0.1 | computer and floor under the title |
| meta | 13/18 | 400 | 0 | place, phase, time |
| section | 13/18 | 600, count 400 | 0 | section header |
| tab | 13/16 | 500 | -0.1 | tab label |
| mono | 13/19 in rows, 14/21 in the box | 400 | 0 | commands, branches, line counts |

Honour the system text size. A row grows; only place and name truncate. Button labels may shrink to 14 before options wrap.

## Space and shape

- Page padding 16. Avatar 40, gap 12, text starts at 68. Separators start at 68 and run to the right edge; the last row of a section has none.
- Radius: button, input, box, compose key 8; square avatar 10; menu 12; sheet top corners 14; circles full. No pills.
- Icons are lucide, stroke 1.75: tabs and header 22, action rows 21, pickers 18, chevrons 14 (menu) and 18 (push). Selected tab uses stroke 2.
- Hit areas are at least 44x44 everywhere, including where the drawing is smaller.

## Components

**Header (tab pages), 58 high.** Padding left 16, top 4. Title, then the scope line. Scope: computer name with a 14 chevron; with 2 or more floors, 14 further right, the floor ("All floors", "3F") with a chevron. The computer name truncates first. Each is a 44 high target (extend upward and downward). Right: text button "Orders" (Control only; 15/500 muted, padding 0 10), page icons, then the gear, each 44x44.

**Header (pushed pages), 52 high.** Back chevron 26 in a 44 target at left 4, navTitle, then at most one text button or icon at the right.

**Tab bar, 52 plus the home indicator.** bg, hairline on top, 5 equal columns: Control `radio`, Home `house`, Spaces `layers`, Bots `bot`, and the compose key. Icon 22, gap 2, label. Selected: text colour; otherwise faint. Dot: 8pt amber circle, top 6, left edge 13 right of the column centre, on Control or Home while something there waits and that tab is not selected. Never a number; the accessibility label carries the count. Compose key: 52x40, radius 8, raised, `square-pen` 21, its whole column is the target. On Bots it shows `plus` and opens the existing add menu. If Bots is turned off, its column goes and the other four widen.

**Section header.** 36 high (29 when first on the page), label at the bottom with 5 below, left 16, count 6 after the label.

**Avatar, 40, top 11 in the row.** People: raised circle, first letter of the name 16/600 muted (last character for Chinese and Japanese names). Agents and workspaces: raised square, radius 10, provider logo 21 from `ai-logo` (fallback `bot`).

**Badge.** 16 disc plus a 2pt bg ring, offset right -4, bottom -4:

| Status | Badge | Data |
|---|---|---|
| needs approval, mission to accept | waitingFill disc, "!" 12/700 | attention with a permission; mission in review |
| question or plan | waitingFill disc, "?" | attention with a question |
| failed | failed disc, `x` 11 | error |
| working, thinking | `loader-circle` 14, stroke 3, ok colour, on bg, rotating | working, thinking |
| accepted | ok disc, `check` 11 | celebrating, accepted |
| idle | no badge | idle |

**Row.** Padding 10 top, 11 bottom, 16 right. Line 1: name (one line) and place at the right in meta, at most 55% wide. Place is the department; "3F · Frontend" with 2 or more floors; "Agent" for a free-standing one. Line 2: body, muted, one line. Two-line row is 65 high. Pressed: surface background. Tap opens the employee, order or workspace. Idle rows show the role in faint. When the whole page has 6 rows or fewer, line 2 may take 2 lines.

**Row with an action** (Resume, Done): lavender text 15/600 at the right end of line 2. The target is the right 96 of the row at its full height.

**Approval block** (inside the row, under line 2):
- Line 2 is the permission title. Command in mono, text colour, 3 above, up to 3 lines, no box. File path or description takes the same place when there is no command.
- Buttons 9 below: Deny (raised) and Allow once (accent), equal width, 44 high, gap 8, then `ellipsis` 20 in a 36 wide target, no fill. Its menu: Allow always, Chat.
- If the text does not fit in 3 lines (check with `OnTextLayout`), Allow once becomes **Review** (raised), which opens the employee page with the full command, and Allow always leaves the menu.

**Question block.** The question is line 2 in text colour, wrapping to 3 lines. Options are raised buttons that share the width by their label length, padding 8, gap 8; what does not fit wraps to the next line. No options: one raised button "Reply", which opens the employee page with the field focused. Plan: Open and Approve.
**Finished mission.** Open (raised) and Accept (accent).

**Answered.** The buttons fade out and `check` 18 in ok plus "Allowed once", "Denied" or "Answered" fades in at the same height; the command turns faint; the badge changes. The row keeps its height and place for 1.5 s and until no finger is down, then folds in 200 ms. Any answer button that has just moved ignores taps for 400 ms. Sections re-sort when the page opens, on pull to refresh, and when the user scrolls back to the top. If the host refuses, the buttons come back and the error is a toast.

**Jump strip** (Control, only when there are more than 12 staff), 44 high, hairline below. Labels 15/500 faint with counts at 400, gap 18; the section in view is in text colour with a 2pt underline. Tap scrolls to that section. `search` 20 at the right turns the strip into a filter field over name, role, department and task. While the strip shows, section headers are not drawn: a full-width hairline with 12 of space separates sections. Hide labels with 0.

**All clear line**, 52 high: `circle-check` 22 in ok, centred in the avatar column, "Nothing needs you" in muted. It replaces the Needs you section.

**Buttons.** 44 high, radius 8, 15/600. Primary accent, secondary raised, plain (no fill, 500, muted). Pressed: primary accentPressed, others 70% opacity. Disabled: surface fill, disabled label, also for primary. Busy: label replaced by `loader-circle` 18.

**Action row** (employee, sheets), 48 high; 44 in Settings. Icon at 16, label at 51, value 15 faint at the right, chevron only if it pushes a page or opens a sheet. Separator from 51.

**Input dock** (employee), hairline above, padding 8 16. Field: min 44, grows to 5 lines, surface, 1pt hairline (hairlineStrong when focused), radius 8, padding 10 12, text 16/22. Send: 44x44, `arrow-up` 21; accent with text, else surface with disabled icon.

**Bottom sheet.** sheet colour, top corners 14, 1pt hairlineStrong on top, grabber 36x4 with 7 above. Closes by swipe down, scrim tap or Android back; the scrim is labelled Close. Its first row is 44 high.

**Switch.** 46x28, accent when on, raised when off, 24 white knob.

**Offline bar**, 52 high, directly above the tab bar, surface with a hairline on top: `wifi-off` 19, "{host} is offline", and "Reconnect" as a lavender text action. While it reconnects the action is a spinner.

## Pages

**Control**. Header, strip if needed, one scrolling list, tab bar. Sections, each left out when empty:
1. Needs you: permissions, questions and plans, missions to accept. Oldest first if known, else roster order. A mission asks once, through its lead.
2. Failed: line 2 is the error; Resume when the employee has a mission that can resume.
3. Ready: agents that finished and wait to be read.
4. Working: line 2 is the task.
5. Idle: line 2 is the role.
6. Accepted today: missions accepted today. Name is the mission title, avatar the lead, line 2 "project · lead".

This order differs from the desktop, which ranks errors first. No staff: centred `users-round` avatar 52, "No staff yet", New order.

**Employee**. Pushed, no tab bar. Avatar 52 (badge the same size), name, "role · place"; the task in full; the request; action rows; input dock.
- Request: title 16/600 with the tool name at the right in meta; the whole command in a box (surface, hairline, radius 8, padding 11 14; scrolls inside itself after 12 lines); Deny and Allow once; below them "Allow always" as a plain 44 row, which asks for confirmation (title: tool name; Allow always, Cancel). Questions, plans and missions use the same place with their own buttons; a free reply gets its own field and send button here.
- Rows, only those that apply: Chat; Order (value: phase); Recheck (value: the check command in mono; runs at once); Move (value: place; permanent staff only); Resume; Stop in red, always last (working or thinking only; no confirmation).
- "Next" with a chevron at the top right while someone else waits. After an answer, the buttons give way to one raised button "Next: {name}".
- The dock steers a working employee, messages an idle agent, adds a note to a mission, or starts an order; routing as in `planControlCommand`.

**Move**. Sheet: "Move {name}"; floor segmented control (44 high, raised track with 3 of padding, selected segment hairlineStrong) only with 2 or more floors; departments of that floor; a full-width primary "Move to {place}", disabled until something changes.

**New order**. Sheet that sits on the keyboard; the page stays visible behind it.
- Row 1: "To", the recipient as a picker (department icon, 16/600), and "Everyone" with `users-round` at the right.
- Text: at least 4 lines, grows until 60 below the status bar, then scrolls.
- If a project is chosen and the department is Engineering or Launch, a 44 row "Verification command" in mono appears above the bottom row. The host refuses the order without it; Dispatch stays disabled until it is filled.
- Bottom: project picker (Practice folder is an entry) at the left, Dispatch at the right. Disabled while the text is empty, the host is busy or offline.
- Everyone: the recipient reads Everyone without a chevron, an x at the right goes back to the previous department and project, the bottom row is "Call a meeting" (raised, sends to the meeting room at once, text optional) and **Broadcast**.
- The text is kept until the host accepts the order, also when the sheet closes.

**Recipient**. Sheet from the picker: Auto-assign, Everyone, then departments with their staff names at the right in faint ("Mira, Oren"), grouped by floor with 2 or more floors. Check mark on the current one. Search also finds people; choosing one closes compose and opens that employee with the text in the field. Auto-assign uses the floor in the scope line, or 1F for All floors.

**Orders**. Pushed over Control, tab bar stays. `plus` at the top right opens the full commission form, "Operations" the operations panel. Sections: Needs you (Open, Accept), Working, Stopped (Resume), Queued, Accepted. Name is the mission title (2 lines), avatar the lead, line 2 "project · department · lead" or the error, right side the phase; in Accepted, the date (12/22 11:20). Tap opens the existing mission detail, restyled with these tokens.

**Home**. Header with Tools (`layout-grid`, the existing pane menu including Design) and the gear. Triage rows, sections Needs you, Ready, Failed, Working, Snoozed. Place is the project. Ready rows carry Done. Long press: Open, Done, Snooze. "+2 agents" sits at the end of line 2 in faint and expands.
- Composer sheet, from the compose key: computer and project pickers; text; hairline; agent (logo and name) and copies pickers; "New branch" switch and Dispatch.

**Spaces**. Header with search, display options and the gear. Sections Pinned, then by project (or as display options say). Right: Approval or Question in amber, Failed in red, else the age. Line 2: branch and "+84 −12" in mono, faint. Compose opens the same workspace composer.

**Bots.** Same header and rows; existing content.

**Settings**. Pushed from the gear, no tab bar. Group with the computer's name: Projects, Automations, Agent fleet, Remote desktop, Usage, Agents, Code, Connections. Group App: General, Appearance, Notifications, Voice, Plugins, About. Keyboard shortcuts only on devices that have a keyboard idiom, as today.

**Computers**. Sheet from the scope line: paired computers, check on the current one, "Offline" or the connection type at the right, Add computer last.

**Offline.** The list keeps its last state and full contrast; answers, Resume, Accept, Done and the compose key are disabled; employee pages open with their dock disabled; drafts are kept.

## Reach

One tap: Control, Home, Spaces, Bots, new order or workspace, Orders (from Control), Settings, computers. Two taps: broadcast, meeting, Projects, Automations, Agent fleet, Remote desktop, Usage, Move. From any tab, Orders is at most two.

## Motion and touch

- Answer cross-fade 120 ms; row fold 200 ms ease-out; press feedback immediate.
- Push and sheet: platform default. Sheet follows the keyboard.
- Working badge: one turn per 1.6 s, linear. Reduce Motion: no rotation, no fold, cross-fades only.
- Haptics: light on an answer, warning on a refused one.
- Pull to refresh on every list. Swipe left on a working person: Stop. No swipe ever answers a request.
- Android back closes, in order: menu, sheet, page.

## Narrow and large

320 wide: nothing is removed. Scope and place truncate, options wrap, commands get more lines. Tablets and landscape: the list keeps a maximum width of 640, centred.
