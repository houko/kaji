# Agent Note: An approval in Kaji is not saved by the agent

Status: implemented

## Problem

An ACP agent lists its own answers to a permission request, and Kaji picks one of them. For "Allow once" it took the first option whose kind contains "allow". Gemini CLI, Qwen Code, goose and CodeBuddy Code list `allow_always` first, and so does Claude Code when it leaves plan mode. "Allow once" on a command of Qwen Code therefore saved "Always Allow in project", and auto mode did the same without a person. When no kind matched, the first option was taken, whatever it granted.

## Decision

`chooseACPPermissionOption` in `packages/daemon/providers/acp.go` compares kinds exactly.

- **Both approvals take `allow_once`.** Kaji remembers "Always allow" for the session itself (`alwaysAllow` in `session/manager.go`) and answers the next requests of that tool. The agent never needs to know.
- **A grant that ends with the agent's session comes next.** ACP has no kind for it, so it is known by its option id.
- **`allow_always` is the last resort, and only for "Always allow".** "Allow once" must never select it.
- **"Deny" takes `reject_once` and must never select `reject_always`**, which agents save as well.
- **Nothing that fits means `cancelled`**, with a notice for an approval.
- **The bare kinds `allow` and `reject` count as single answers.** They are not in the protocol, but CodeBuddy Code sends them when its sandbox stops a command.

`museChoice` follows the same order with the scopes Muse gives: once, session, then wider only for "Always allow".

## Alternatives considered

- **Pass "Always allow" on as `allow_always`**: the agent then decides what is covered, often a command prefix, which asks less than Kaji's memory by request title. It also writes the grant to the project or the home folder, where it applies to every other session, outlives this one and cannot be seen in Kaji. The button promises this session only.
- **Prefer an agent's session grant for "Always allow"**: Gemini CLI has one, with the id `proceed_always`. Qwen Code uses the same id, and other agents use `allow_always` for both a session and a saved grant, so an id outside the known list says nothing about how long it lasts.
- **Refuse every kind outside the protocol**: simpler, but approvals of CodeBuddy Code's sandbox would always be cancelled.

## Consequences

- An approval in Kaji leaves no rule behind in the agent's own settings, except "Always allow" for an agent that offers nothing narrower. Rules saved by earlier versions stay there until the user removes them.
- "Always allow" matches the title of a request, and many ACP agents put the command into it. Such an agent asks again for a different command that its own grant would have covered.
- An agent that offers only saved answers cannot be allowed once; the user sees why and can choose "Always allow".

## Verification

`TestChooseACPPermissionOption` holds the option lists of Gemini CLI, Qwen Code, Claude Code, goose and CodeBuddy Code in the order they send them. `TestACPProviderRoundTripWithFSAndPermissions` checks the answer on the wire, and `TestMuseChoiceAndModes` covers Muse. The lists were read from the source or the published packages of the agents in `acp_catalog.go`; agents without either (Cursor, Devin, Junie, Kiro, Cortex Code, Poolside, TRAE and others) were not checked.
